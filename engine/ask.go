package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/intent"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
)

// AskRequest is one question over what a knowledge base's index holds. The
// options carry what the request would index with only through the profile:
// an ask never builds anything.
type AskRequest struct {
	KBs        []KB // one or more
	Question   string
	History    []Turn
	Context    string             // optional text the host supplies from its own conversation memory; placed before the evidence
	ActiveLang Lang               // the answer language carried from the previous turn; "" = none
	Model      language.ChatModel // required
	Profile    Profile
	Options    QueryOptions
	Policy     Policy
}

// The tools an answer can call, as OnTool names them, and the phases a tool
// call is reported in: it starts, and then ends or fails. "denied" is never
// reported in this release (ledger ruling P84).
const (
	ToolKbSearch = "kb_search"
	ToolLS       = "ls"
	ToolGlob     = "glob"
	ToolGrep     = "grep"
	ToolReadFile = "read_file"

	ToolStart  = "start"
	ToolEnd    = "end"
	ToolDenied = "denied"
	ToolError  = "error"
)

// ToolEvent is one call of a tool of an answer, as OnTool reports it.
type ToolEvent struct {
	Name  string // one of the tools above
	Phase string // start | end | denied | error
	Input string // what the model passed the tool
	Err   error  // the error of an error event; nil otherwise
}

// Hooks are the callbacks an Ask calls as the answer is made. Each may be
// nil. They run on the goroutine that called Ask, one at a time: OnStage for
// the index and then for each stage of the answer's own retrieval;
// OnEvidence for the evidence the answer is built on, and again when a
// kb_search call adds to it; OnTool as the tools run; and OnDelta and OnReset
// as the answer streams, a tool round's events coming after the reset that
// drops its preamble.
type Hooks struct {
	OnStage    func(StageReport)
	OnEvidence func([]Hit)
	OnTool     func(ToolEvent)
	OnDelta    func(string)
	OnReset    func()
}

// Status says how the answer of an Outcome came about.
type Status string

const (
	StatusAnswered   Status = "answered"
	StatusDegraded   Status = "degraded"
	StatusExtractive Status = "extractive"
	StatusRefused    Status = "refused"
)

// Outcome is what a successful Ask returns.
//
// Hits is the evidence the answer is built on, in citation order: the passage
// the answer cites as [1] is the first of them, whoever found it, the answer's
// own retrieval or a kb_search call. Stages holds the index stage and the
// stages of the answer's own retrieval, in the order they ran; the intent
// stage arrives with task 2.2 and generation with task 2.3. Warnings is nil
// in this release: the stale-index warning arrives with task 2.1.
type Outcome struct {
	Status     Status
	Answer     string
	Hits       []Hit // one list in global order across the knowledge bases
	Stages     []StageReport
	KBs        []IndexInfo // in request order
	Warnings   []Warning
	ActiveLang Lang // the language this answer used; carry it into the next request
}

// Ask answers a question from what a knowledge base's index holds: it
// retrieves the evidence, has the request's Model answer from it, and reports
// how each stage ran and how the answer came about. It embeds nothing and
// writes nothing.
//
// In this release req.KBs holds exactly one knowledge base: none, or more
// than one, is INVALID_ARGUMENT, as an ask over several arrives with task 4.4
// (ruling P78). So are a blank Question, an unknown Profile or Policy, and a
// value of an Options field the contract does not list; a nil Model is
// MODEL_REQUIRED. None of them resolves or loads anything. PolicyStrict is
// refused the same way until the phase 2 task that brings strict asking
// (ruling P80).
//
// The index is loaded as a Search loads it: with the embedder recorded in its
// file, never downloaded, and with the same errors naming the knowledge base
// and the index stage. The ask's options reach the retrieval pipeline of the
// answer's own retrieval and of every kb_search call; the request's Model
// serves them as it serves the classifier and the agent.
//
// Under PolicyLenient, which is the only policy served, a stage that cannot
// run falls back and its StageReport says why, and so does the answer: when
// retrieval finds nothing the outcome is refused and the model is not asked;
// when the model gives no answer the outcome is the extractive fallback,
// extractive; otherwise answered. The degraded status derived from the stage
// reports arrives with tasks 2.3 and 2.4 (ruling P79). A failed outcome is
// only ever an error: the call returns an *Error and no Outcome.
//
// The engine keeps no conversation memory (spec §19 ruling 9): what a
// conversation remembers between two asks is the host's, passed in Context
// and ActiveLang and read back in Outcome.ActiveLang.
//
// hooks, whose members may be nil, run on the caller's goroutine and never
// concurrently. A closed engine answers ENGINE_CLOSED and a cancelled ctx
// CANCELED, with no outcome.
func (e *Engine) Ask(ctx context.Context, req AskRequest, hooks Hooks) (Outcome, error) {
	if err := e.checkOpen(); err != nil {
		return Outcome{}, err
	}
	options, notes, err := checkAskRequest(req)
	if err != nil {
		return Outcome{}, err
	}
	kb, err := e.resolveKB(req.KBs[0])
	if err != nil {
		return Outcome{}, err
	}
	if err := canceled(ctx, kb.ID); err != nil {
		return Outcome{}, err
	}

	// The index stage, as a Search's: ready, or refused with the error of
	// the call.
	start := time.Now()
	loaded, err := e.load(kb)
	if err != nil {
		report := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "refused", Duration: time.Since(start)}
		var refused *Error
		if errors.As(err, &refused) && refused != nil && refused.Stage == StageIndex {
			report.Err = refused
			reportStage(hooks.OnStage, report)
		}
		return Outcome{}, err
	}
	if err := canceled(ctx, kb.ID); err != nil {
		return Outcome{}, err
	}
	opened, err := e.kbs.open(loaded)
	if err != nil {
		return Outcome{}, failed(kb.ID, fmt.Errorf("build the retriever of %s: %w", kb.IndexPath, err))
	}
	if opened.store == nil || opened.ret == nil {
		return Outcome{}, failed(kb.ID, fmt.Errorf("the index of %s is no longer in memory", kb.IndexPath))
	}
	stale, embedder, err := staleAgainst(req.Profile, opened.store)
	if err != nil {
		return Outcome{}, atStage(StageIndex, forKB(kb.ID, err))
	}
	indexReport := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "ready", Duration: time.Since(start)}
	reportStage(hooks.OnStage, indexReport)

	// The answer, created for this ask alone, with its evidence and tools
	// reported to the hooks. The request's model reaches the retrieval
	// stages and the kb_search tool through the context of the run.
	retriever := newAskRetriever(opened.ret, retrievalSettings(options, embedder), hooks.OnStage)
	// The evidence of the outcome is the last list published, and the hook
	// is handed a copy of it: what a host does with what it was told must not
	// change what the call returns.
	var evidence []Hit
	publish := func(hits []index.Hit) {
		evidence = hitsFrom(kb.ID, hits, kb.Root)
		if hooks.OnEvidence != nil {
			hooks.OnEvidence(slices.Clone(evidence))
		}
	}
	run, err := agent.NewAnswer(agent.AnswerOptions{
		Model:                req.Model,
		Retriever:            retriever,
		Classifier:           intent.New(string(options.IntentMode), string(options.Language), intent.CompleteFunc(completeWith(req.Model))),
		Root:                 kb.Root,
		FSDeny:               options.FSDeny,
		Agent:                options.Agent,
		MaxIterations:        options.MaxToolRounds,
		TopK:                 options.TopK,
		ContextCharBudget:    options.ContextCharBudget,
		ContextMaxChunkChars: options.ContextMaxChunkChars,
		Timeout:              options.Timeout,
		Context:              req.Context,
		Lang:                 string(options.Language),
		ActiveLang:           string(req.ActiveLang),
		OnEvidence:           publish,
		OnTool: func(name, phase, input string, err error) {
			if hooks.OnTool != nil {
				hooks.OnTool(ToolEvent{Name: name, Phase: phase, Input: input, Err: err})
			}
		},
	})
	if err != nil {
		return Outcome{}, &Error{Code: CodeStageFailed, Stage: StageGeneration, KB: kb.ID, Cause: fmt.Errorf("build the answer: %w", err)}
	}
	history := make([]agent.Turn, len(req.History))
	for i, t := range req.History {
		history[i] = agent.Turn{Role: t.Role, Content: t.Content}
	}
	answer, err := run.Run(withComplete(ctx, completeWith(req.Model)), history, req.Question,
		agent.StreamHooks{OnDelta: hooks.OnDelta, OnReset: hooks.OnReset})
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, canceled(ctx, kb.ID)
		}
		return Outcome{}, &Error{Code: CodeStageFailed, Stage: StageGeneration, KB: kb.ID, Cause: err}
	}

	if evidence == nil {
		evidence = []Hit{}
	}
	out := Outcome{
		Status:     askStatus(answer.Meta),
		Answer:     answer.Answer,
		Hits:       evidence,
		Stages:     append([]StageReport{indexReport}, retriever.stages()...),
		KBs:        []IndexInfo{searchedInfo(kb, opened, stale, options, notes)},
		ActiveLang: Lang(answer.ActiveLang),
	}
	return out, nil
}

// checkAskRequest refuses what no ask can take, before anything is resolved
// or loaded, and returns the options an ask runs with and what the profile
// forced. Its errors are all INVALID_ARGUMENT but a missing Model, which is
// MODEL_REQUIRED.
func checkAskRequest(req AskRequest) (QueryOptions, []PolicyNote, error) {
	if n := len(req.KBs); n != 1 {
		return QueryOptions{}, nil, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("AskRequest.KBs holds %d knowledge bases, want exactly 1", n),
		}
	}
	if strings.TrimSpace(req.Question) == "" {
		return QueryOptions{}, nil, &Error{Code: CodeInvalidArgument, Cause: errors.New("AskRequest.Question is blank")}
	}
	policy, err := policyOf(req.Policy)
	if err != nil {
		return QueryOptions{}, nil, err
	}
	if policy == PolicyStrict {
		return QueryOptions{}, nil, &Error{
			Code:  CodeInvalidArgument,
			Cause: errors.New("Policy \"strict\" is not available in this version"),
		}
	}
	if req.Model == nil {
		return QueryOptions{}, nil, &Error{Code: CodeModelRequired, Cause: errors.New("AskRequest.Model is nil")}
	}
	return resolveQuery(req.Profile, req.Options)
}

// askStatus says how an answer came about, from what the answer reports of
// itself: a refusal when its retrieval found nothing, the extractive
// fallback when the model gave no answer, and the model's answer otherwise.
// The status derived from the stage reports, degraded included, arrives with
// tasks 2.3 and 2.4 (ruling P79).
func askStatus(meta agent.AnswerMeta) Status {
	switch meta.Reason {
	case "no_evidence":
		return StatusRefused
	case "llm_failed", "retrieval_failed":
		return StatusExtractive
	}
	return StatusAnswered
}

// hitsFrom is what a host receives for the hits of the knowledge base kb,
// whose root is root.
func hitsFrom(kb string, hits []index.Hit, root string) []Hit {
	out := make([]Hit, len(hits))
	for i, h := range hits {
		out[i] = hitFrom(kb, h, root)
	}
	return out
}

// askRetriever is the retriever of one Ask: the knowledge base's cached
// retriever under this ask's settings.
//
// The answer object does not take the cached retriever bare. That retriever is
// built once for a knowledge base and keeps no settings of its own: it answers
// Search, SearchWithHistory and SearchQuick with the defaults, and the
// settings of a request reach its pipeline only through Run, which the answer
// never calls. Its Search methods also return the hits alone, and an Ask
// reports the stages of its own retrieval. So every call the answer and its
// kb_search tool make is turned into a Run with the ask's settings, and the
// first of them, the answer's own retrieval, is kept for its stages. The
// cached retriever, and the BM25 index it owns, stay shared (ruling P85).
type askRetriever struct {
	inner    retrieval.TracedRetriever
	settings retrieval.Settings
	onStage  func(StageReport)

	mu   sync.Mutex
	runs []retrieval.Run // the stages of the answer's own retrieval, once it ran
	ran  bool
}

func newAskRetriever(inner retrieval.TracedRetriever, settings retrieval.Settings, onStage func(StageReport)) *askRetriever {
	return &askRetriever{inner: inner, settings: settings, onStage: onStage}
}

// run makes one retrieval with the ask's settings, as the cached retriever's
// own Search methods would with theirs.
func (r *askRetriever) run(ctx context.Context, in retrieval.Input) ([]index.Hit, error) {
	result, err := r.inner.Run(ctx, r.settings, in)
	r.keep(result.Runs)
	return result.Hits, err
}

// keep records the runs of the answer's own retrieval, which is the first
// call: the answer retrieves before it runs its agent, and the kb_search tool
// only inside it. It reports them through onStage from the goroutine that
// made the call, which is the one that called Ask.
func (r *askRetriever) keep(runs []retrieval.Run) {
	r.mu.Lock()
	if r.ran {
		r.mu.Unlock()
		return
	}
	r.ran, r.runs = true, runs
	r.mu.Unlock()
	for _, run := range runs {
		reportStage(r.onStage, stageFrom(run))
	}
}

// stages is the StageReport of every run of the answer's own retrieval, and
// none when the answer never retrieved.
func (r *askRetriever) stages() []StageReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ran {
		return nil
	}
	out := make([]StageReport, len(r.runs))
	for i, run := range r.runs {
		out[i] = stageFrom(run)
	}
	return out
}

// Search implements the Retriever the answer's kb_search tool calls.
func (r *askRetriever) Search(ctx context.Context, query string, k int) ([]index.Hit, error) {
	return r.run(ctx, retrieval.Input{Query: query, K: k})
}

// SearchQuick implements the quick_rag route.
func (r *askRetriever) SearchQuick(ctx context.Context, query string, k int) ([]index.Hit, error) {
	return r.run(ctx, retrieval.Input{Query: query, K: k, Quick: true})
}

// SearchWithHistory is the full route, with the turns before the question.
func (r *askRetriever) SearchWithHistory(ctx context.Context, query string, k int, history []retrieval.Turn) ([]index.Hit, error) {
	return r.run(ctx, retrieval.Input{Query: query, K: k, History: history})
}

// Run is the traced entry point, with the settings of the caller.
func (r *askRetriever) Run(ctx context.Context, s retrieval.Settings, in retrieval.Input) (retrieval.Result, error) {
	return r.inner.Run(ctx, s, in)
}

// LastCondense is the condense gate's result of the last retrieval, as the
// cached retriever reports it, so the answer's diagnostics read the same as
// they always did. It is the zero value when that retriever reports none.
func (r *askRetriever) LastCondense() retrieval.CondenseMeta {
	if reporter, ok := r.inner.(retrieval.CondenseReporter); ok {
		return reporter.LastCondense()
	}
	return retrieval.CondenseMeta{}
}
