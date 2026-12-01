package app

import (
	"context"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/session"
)

// backgroundWriters tracks the fire-and-forget session work started by an
// answerer. Close cancels that work and waits for it, so no writer is left
// saving into HOME after the caller has torn it down.
type backgroundWriters struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
	ctx    context.Context
	cancel context.CancelFunc
}

func newBackgroundWriters() *backgroundWriters {
	ctx, cancel := context.WithCancel(context.Background())
	return &backgroundWriters{ctx: ctx, cancel: cancel}
}

// start reserves one writer and returns the context it must use. It refuses
// to start new work once Close has begun, so a late Ask cannot outlive Close.
func (b *backgroundWriters) start() (context.Context, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, false
	}
	b.wg.Add(1)
	return b.ctx, true
}

func (b *backgroundWriters) done() { b.wg.Done() }

// close cancels every writer and waits for the ones already in flight.
func (b *backgroundWriters) close() {
	b.mu.Lock()
	b.closed = true
	b.cancel()
	b.mu.Unlock()
	b.wg.Wait()
}

// sessionMemory is what the app does with session memory around one answer.
// The engine keeps no conversation memory (spec §19 ruling 9), so the host
// runs it: it records the turns, starts the background extraction and
// compaction, and hands the session's context to the answer. With memory
// turned off, or no store to keep it in, every method does nothing and
// context is empty.
type sessionMemory struct {
	store   *session.Store
	enabled bool // the configuration has session_enabled on
	facts   bool // the configuration has facts_enabled on
	timeout time.Duration
	bg      *backgroundWriters // nil only for standalone answerers in tests
}

// newSessionMemory is the session memory of cfg, kept in sess when there is
// one. bg is the app's tracker for background writes.
func newSessionMemory(cfg *config.Config, sess *session.Store, bg *backgroundWriters) sessionMemory {
	return sessionMemory{
		store:   sess,
		enabled: cfg.SessionEnabled,
		facts:   cfg.FactsEnabled,
		timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
		bg:      bg,
	}
}

// on reports whether turns are recorded at all.
func (m sessionMemory) on() bool { return m.store != nil && m.enabled }

// begin records the user turn and starts the background fact extraction and
// compaction. It returns what the answer's diagnostics say of the session
// before that extraction: how many facts are active and whether there is a
// summary.
func (m sessionMemory) begin(question string) (factsCount int, hasSummary bool) {
	if !m.on() {
		return 0, false
	}
	parent := context.Background()
	if m.bg != nil {
		var ok bool
		parent, ok = m.bg.start()
		if !ok {
			return 0, false
		}
	}
	run := func() {
		if m.bg != nil {
			defer m.bg.done()
		}
		m.background(parent, question)
	}
	m.store.AddTurn("user", question)
	factsCount, hasSummary = len(m.store.ActiveFacts()), m.store.Summary() != ""
	go run()
	return factsCount, hasSummary
}

// context is the session block the answer's prompt is given: the facts, the
// summary and the recent turns.
func (m sessionMemory) context() string {
	if !m.on() {
		return ""
	}
	return m.store.ContextBlock()
}

// record appends the assistant turn and persists immediately so the session
// survives an abrupt TUI exit.
func (m sessionMemory) record(answer string) {
	if !m.on() {
		return
	}
	m.store.AddTurn("assistant", answer)
	_ = m.store.Save()
}

// background mirrors Porto's fire-and-forget fact extraction and compaction.
// Every LLM failure fails open inside the session package.
func (m sessionMemory) background(parent context.Context, question string) {
	timeout := m.timeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	bgCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if m.facts {
		m.store.ExtractFacts(bgCtx, question)
	}
	m.store.Compact(bgCtx)
	_ = m.store.Save()
}
