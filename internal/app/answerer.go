package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/i18n"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/intent"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"github.com/ProjAnvil/kbcli/internal/session"
)

// newAnswerRunner builds the runner of one answer from its options. It is a
// package variable so tests can stand in for the real one.
var newAnswerRunner = agent.NewAnswer

// answerer is what the TUI asks. It adapts the per-answer object onto the
// interfaces the TUI consumes and runs the session memory around each answer:
// the answer itself keeps none (spec §19 ruling 9).
//
// The runner of an answer carries that answer's context and its language, so
// one is built for each question. What a conversation keeps between answers,
// the diagnostics of the latest one and the language to answer in next, is
// kept here.
type answerer struct {
	base   agent.AnswerOptions // what every answer of this window shares
	memory sessionMemory

	mu         sync.RWMutex
	meta       agent.AnswerMeta // of the latest answer that published any
	activeLang string           // the language the latest answer used, whatever came of it
}

// newAnswerer builds the retriever over store and the answerer over it, with
// its session memory in sess, which may be nil.
func newAnswerer(cfg *config.Config, store index.Store, sink agent.Sink, sess *session.Store, emb embed.Embedder) (agent.Answerer, error) {
	ret, err := retrieval.New(retrieval.Options{
		Settings: cfg.RetrievalSettings(),
		Store:    store,
		Complete: agent.CompleteWith(buildModel(cfg)),
		Embedder: emb,
	})
	if err != nil {
		return nil, fmt.Errorf("agent: build retriever: %w", err)
	}
	return newAnswererWith(cfg, ret, store.Root(), sink, sess), nil
}

// newAnswererWith is the answerer over a retriever the caller already has. It
// is what newAnswerer builds once its retriever is there.
func newAnswererWith(cfg *config.Config, ret retrieval.TracedRetriever, root string, sink agent.Sink, sess *session.Store) agent.Answerer {
	chat := buildModel(cfg)
	intentModel := intentModel(cfg)
	// The classifier is served by the intent provider's model, as it always
	// was: its own when it has one, and the chat model's otherwise.
	classifierModel := intentModel
	if classifierModel == nil {
		classifierModel = chat
	}
	return &answerer{
		base: agent.AnswerOptions{
			Model:                chat,
			IntentModel:          intentModel,
			Retriever:            ret,
			Classifier:           intent.New(cfg.IntentMode, cfg.Language, intent.CompleteFunc(agent.CompleteWith(classifierModel))),
			Root:                 root,
			Agent:                cfg.Agent,
			MaxIterations:        cfg.MaxIterations,
			TopK:                 cfg.TopK,
			ContextCharBudget:    cfg.ContextCharBudget,
			ContextMaxChunkChars: cfg.ContextMaxChunkChars,
			Timeout:              time.Duration(cfg.TimeoutSeconds) * time.Second,
			Lang:                 cfg.Language,
			Sink:                 sink,
		},
		memory: newSessionMemory(cfg, sess),
		// The first answer of a conversation answers in the configured
		// language when the question does not say.
		activeLang: string(i18n.Parse(cfg.Language)),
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
// answer that published any.
func (a *answerer) LastMeta() agent.AnswerMeta {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.meta
}

// ask runs one answer with the session memory around it, in the order the
// answer path always kept: the user turn and the background extraction
// before the call, with the session's context handed to it; the diagnostics
// and the assistant turn after it. A cancelled call records no turn at all, and a run
// cancelled before it answered no assistant turn.
func (a *answerer) ask(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (string, []index.Hit, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	factsCount, hasSummary := a.memory.begin(question)
	opts := a.base
	opts.Context = a.memory.context()
	opts.ActiveLang = a.activeLanguage()

	run, err := newAnswerRunner(opts)
	if err != nil {
		return "", nil, fmt.Errorf("agent: build the answer: %w", err)
	}
	res, err := run.Run(ctx, history, question, hooks)

	a.mu.Lock()
	a.activeLang = res.ActiveLang
	// A run cancelled before it answered publishes no diagnostics: the ones
	// of the answer before stay. The session's own counts are the host's to
	// fill, as the runner filled them.
	if res.Meta != (agent.AnswerMeta{}) {
		meta := res.Meta
		meta.FactsCount, meta.HasSummary = factsCount, hasSummary
		a.meta = meta
	}
	a.mu.Unlock()
	if err == nil {
		a.memory.record(res.Answer)
	}
	return res.Answer, res.Hits, err
}

// activeLanguage is the language the answer before used.
func (a *answerer) activeLanguage() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.activeLang
}
