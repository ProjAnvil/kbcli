package app

import (
	"context"
	"time"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/session"
)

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
}

// newSessionMemory is the session memory of cfg, kept in sess when there is
// one.
func newSessionMemory(cfg *config.Config, sess *session.Store) sessionMemory {
	return sessionMemory{
		store:   sess,
		enabled: cfg.SessionEnabled,
		facts:   cfg.FactsEnabled,
		timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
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
	m.store.AddTurn("user", question)
	factsCount, hasSummary = len(m.store.ActiveFacts()), m.store.Summary() != ""
	go m.background(question)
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
func (m sessionMemory) background(question string) {
	timeout := m.timeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 30 * time.Second
	}
	bgCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if m.facts {
		m.store.ExtractFacts(bgCtx, question)
	}
	m.store.Compact(bgCtx)
	_ = m.store.Save()
}
