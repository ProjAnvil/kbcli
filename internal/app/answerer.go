package app

import (
	"context"
	"sync"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/session"
	"github.com/ProjAnvil/kbcli/internal/tui"
)

// engineAsk is the call behind every answer. It is a package variable so the
// host's tests can stand in for the engine without a real index or model.
var engineAsk = func(ctx context.Context, e *engine.Engine, req engine.AskRequest, hooks engine.Hooks) (engine.Outcome, error) {
	return e.Ask(ctx, req, hooks)
}

// answerer is what the TUI asks. It implements the four interfaces the TUI
// consumes over engine.Ask, and runs the host's session memory around every
// answer: the engine keeps no conversation state (spec §19 ruling 9).
//
// The request of one answer carries its context and language, so it is built
// afresh for each question. What a conversation keeps between answers, the
// diagnostics of the latest one and the language to answer in next, is kept
// here.
type answerer struct {
	cfg    *config.Config
	eng    *engine.Engine
	kb     engine.KB
	sink   agent.Sink
	memory sessionMemory

	mu         sync.RWMutex
	meta       agent.AnswerMeta // of the latest answer that published any
	status     tui.StatusView   // of the latest answer, for the TUI status lines
	activeLang engine.Lang      // the language the latest answer used
}

// newAnswerer builds the answerer of one window over the host's engine. The
// session store may be nil; memory is then off for this window.
func newAnswerer(cfg *config.Config, eng *engine.Engine, kb engine.KB, sink agent.Sink, sess *session.Store, bg *backgroundWriters) agent.Answerer {
	return &answerer{
		cfg:        cfg,
		eng:        eng,
		kb:         kb,
		sink:       sink,
		memory:     newSessionMemory(cfg, sess, bg),
		activeLang: engine.Lang(cfg.Language),
	}
}

// Ask implements agent.Answerer.
func (a *answerer) Ask(ctx context.Context, history []agent.Turn, question string) (string, []index.Hit, error) {
	return a.ask(ctx, history, question, agent.StreamHooks{})
}

// AskStream implements agent.StreamAnswerer.
func (a *answerer) AskStream(ctx context.Context, history []agent.Turn, question string, onDelta func(string)) (string, []index.Hit, error) {
	return a.AskStreamHooked(ctx, history, question, agent.StreamHooks{OnDelta: onDelta})
}

// AskStreamHooked implements agent.HookedStreamAnswerer.
func (a *answerer) AskStreamHooked(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (string, []index.Hit, error) {
	return a.ask(ctx, history, question, hooks)
}

// LastMeta implements agent.MetaAnswerer: the diagnostics of the latest
// answer that published any. It stays for `kbcli ask --json`.
func (a *answerer) LastMeta() agent.AnswerMeta {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.meta
}

// LastStatus implements tui.StatusReporter: the stage reports and the text
// details of the latest answer, read by the TUI's status lines.
func (a *answerer) LastStatus() tui.StatusView {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

// ask runs one answer with the session memory around it, in the order the
// answer path always kept: the user turn and the background extraction
// before the call, with the session's context handed to it; the diagnostics
// and the assistant turn after it. A cancelled call records no turn at all.
func (a *answerer) ask(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (string, []index.Hit, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	factsCount, hasSummary := a.memory.begin(question)
	req := engine.AskRequest{
		KBs:         []engine.KB{a.kb},
		Question:    question,
		History:     engineHistory(history),
		Context:     a.memory.context(),
		ActiveLang:  a.activeLanguage(),
		Model:       buildModel(a.cfg),
		IntentModel: intentModel(a.cfg),
		Profile:     engine.Profile(a.cfg.Profile),
		Options:     queryOptions(a.cfg),
		Policy:      engine.PolicyLenient,
	}
	out, err := engineAsk(ctx, a.eng, req, engine.Hooks{
		OnDelta: hooks.OnDelta,
		OnReset: hooks.OnReset,
	})
	if err != nil {
		return "", nil, err
	}

	_, all := engine.NewLedger().Register(out.Hits)
	hits := hostHits(all)
	if a.sink != nil {
		a.sink.Set(hits)
	}
	meta := metaFromOutcome(out)
	meta.FactsCount, meta.HasSummary = factsCount, hasSummary

	a.mu.Lock()
	a.activeLang = out.ActiveLang
	a.status = statusFromOutcome(out, factsCount, hasSummary)
	if meta != (agent.AnswerMeta{}) {
		a.meta = meta
	}
	a.mu.Unlock()
	a.memory.record(out.Answer)
	return out.Answer, hits, nil
}

// statusFromOutcome maps what the TUI needs out of one answer: the stage
// reports and the status from the Outcome itself, the text details from its
// Meta, and the session counts from the host that owns them.
func statusFromOutcome(out engine.Outcome, factsCount int, hasSummary bool) tui.StatusView {
	return tui.StatusView{
		Stages:       out.Stages,
		Status:       out.Status,
		Intent:       out.Meta.Intent,
		IntentReason: out.Meta.IntentReason,
		Original:     out.Meta.Original,
		Rewritten:    out.Meta.Rewritten,
		SearchQuery:  out.Meta.SearchQuery,
		QueryLang:    out.Meta.QueryLang,
		KBLang:       out.Meta.KBLang,
		FactsCount:   factsCount,
		HasSummary:   hasSummary,
	}
}

// activeLanguage is the language the answer before used.
func (a *answerer) activeLanguage() engine.Lang {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.activeLang
}

// engineHistory converts the host's turns to the engine's identical type.
func engineHistory(history []agent.Turn) []engine.Turn {
	out := make([]engine.Turn, len(history))
	for i, t := range history {
		out[i] = engine.Turn{Role: t.Role, Content: t.Content}
	}
	return out
}

// hostHits converts the engine's citation-ordered hits to the shape the host
// and the TUI have always consumed.
func hostHits(hits []engine.Hit) []index.Hit {
	out := make([]index.Hit, len(hits))
	for i, h := range hits {
		out[i] = index.Hit{
			Rank:  h.Rank,
			Score: h.Score,
			Chunk: index.Chunk{
				ID:      h.ChunkID,
				Text:    h.Text,
				Body:    h.Text,
				Source:  h.Source,
				Title:   h.Title,
				Heading: h.Heading,
				Page:    h.Page,
			},
		}
	}
	return out
}

// metaFromOutcome maps the engine's diagnostics to the host's meta one to
// one. The stage reports say how retrieval ran and Status says how the answer
// came about, but neither carries the intent, condense or translation detail
// the TUI and `kbcli ask --json` show; those travel in Outcome.Meta (ruling
// P89). The facts, session title and summary counts are the host's own and
// are filled in by ask.
func metaFromOutcome(out engine.Outcome) agent.AnswerMeta {
	m := out.Meta
	return agent.AnswerMeta{
		Intent:        m.Intent,
		IntentReason:  m.IntentReason,
		IntentEngine:  m.IntentEngine,
		Condensed:     m.Condensed,
		Original:      m.Original,
		Rewritten:     m.Rewritten,
		Method:        m.Method,
		SearchQuery:   m.SearchQuery,
		QueryLang:     m.QueryLang,
		KBLang:        m.KBLang,
		Translated:    m.Translated,
		TranslateFrom: m.TranslateFrom,
		TranslateTo:   m.TranslateTo,
		Degraded:      m.Degraded,
		Reason:        m.Reason,
	}
}
