package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/engine/i18n"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/projanvil/langchain-golang/deepagents"
	"github.com/projanvil/langchain-golang/deepagents/backends"
	"github.com/projanvil/langchain-golang/langchain/agents"
	"github.com/projanvil/langchain-golang/langgraph/prebuilt"
	graphtypes "github.com/projanvil/langchain-golang/langgraph/types"
)

// maxHistoryTurns caps prior turns fed back to the model to bound context.
const maxHistoryTurns = 20

// The agents an answer can run.
const (
	agentReact = "react"
	agentDeep  = "deep"
	agentWoca  = "woca"
)

// The phases of a tool event: a tool call starts, and then ends, fails or is
// denied by FSDeny.
const (
	toolStart  = "start"
	toolEnd    = "end"
	toolError  = "error"
	toolDenied = "denied"
)

// invoker is the narrow slice of *agents.Agent the answer needs. Keeping it a
// small private interface lets tests stub the agent without a live LLM.
type invoker interface {
	Invoke(ctx context.Context, msgs []messages.Message) ([]messages.Message, error)
}

// streamInvoker is the *agents.Agent slice needed for SSE-style streaming. It
// is separate from invoker so tests can stub Invoke without a stream.
type streamInvoker interface {
	StreamEvents(ctx context.Context, msgs []messages.Message) (runnables.Stream[agents.StreamEvent], error)
}

// AnswerOptions describe one answer: the model that writes it, where its
// evidence comes from, and what its prompt and its tools are given. They
// carry no configuration of their own: a host maps its own settings onto them.
type AnswerOptions struct {
	// Model writes the answer. It is required.
	Model language.ChatModel
	// IntentModel serves the direct answer to a greeting or smalltalk, as the
	// intent classifier's model does the routing (ruling P83); nil means the
	// Model. The classifier itself is the host's to build.
	IntentModel language.ChatModel
	// RetryStream says a failed stream is re-run through Invoke. Lenient
	// hosts keep today's behaviour; a strict engine passes false so a failed
	// generation stage cannot quietly succeed by another route.
	RetryStream bool
	// IntentMode is the configured intent mode: off, binary, adaptive or
	// deep_rag. It is what the intent stage report says it was configured
	// with, and deep_rag pins the answer to the full retrieval pipeline
	// without asking the classifier, even when one is supplied.
	IntentMode string
	// Retriever finds the evidence, for the answer and for its kb_search tool.
	Retriever retrieval.TracedRetriever
	// Classifier routes the question; nil keeps every question on the full
	// retrieval path.
	Classifier *intent.Classifier
	// Root is the folder the file tools may read; "" means no file tools.
	// Roots is the several-knowledge-base form: every file path is then
	// written <ID>/<Source>. With one root the tools keep bare paths.
	Root  string
	Roots []Root
	// FSDeny names path fragments, slash-separated and relative to each root,
	// that the file tools must not read. A denied call reports "denied" and
	// returns an error result to the model; an empty list keeps today's fixed
	// skip lists (ledger ruling P84).
	FSDeny []string
	// Agent is "woca", "react" or "deep"; "" resolves to woca.
	Agent string
	// MaxIterations caps a model round and a tools round for the react and
	// woca agents. The deep agent is not given it.
	MaxIterations int
	// TopK bounds every retrieval, the answer's own and each kb_search call's.
	TopK int
	// ContextCharBudget is the budget of runes the model is shown, question,
	// context and evidence together; ContextMaxChunkChars is the most one
	// passage may take of it.
	ContextCharBudget    int
	ContextMaxChunkChars int
	// Timeout is declared for a host's convenience and nothing enforces it
	// today: the model carries its own timeout, and the retrieval pipeline
	// takes its settings per call.
	Timeout time.Duration
	// Context is the host's conversation memory; placed before the evidence.
	Context string
	// Lang is the configured answer language. ActiveLang is the language
	// carried in from the answer before; "" means none, so Lang answers an
	// ambiguous question.
	Lang, ActiveLang string
	// Sink receives the evidence in citation order; it may be nil.
	Sink Sink
	// OnEvidence and OnTool are told of the evidence published and of each
	// tool call; they may be nil. They run on the goroutine that called Run.
	OnEvidence func([]index.Hit)
	OnTool     func(name, phase, input string, err error)
}

// AnswerResult is what one Run returns.
type AnswerResult struct {
	Answer string
	// Hits are the hits of the answer's own retrieval, in their rank order.
	// Evidence a kb_search call found after them is in the Sink alone.
	Hits []index.Hit
	// Meta is the diagnostics of the answer. It is the zero value when the
	// run was cancelled before any was published; a host that keeps the
	// diagnostics of the latest answer then keeps the one before.
	Meta AnswerMeta
	// ActiveLang is the language the answer used; carry it into the next
	// call's AnswerOptions.ActiveLang.
	ActiveLang string
	// Intent is the intent stage's report: what the mode was configured as,
	// and whether the classifier, the rule router or the pinned mode decided.
	Intent retrieval.Run
	// Generation is the generation stage's report: "model" when the model
	// wrote the answer, "extractive" when the fallback did, with the model's
	// error when it failed. It is the zero value when no answer was made.
	Generation retrieval.Run
	// LimitReached says the agent stopped because it used all MaxToolRounds.
	LimitReached bool
}

// AnswerRunner answers one question. Its options are its own for good, the
// context and the language carried in included, so a host builds one for each
// answer: the engine does for each Ask.
type AnswerRunner interface {
	// Run answers question after history. With a zero StreamHooks the agent
	// is invoked; with an OnDelta or an OnReset it streams, and a stream that
	// fails falls back to Invoke only when AnswerOptions.RetryStream is set
	// and the caller did not cancel.
	//
	// When OnDelta is set, the answer text of every intent route and of every
	// fallback is delivered through it. The deltas after the resets rebuild
	// the Answer of the result.
	//
	// The only error is that of a ctx that was cancelled: a classifier, a
	// retrieval or a model that fails falls open to a deterministic answer,
	// which Meta says in Reason.
	//
	// An AnswerRunner holds the state of the answer in progress, so Run calls
	// on one do not overlap. Each Run starts that state afresh.
	Run(ctx context.Context, history []Turn, question string, stream StreamHooks) (AnswerResult, error)
}

// NewAnswer builds the agent and the tools of one answer over opts. It fails
// when opts carry no Model or no Retriever, or name an agent there is none of.
func NewAnswer(opts AnswerOptions) (AnswerRunner, error) {
	if opts.Agent == "" {
		opts.Agent = agentWoca
	}
	if opts.Model == nil {
		return nil, errors.New("agent: answer options carry no Model")
	}
	if opts.Retriever == nil {
		return nil, errors.New("agent: answer options carry no Retriever")
	}
	a, err := newAnswerWith(opts, nil, nil)
	if err != nil {
		return nil, err
	}
	tools := []coretools.Tool{a.search}
	if opts.Agent != agentDeep {
		tools = append(tools, reportedTools(a.fsTools(), a.handedToolEvent)...)
	}
	if opts.Agent == agentWoca {
		a.woca = newWocaBackend(opts, tools)
		return a, nil
	}
	ag, err := buildAgent(opts, opts.Model, tools)
	if err != nil {
		return nil, err
	}
	a.agent, a.streamer = ag, ag
	return a, nil
}

// newAnswerWith is the answer over opts whose agent and streamer are the ones
// given: NewAnswer builds them from the Model, and a test hands in its stubs.
// The kb_search tool is built here, as every answer has it.
func newAnswerWith(opts AnswerOptions, ag invoker, streamer streamInvoker) (*answer, error) {
	a := &answer{opts: opts, retriever: opts.Retriever, agent: ag, streamer: streamer, ledger: newCitationLedger()}
	tool, err := searchTool(opts.TopK, opts.Retriever, a.ledger, a.handedEvidence, func(input, phase string, err error) {
		a.handedToolEvent(toolName, input, phase, err)
	})
	if err != nil {
		return nil, err
	}
	a.search = tool
	return a, nil
}

// buildAgent builds the agent opts name over model with tools.
func buildAgent(opts AnswerOptions, model language.ChatModel, tools []coretools.Tool) (*agents.Agent, error) {
	var ag *agents.Agent
	var err error
	name := opts.Agent
	if name == "" {
		name = agentReact
	}
	switch opts.Agent {
	case "", agentReact:
		ag, err = prebuilt.CreateReactAgent(model, tools,
			agents.WithAgentMiddleware(dedupeToolCallsMiddleware{}),
			agents.WithAgentRecursionLimit(opts.MaxIterations))
	case agentDeep:
		ag, err = deepagents.CreateDeepAgent(model,
			deepagents.WithTools(tools...),
			deepagents.WithMiddleware(dedupeToolCallsMiddleware{}),
			deepagents.WithBackend(backends.NewStateBackend()))
	default:
		return nil, fmt.Errorf("agent: unsupported agent type %q", opts.Agent)
	}
	if err != nil {
		return nil, fmt.Errorf("agent: create %s agent: %w", name, err)
	}
	return ag, nil
}

// answer is one answer being made: the object created for each Ask. It holds
// what belongs to that answer alone, the citation ledger and the tool events
// waiting to be delivered, beside the agent and the tools built once for the
// options.
//
// A tool runs on one of the agent's goroutines, never on the caller's. So a
// tool does not call the hooks itself: it hands the call over, and the
// goroutine that called Run delivers it as the answer goes on (ruling 9): as
// the stream reports the tools when the answer streams, and once the agent
// has returned when it does not.
type answer struct {
	opts      AnswerOptions
	retriever retrieval.TracedRetriever
	agent     invoker
	streamer  streamInvoker
	woca      *wocaBackend
	search    coretools.Tool
	ledger    *citationLedger
	pendingMu sync.Mutex
	pending   []func() // hook calls a tool handed over, in the order it made them
}

// handedEvidence is how a tool publishes evidence: handed over for the
// caller's goroutine.
func (a *answer) handedEvidence(hits []index.Hit) {
	a.handOver(func() { a.publish(hits) })
}

// handedToolEvent is how a tool reports a call of its own: the event is
// handed over for the caller's goroutine. A nil OnTool is skipped.
func (a *answer) handedToolEvent(name, input, phase string, err error) {
	if a.opts.OnTool == nil {
		return
	}
	a.handOver(func() { a.opts.OnTool(name, phase, input, err) })
}

// handOver queues fn, a hook call made from one of the agent's goroutines,
// for the goroutine that called Run.
func (a *answer) handOver(fn func()) {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	a.pending = append(a.pending, fn)
}

// deliver runs every hook call handed over so far. It is called on the
// goroutine that called Run only, so hooks never run on another goroutine or
// two at a time.
func (a *answer) deliver() {
	for _, fn := range a.takePending() {
		fn()
	}
}

// discardPending drops every hook call handed over and not yet delivered.
func (a *answer) discardPending() {
	_ = a.takePending()
}

// takePending takes what was handed over, leaving nothing behind.
func (a *answer) takePending() []func() {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	pending := a.pending
	a.pending = nil
	return pending
}

// publish hands evidence to the Sink and to OnEvidence, either of which may be
// nil.
func (a *answer) publish(hits []index.Hit) {
	if a.opts.Sink != nil {
		a.opts.Sink.Set(hits)
	}
	if a.opts.OnEvidence != nil {
		a.opts.OnEvidence(hits)
	}
}

// fsTools are the read-only file tools of the answer, over Root; none when
// Root is empty or is no folder.
func (a *answer) fsTools() []coretools.Tool {
	if len(a.opts.Roots) > 0 {
		return fsToolsMulti(a.opts.Roots, a.opts.FSDeny...)
	}
	if a.opts.Root == "" {
		return nil
	}
	return fsTools(a.opts.Root, a.opts.FSDeny...)
}

// reportedTools wraps simple tools so that each call is reported under the
// tool's name: a start, then an end or the error.
func reportedTools(tools []coretools.Tool, report func(name, input, phase string, err error)) []coretools.Tool {
	out := make([]coretools.Tool, 0, len(tools))
	for _, t := range tools {
		inner, name := t, t.Name()
		reported, err := coretools.NewSimple(name, inner.Description(), func(ctx context.Context, input string) (coretools.Result, error) {
			report(name, input, toolStart, nil)
			res, err := inner.Invoke(ctx, map[string]any{"tool_input": input})
			if err != nil {
				if errors.Is(err, errFSDenied) {
					report(name, input, toolDenied, err)
				} else {
					report(name, input, toolError, err)
				}
				return coretools.Result{}, err
			}
			report(name, input, toolEnd, nil)
			return res, nil
		})
		if err == nil {
			out = append(out, reported)
		}
	}
	return out
}

// answerFunc runs the agent on the assembled messages and returns the final
// answer. It is the only difference between an answer that streams and one
// that does not.
type answerFunc func(context.Context, []messages.Message) (string, error)

// streamState tracks the text delivered through a stream's hooks. Every
// answer path, including the intent routes and the deterministic fallbacks,
// hands its text to these hooks. The concatenation of the deltas after the
// resets therefore rebuilds the answer Run returns.
type streamState struct {
	inner     StreamHooks
	delivered bool
	text      strings.Builder
}

// hooks wraps the caller's hooks so every delta and reset updates the state.
func (s *streamState) hooks() StreamHooks {
	return StreamHooks{
		OnDelta: func(delta string) {
			if delta == "" {
				return
			}
			s.delivered = true
			s.text.WriteString(delta)
			if s.inner.OnDelta != nil {
				s.inner.OnDelta(delta)
			}
		},
		OnReset: func() {
			s.delivered = false
			s.text.Reset()
			if s.inner.OnReset != nil {
				s.inner.OnReset()
			}
		},
	}
}

// streaming reports whether the caller asked for answer text as deltas.
func (s *streamState) streaming() bool { return s.inner.OnDelta != nil }

// reset drops text already delivered before a deterministic answer replaces
// it. It does nothing when no text was delivered.
func (s *streamState) reset() {
	if !s.delivered {
		return
	}
	s.delivered = false
	s.text.Reset()
	if s.inner.OnReset != nil {
		s.inner.OnReset()
	}
}

// emit delivers one whole answer text that a non-streamed path produced.
func (s *streamState) emit(text string) {
	if text == "" || s.inner.OnDelta == nil {
		return
	}
	s.delivered = true
	s.text.WriteString(text)
	s.inner.OnDelta(text)
}

// reconcile makes the delivered text equal final. A provider can report a
// result text that differs from its deltas; the consumer then sees a reset
// and the final answer as one delta. Without a stream there is nothing to do.
func (s *streamState) reconcile(final string) {
	if s.inner.OnDelta == nil || s.text.String() == final {
		return
	}
	s.reset()
	s.emit(final)
}

// Run implements AnswerRunner.
func (a *answer) Run(ctx context.Context, history []Turn, question string, stream StreamHooks) (AnswerResult, error) {
	// The tracker makes OnDelta the one delivery channel of the answer text,
	// whatever route produced it. Every path hands its text to the tracked
	// hooks, so the deltas a host sees rebuild the answer Run returns.
	track := &streamState{inner: stream}
	wrapped := track.hooks()
	if a.woca != nil {
		fn := func(ctx context.Context, msgs []messages.Message) (string, error) {
			answer, err := a.woca.answer(ctx, msgs, wrapped, a.deliver)
			if err != nil && ctx.Err() == nil && a.opts.RetryStream {
				track.reset()
				fallback, retryErr := a.woca.answer(ctx, msgs, StreamHooks{}, a.deliver)
				if retryErr == nil {
					track.emit(fallback)
				}
				return fallback, retryErr
			}
			return answer, err
		}
		return a.run(ctx, history, question, track, fn)
	}
	if stream.OnDelta == nil && stream.OnReset == nil {
		return a.run(ctx, history, question, track, a.invokeAnswer)
	}
	return a.run(ctx, history, question, track, func(ctx context.Context, msgs []messages.Message) (string, error) {
		answer, err := a.streamAnswer(ctx, msgs, wrapped)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if !a.opts.RetryStream {
				return "", err
			}
			track.reset()
			fallback, retryErr := a.invokeAnswer(ctx, msgs)
			if retryErr == nil {
				track.emit(fallback)
			}
			return fallback, retryErr
		}
		return answer, nil
	})
}

// invokeAnswer runs the agent through Invoke and extracts the last AI message.
func (a *answer) invokeAnswer(ctx context.Context, msgs []messages.Message) (string, error) {
	out, err := a.agent.Invoke(ctx, msgs)
	a.deliver()
	if err != nil {
		return "", err
	}
	answer := lastAIAnswer(out)
	if answer == "" {
		return "", errors.New("no AI message in agent output")
	}
	return answer, nil
}

// streamAnswer drains the agent event stream and returns the text of the last
// model round that produced no tool calls. A ReAct agent may run several model
// rounds before answering: each round that ends in a tool call is a preamble
// ("let me look that up") and must not leak into the answer. Deltas are still
// pushed live through hooks.OnDelta, so hooks.OnReset tells the consumer to
// clear a preamble as soon as a tool round is detected.
//
// The upstream graph sometimes terminates a tool-using run with a wrapped
// context.Canceled that is not a caller cancellation. In that case the final
// answer text we already collected wins instead of restarting the agent via
// Invoke. A real caller cancellation (ctx.Err() != nil) is always propagated.
func (a *answer) streamAnswer(ctx context.Context, msgs []messages.Message, hooks StreamHooks) (string, error) {
	if a.streamer == nil {
		return "", errors.New("agent: streaming unavailable")
	}
	stream, err := a.streamer.StreamEvents(ctx, msgs)
	if err != nil {
		return "", err
	}
	defer stream.Close()

	var round strings.Builder // text of the model round in progress
	var final strings.Builder // text of the last round without tool calls
	delivered := false        // round text has been pushed through OnDelta
	seenModelEnd := false     // a model round has finished; tools can now be live

	discardRound := func() {
		if delivered && hooks.OnReset != nil {
			hooks.OnReset()
		}
		round.Reset()
		delivered = false
	}

	// What the tools hand over is delivered where the stream says the tools
	// are: as one starts, as one ends, and as the model round after the tools
	// begins. The agent runs the graph on its own goroutine and may finish a
	// tool before the caller has read the model round that asked for it, so
	// delivering anywhere else would let a tool's events overtake the reset
	// of that round. At these points the order is the stream's own.
	for {
		ev, ok, err := stream.Next(ctx)
		if err != nil {
			a.deliver()
			return "", err
		}
		if !ok {
			break
		}
		switch ev.Type {
		case agents.StreamNodeStart:
			if ev.Node == agents.ModelNodeName {
				// The graph can run a tool and queue its hooks before this
				// goroutine has read the model delta of the round that asked
				// for it. The first node_start is not a safe delivery point;
				// tool events and later model starts are.
				if seenModelEnd {
					a.deliver()
				}
				round.Reset()
				delivered = false
			}
		case agents.StreamModelDelta:
			// A tool-call or reasoning delta carries no text to render.
			if ev.Text != "" {
				round.WriteString(ev.Text)
				if hooks.OnDelta != nil {
					hooks.OnDelta(ev.Text)
					delivered = true
				}
			}
		case agents.StreamModelEnd:
			seenModelEnd = true
			if modelHasToolCalls(ev.Message) {
				discardRound()
				a.deliver()
			} else {
				final.Reset()
				final.WriteString(round.String())
			}
		case agents.StreamToolStart:
			// Belt and suspenders: some providers omit tool calls from the
			// model_end message but still dispatch tools.
			discardRound()
			a.deliver()
		case agents.StreamToolEnd:
			a.deliver()
		case agents.StreamEnd:
			if ev.Err != nil {
				if ctx.Err() != nil {
					a.deliver()
					return "", ctx.Err()
				}
				if errors.Is(ev.Err, context.Canceled) || errors.Is(ev.Err, context.DeadlineExceeded) {
					if answer := final.String(); strings.TrimSpace(answer) != "" {
						a.deliver()
						return answer, nil
					}
				}
				a.deliver()
				return "", ev.Err
			}
			// Some models emit only a terminal message without deltas or a
			// model_end event.
			if strings.TrimSpace(final.String()) == "" && ev.Message != nil {
				final.Reset()
				final.WriteString(ev.Message.Content)
			}
		}
	}
	a.deliver()
	answer := final.String()
	if strings.TrimSpace(answer) == "" {
		return "", errors.New("agent: empty answer stream")
	}
	return answer, nil
}

// modelHasToolCalls reports whether an assembled model message requested one
// or more tool calls. Those rounds are preambles, not the final answer.
func modelHasToolCalls(m *messages.Message) bool {
	return m != nil && (len(m.ToolCalls) > 0 || len(m.InvalidToolCalls) > 0)
}

// run holds the routing, retrieval and evidence logic of one answer. answerFn
// is the only branch that differs between an answer that streams and one that
// does not.
//
// The answer keeps no memory of its own (ruling 9): it never opens a session,
// never extracts facts and never writes a turn. The host's conversation memory
// arrives in AnswerOptions.Context and stands where the session block stood.
func (a *answer) run(ctx context.Context, history []Turn, question string, track *streamState, answerFn answerFunc) (result AnswerResult, retErr error) {
	// Whatever route produced the answer, the text delivered through the
	// stream hooks must rebuild it. reconcile repairs the rare provider whose
	// result text differs from its deltas.
	defer func() {
		if retErr == nil {
			track.reconcile(result.Answer)
		}
	}()
	turns := make([]retrieval.Turn, 0, len(history))
	for _, t := range history {
		turns = append(turns, retrieval.Turn{Role: t.Role, Content: t.Content})
	}

	lang := i18n.Parse(a.opts.Lang)
	qLang := answerLanguage(question, lang, a.activeLanguage())
	directive := answerDirective(qLang)
	meta := AnswerMeta{}
	mode := a.opts.IntentMode
	if mode == "" {
		mode = intent.ModeAdaptive
	}
	intentRun := retrieval.Run{Name: "intent", Configured: mode, Ran: "off"}
	genRun := retrieval.Run{Name: "generation", Configured: "always"}
	limitReached := false
	var decision intent.Decision
	switch {
	case mode == intent.ModeDeepRAG:
		// The pinned mode needs no classifier and asks no model to route.
		// The answer still takes the full, history-aware retrieval path.
		decision = intent.Decision{Intent: intent.DeepRAG, Engine: intent.EngineDeepRAG, Reason: "pinned"}
		intentRun.Ran = "deep_rag"
	case a.opts.Classifier != nil:
		decision = a.opts.Classifier.Classify(ctx, question)
		intentRun.Ran = decision.Engine
	default:
		decision = intent.Decision{Intent: intent.RAG, Engine: intent.EngineOff, Reason: "disabled"}
	}
	if err := ctx.Err(); err != nil {
		return AnswerResult{ActiveLang: string(qLang), Intent: intentRun, Generation: genRun}, err
	}
	meta.Intent = decision.Intent
	meta.IntentReason = decision.Reason
	meta.IntentEngine = decision.Engine

	// Each answer starts afresh: the ledger is emptied, so citation numbers
	// start at [1] again, and whatever a run before left undelivered is
	// dropped with it.
	a.ledger.Reset()
	a.discardPending()

	// The direct route never touches the vector store. Answer with one short
	// model call and publish empty evidence so a previous result clears.
	if decision.Intent == intent.Direct {
		hits := []index.Hit{}
		a.publish(hits)
		genRun.Ran = "model"
		answer := a.answerDirect(ctx, question, qLang, track)
		if err := ctx.Err(); err != nil {
			return AnswerResult{Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, err
		}
		return AnswerResult{Answer: answer, Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, nil
	}

	var raw []index.Hit
	var err error
	if decision.Intent == intent.QuickRAG {
		if quick, ok := a.retriever.(retrieval.QuickRetriever); ok {
			raw, err = quick.SearchQuick(ctx, question, a.opts.TopK)
		} else {
			raw, err = a.retriever.Search(ctx, question, a.opts.TopK)
		}
	} else {
		raw, err = a.retriever.SearchWithHistory(ctx, question, a.opts.TopK, turns)
	}
	hits := append([]index.Hit{}, raw...)
	numbers, allHits := a.ledger.Register(hits)
	a.publish(allHits)

	// Surface the condense gate's result to the host.
	if reporter, ok := a.retriever.(retrieval.CondenseReporter); ok {
		cm := reporter.LastCondense()
		meta.Condensed = cm.Applied
		meta.Original = cm.Original
		meta.Rewritten = cm.Rewritten
		meta.Method = cm.Method
		meta.SearchQuery = cm.SearchQuery
		meta.QueryLang = cm.QueryLang
		meta.KBLang = cm.KBLang
		meta.Translated = cm.Translated
		meta.TranslateFrom = cm.TranslateFrom
		meta.TranslateTo = cm.TranslateTo
	}

	// A cancelled run must not fabricate a fallback answer.
	if err := ctx.Err(); err != nil {
		return AnswerResult{Hits: hits, ActiveLang: string(qLang), Generation: genRun}, err
	}

	if err != nil {
		genRun.Ran, genRun.Err = "extractive", err
		answer := fallbackAnswer(hits, fmt.Errorf("agent: retrieve evidence: %w", err), qLang)
		track.emit(answer)
		meta.Degraded, meta.Reason = true, "retrieval_failed"
		return AnswerResult{Answer: answer, Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, nil
	}
	// Production RAG refuses when retrieval found nothing. Sending an empty
	// evidence block to an LLM invites hallucination and wastes a call; the
	// grounded system prompt already defines the refusal wording.
	if len(hits) == 0 {
		key := "answer.no_evidence_en"
		if qLang == i18n.LangZh {
			key = "answer.no_evidence_zh"
		}
		answer := qLang.T(key)
		track.emit(answer)
		meta.Degraded, meta.Reason = true, "no_evidence"
		return AnswerResult{Answer: answer, Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, nil
	}
	// Assemble the grounded prompt under the character budget. The host's
	// conversation memory is injected every round, exactly like Porto's
	// orchestrator.py prompt_parts. The question is placed before the evidence
	// so TrimToBudget always preserves it.
	sys := systemPrompt(qLang, directive)
	parts := []string{sys, qLang.Tf("prompt.question", question)}
	if block := a.opts.Context; block != "" {
		parts = append(parts, qLang.Tf("prompt.facts", block))
	}
	// Keep every citation as its own part. TrimToBudget then drops whole
	// trailing snippets instead of cutting a numbered passage in half.
	parts = append(parts, qLang.Tf("prompt.evidence", ""))
	parts = append(parts, retrieval.FormatCitationParts(hits, numbers, a.opts.ContextMaxChunkChars)...)
	parts = retrieval.TrimToBudget(parts, a.opts.ContextCharBudget)

	// Turn the trimmed parts into system + human messages: the first part is the
	// grounding system prompt, the rest (question, then evidence) become one
	// human message. Then keep buildMessages for the chat history and the final
	// Human(question); drop its leading system prompt so evidence reaches the
	// model before the history.
	msgs := make([]messages.Message, 0, len(parts)+len(history)+2)
	systemPart := sys
	if len(parts) > 0 {
		systemPart = parts[0]
	}
	msgs = append(msgs, messages.System(systemPart))
	if len(parts) > 1 {
		msgs = append(msgs, messages.Human(strings.Join(parts[1:], "\n\n")))
	}
	base := buildMessagesLang(history, question+"\n\n"+directive, sys)
	msgs = append(msgs, base[1:]...)

	answer, invokeErr := answerFn(ctx, msgs)
	if err := ctx.Err(); err != nil {
		return AnswerResult{Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, err
	}
	var recursionErr *graphtypes.GraphRecursionError
	if errors.As(invokeErr, &recursionErr) {
		limitReached = true
	}
	genRun.Ran, genRun.Err = "model", invokeErr
	if answer == "" {
		if invokeErr == nil {
			invokeErr = errors.New("no AI message in agent output")
		}
		genRun.Ran = "extractive"
		// The note of the fallback is in the configured language, as it
		// always was; the refusal and the retrieval fallback use the answer's.
		answer = fallbackAnswer(hits, invokeErr, lang)
		track.reset()
		track.emit(answer)
		meta.Degraded, meta.Reason = true, "llm_failed"
	}
	return AnswerResult{Answer: answer, Hits: hits, Meta: meta, Intent: intentRun, Generation: genRun, LimitReached: limitReached, ActiveLang: string(qLang)}, nil
}

// activeLanguage is the language carried in from the answer before, or none
// when the options carry none.
func (a *answer) activeLanguage() i18n.Lang {
	if a.opts.ActiveLang == "" {
		return ""
	}
	return i18n.Parse(a.opts.ActiveLang)
}

// answerDirect answers a greeting or smalltalk message without retrieval. The
// intent provider's model serves this call, as it does the routing: the
// IntentModel when the options name one, and the Model otherwise. It streams
// through the model's Stream when the caller asked for deltas, and falls back
// to one Invoke when that model cannot stream. A failed call degrades to a
// fixed greeting so the TUI never shows an error for a "hello".
func (a *answer) answerDirect(ctx context.Context, question string, lang i18n.Lang, track *streamState) string {
	key := "intent.direct_en"
	fallback := "intent.fallback_en"
	if lang == i18n.LangZh {
		key, fallback = "intent.direct_zh", "intent.fallback_zh"
	}
	model := a.opts.IntentModel
	if model == nil {
		model = a.opts.Model
	}
	if model == nil {
		text := lang.T(fallback)
		track.emit(text)
		return text
	}
	system := lang.T(key)
	if track.streaming() {
		if stream := StreamWith(model); stream != nil {
			text, err := stream(ctx, system, question, track.hooks())
			if err == nil && strings.TrimSpace(text) != "" {
				return text
			}
			track.reset()
		}
	}
	answer, err := CompleteWith(model)(ctx, system, question)
	if err != nil || strings.TrimSpace(answer) == "" {
		text := lang.T(fallback)
		track.emit(text)
		return text
	}
	text := strings.TrimSpace(answer)
	track.emit(text)
	return text
}

// StreamCompleteFunc streams one completion through hooks and returns the
// full text. It is the streaming counterpart of retrieval.CompleteFunc.
type StreamCompleteFunc func(ctx context.Context, system, user string, hooks StreamHooks) (string, error)

// StreamWith adapts a chat model into a streaming completion. It uses the
// model's Stream method, so a provider that serves server-sent events
// delivers incremental text. A model without a working stream returns an
// error; the caller then falls back to CompleteWith. When a stream fails
// after it delivered text, StreamWith calls hooks.OnReset so the consumer
// drops the partial text before a fallback is delivered.
func StreamWith(model language.ChatModel) StreamCompleteFunc {
	if model == nil {
		return nil
	}
	return func(ctx context.Context, system, user string, hooks StreamHooks) (string, error) {
		msgs := []messages.Message{messages.System(system), messages.Human(user)}
		stream, err := model.Stream(ctx, msgs)
		if err != nil {
			return "", fmt.Errorf("agent: stream completion: %w", err)
		}
		defer stream.Close()

		var b strings.Builder
		delivered := false
		drop := func() {
			if delivered && hooks.OnReset != nil {
				hooks.OnReset()
			}
			delivered = false
		}
		for {
			chunk, ok, err := stream.Next(ctx)
			if err != nil {
				drop()
				return "", err
			}
			if !ok {
				break
			}
			if chunk.Content == "" {
				continue
			}
			b.WriteString(chunk.Content)
			if hooks.OnDelta != nil {
				hooks.OnDelta(chunk.Content)
				delivered = true
			}
		}
		if strings.TrimSpace(b.String()) == "" {
			drop()
			return "", errors.New("agent: stream completion returned empty content")
		}
		return b.String(), nil
	}
}

// CompleteWith adapts a chat model into the single completion function the
// retrieval pipeline and the intent classifier call. A nil model gives a nil
// function: whoever needs one then runs as unavailable. It never logs a key.
// An empty model reply is treated as an error so the retrieval pipeline can
// fail open to plain retrieval.
func CompleteWith(model language.ChatModel) retrieval.CompleteFunc {
	if model == nil {
		return nil
	}
	return func(ctx context.Context, system, user string) (string, error) {
		msgs := []messages.Message{messages.System(system), messages.Human(user)}
		resp, err := model.Invoke(ctx, msgs)
		if err != nil {
			return "", fmt.Errorf("agent: completion: %w", err)
		}
		if resp.Content == "" {
			return "", errors.New("agent: completion returned empty content")
		}
		return resp.Content, nil
	}
}

// buildMessages assembles the system prompt, the last maxHistoryTurns turns,
// and the current question. Unknown roles are ignored.
func buildMessages(history []Turn, question string) []messages.Message {
	return buildMessagesLang(history, question, systemPrompt(i18n.LangEn, answerDirectiveEn))
}

func buildMessagesLang(history []Turn, question, sys string) []messages.Message {
	msgs := make([]messages.Message, 0, len(history)+2)
	msgs = append(msgs, messages.System(sys))
	start := 0
	if len(history) > maxHistoryTurns {
		start = len(history) - maxHistoryTurns
	}
	for _, t := range history[start:] {
		switch t.Role {
		case "user":
			msgs = append(msgs, messages.Human(t.Content))
		case "assistant":
			msgs = append(msgs, messages.AI(t.Content))
		}
	}
	return append(msgs, messages.Human(question))
}

// lastAIAnswer returns the content of the last AI message with non-empty
// content, or "" when there is none.
func lastAIAnswer(out []messages.Message) string {
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role == messages.RoleAI && out[i].Content != "" {
			return out[i].Content
		}
	}
	return ""
}

// fallbackAnswer builds a deterministic extractive answer from the top three
// hits. cause is the failure that triggered the fallback and is surfaced in a
// short note so users know the LLM did not produce the answer.
func fallbackAnswer(hits []index.Hit, cause error, lang i18n.Lang) string {
	var b strings.Builder
	b.WriteString(lang.Tf("fallback.llm_unavailable", cause))
	b.WriteString("\n\n")
	b.WriteString(formatEvidence(hits, 3))
	return b.String()
}
