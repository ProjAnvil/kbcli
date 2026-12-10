package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/ProjAnvil/kbcli/engine/agent"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
)

// newAnswerRunner builds the answer object of one ask. It is a package
// variable so a test can stand in for the agent without a live model.
var newAnswerRunner = agent.NewAnswer

// newClassifier builds the intent classifier of one ask. It is a package
// variable so a test can count constructions: a deep RAG ask builds none.
var newClassifier = intent.New

// AskRequest is one question over what a knowledge base's index holds. The
// options carry what the request would index with only through the profile:
// an ask never builds anything.
type AskRequest struct {
	KBs         []KB // one or more
	Question    string
	History     []Turn
	Context     string             // optional text the host supplies from its own conversation memory; placed before the evidence
	ActiveLang  Lang               // the answer language carried from the previous turn; "" = none
	Model       language.ChatModel // required
	IntentModel language.ChatModel // optional; nil = Model. The intent classifier and the direct answer use it (spec §19 ruling 13)
	Profile     Profile
	Options     QueryOptions
	Policy      Policy
}

// The tools an answer can call, as OnTool names them, and the phases a tool
// call is reported in: it starts, and then ends, fails or is denied by FSDeny
// (ledger ruling P84).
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
//
// OnDelta is the single delivery channel of the answer text, whatever intent
// the router chose and whatever fallback ran. When OnDelta is set, the
// concatenation of its deltas after the OnReset calls equals Outcome.Answer:
// the direct route streams one completion, the grounded routes stream their
// generation, and the refusal and the extractive fallbacks deliver their
// whole text as one delta. A host can therefore render a live answer without
// knowing which route produced it.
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

// AnswerMeta is the diagnostic context of one answer, as the engine hands it
// to its host. The TUI shows these values in its status line and the CLI
// reports them in `kbcli ask --json`, so they pass through unchanged: the
// status of an Outcome is not enough to rebuild them (ruling P89). The facts,
// session title and summary counts stay the host's own.
type AnswerMeta struct {
	Intent, IntentReason, IntentEngine       string
	Condensed                                bool
	Original, Rewritten, Method, SearchQuery string
	QueryLang, KBLang                        string
	Translated                               bool
	TranslateFrom, TranslateTo               string
	Degraded                                 bool
	Reason                                   string
}

// answerMetaFrom copies the answer object's diagnostics into the engine's
// public type. It is the only bridge between the two: adding a field here
// means adding it to the copy as well.
func answerMetaFrom(meta agent.AnswerMeta) AnswerMeta {
	return AnswerMeta{
		Intent:        meta.Intent,
		IntentReason:  meta.IntentReason,
		IntentEngine:  meta.IntentEngine,
		Condensed:     meta.Condensed,
		Original:      meta.Original,
		Rewritten:     meta.Rewritten,
		Method:        meta.Method,
		SearchQuery:   meta.SearchQuery,
		QueryLang:     meta.QueryLang,
		KBLang:        meta.KBLang,
		Translated:    meta.Translated,
		TranslateFrom: meta.TranslateFrom,
		TranslateTo:   meta.TranslateTo,
		Degraded:      meta.Degraded,
		Reason:        meta.Reason,
	}
}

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
	ActiveLang Lang       // the language this answer used; carry it into the next request
	Meta       AnswerMeta // the answer's diagnostics; the zero value when no answer ran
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
// MODEL_REQUIRED, which an IntentModel does not stand in for. None of them
// resolves or loads anything.
//
// The index is loaded as a Search loads it: with the embedder recorded in its
// file, never downloaded, and with the same errors naming the knowledge base
// and the index stage. The ask's options reach the retrieval pipeline of the
// answer's own retrieval and of every kb_search call; the request's Model
// serves them as it serves the agent, and the intent classifier and the direct
// answer to a greeting run on IntentModel when the request names one, and on
// Model otherwise (spec §19 ruling 13).
//
// Under PolicyLenient a stage that cannot run falls back and its StageReport
// says why, and so does the answer: when retrieval finds nothing the outcome
// is refused and the model is not asked; when the model gives no answer the
// outcome is the extractive fallback, extractive; otherwise answered. The
// degraded status is derived from the stage reports (ruling P79). Under
// PolicyStrict a fallback in the intent, retrieval or generation stages fails
// the call instead, with the code and stage Search would report. A failed
// outcome is only ever an error: the call returns an *Error and no Outcome.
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
	policy, _ := policyOf(req.Policy)
	if len(req.KBs) > 1 {
		return e.askMany(ctx, req, hooks, options, notes, policy)
	}
	kb, err := e.resolveKB(req.KBs[0])
	if err != nil {
		return Outcome{}, err
	}
	if err := canceled(ctx, kb.ID); err != nil {
		return Outcome{}, err
	}

	// The index stage, as a Search's.
	opened, stale, embedder, indexReport, err := e.openIndex(ctx, kb, req.Profile, options, hooks.OnStage)
	if err != nil {
		return Outcome{}, err
	}
	setup := askSetup{
		ret:         opened.ret,
		settings:    retrievalSettings(options, embedder),
		indexReport: indexReport,
		infos:       []IndexInfo{searchedInfo(kb, opened, stale, options, notes)},
		warnings:    staleWarning(kb.ID, stale, policy),
		roots:       []agent.Root{{ID: kb.ID, Path: kb.Root}},
		id:          kb.ID,
	}
	return e.runAsk(ctx, req, hooks, options, policy, setup)
}

// askSetup is what an ask needs after its index stage: the one retriever
// (which may search several knowledge bases), the stages it will report, the
// knowledge bases in request order, the file roots and the warnings from the
// indexes it searched.
type askSetup struct {
	ret         retrieval.TracedRetriever
	settings    retrieval.Settings
	indexReport StageReport
	infos       []IndexInfo
	warnings    []Warning
	roots       []agent.Root
	id          string
}

// staleWarning is the under-PolicyLenient warning for an index whose ingest
// settings drifted.
func staleWarning(id string, stale []string, policy Policy) []Warning {
	if len(stale) == 0 || policy == PolicyStrict {
		return nil
	}
	return []Warning{{
		Kind: WarningStaleIndex,
		KB:   id,
		Err: &Error{
			Code:  CodeIndexIncompatible,
			Stage: StageIndex,
			KB:    id,
			Cause: fmt.Errorf("the index is stale: %s", strings.Join(stale, ", ")),
		},
	}}
}

// runAsk makes the answer over setup. It is shared by the one-KB and the
// several-KB paths: only the index stage and the retriever differ.
func (e *Engine) runAsk(ctx context.Context, req AskRequest, hooks Hooks, options QueryOptions, policy Policy, setup askSetup) (Outcome, error) {
	retriever := newAskRetriever(setup.ret, setup.settings, hooks.OnStage)

	// A deep RAG ask builds no classifier at all: the answer pins itself to
	// the full pipeline. Other modes build one on the request's IntentModel
	// (ruling 13), and the capture below remembers why the rule router took
	// over so the intent stage can report the model's error.
	var intentErr error
	var classifier *intent.Classifier
	if options.IntentMode != IntentDeepRAG {
		classifier = newClassifier(string(options.IntentMode), string(options.Language),
			intent.CompleteFunc(func(ctx context.Context, system, user string) (string, error) {
				out, err := completeWith(intentModelOf(req))(ctx, system, user)
				if err != nil {
					intentErr = err
				}
				return out, err
			}))
	}
	// The evidence of the outcome is the last list published, and the hook
	// is handed a copy of it: what a host does with what it was told must not
	// change what the call returns.
	var evidence []Hit
	publish := func(hits []index.Hit) {
		evidence = hitsFromRoots(setup.roots, hits)
		if hooks.OnEvidence != nil {
			hooks.OnEvidence(slices.Clone(evidence))
		}
	}
	run, err := newAnswerRunner(agent.AnswerOptions{
		Model:       req.Model,
		IntentModel: req.IntentModel,
		Retriever:   retriever,
		// The classifier runs on the request's IntentModel when it names one,
		// and on its Model otherwise, as the direct answer does (spec §19
		// ruling 13).
		Classifier: classifier,
		IntentMode: string(options.IntentMode),
		// A strict ask does not re-run a failed stream through Invoke.
		RetryStream:          policy != PolicyStrict,
		Roots:                setup.roots,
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
		return Outcome{}, &Error{Code: CodeStageFailed, Stage: StageGeneration, KB: setup.id, Cause: fmt.Errorf("build the answer: %w", err)}
	}
	history := make([]agent.Turn, len(req.History))
	for i, t := range req.History {
		history[i] = agent.Turn{Role: t.Role, Content: t.Content}
	}
	answer, err := run.Run(withComplete(ctx, completeWith(req.Model)), history, req.Question,
		agent.StreamHooks{OnDelta: hooks.OnDelta, OnReset: hooks.OnReset})
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, canceled(ctx, setup.id)
		}
		return Outcome{}, &Error{Code: CodeStageFailed, Stage: StageGeneration, KB: setup.id, Cause: err}
	}

	// A rule route that took over from a failing model says why in the
	// intent stage, so a lenient host can see the fallback and a strict one
	// can fail on it. The answer object only knows the decision, not the
	// model's error, so the engine fills it in from the capture above.
	if answer.Meta.IntentEngine == "rule" && intentErr != nil {
		answer.Intent.Err = intentErr
	}
	var intentReport StageReport
	if answer.Intent.Name != "" {
		intentReport = stageFrom(answer.Intent)
	}
	if policy == PolicyStrict {
		if strictErr := strictIntentError(answer.Intent, false); strictErr != nil {
			return Outcome{}, strictErr
		}
		// The retrieval stages run before the answer is written, so a stage
		// that fell back fails the call before a generation fallback does,
		// with the same code and stage Search would report for it.
		if strictErr := strictSearchError(retriever.allRuns(), req.Model == nil); strictErr != nil {
			return Outcome{}, strictErr
		}
		if strictErr := strictGenerationError(answer.Generation, answer.LimitReached); strictErr != nil {
			return Outcome{}, strictErr
		}
	}
	stages := append([]StageReport{setup.indexReport, intentReport}, retriever.stages()...)
	if answer.Generation.Ran != "" {
		stages = append(stages, stageFrom(answer.Generation))
	}
	if evidence == nil {
		evidence = []Hit{}
	}
	out := Outcome{
		Status:     outcomeStatus(answer.Generation, answer.Intent, retriever.allRuns(), policy == PolicyLenient),
		Answer:     answer.Answer,
		Hits:       evidence,
		Stages:     stages,
		KBs:        setup.infos,
		Warnings:   setup.warnings,
		ActiveLang: Lang(answer.ActiveLang),
		Meta:       answerMetaFrom(answer.Meta),
	}
	return out, nil
}

// checkAskRequest refuses what no ask can take, before anything is resolved or
// loaded, and returns the options an ask runs with and what the profile forced.
// Its errors are all INVALID_ARGUMENT but a missing Model, which is
// MODEL_REQUIRED. The rules are checkRequest's, and the one an ask adds: a nil
// Model, refused once the policy is known and before the options are read.
func checkAskRequest(req AskRequest) (QueryOptions, []PolicyNote, error) {
	return checkRequest("AskRequest", len(req.KBs), "Question", req.Question, req.Profile, req.Policy, req.Options, func() error {
		if req.Model == nil {
			return &Error{Code: CodeModelRequired, Cause: errors.New("AskRequest.Model is nil")}
		}
		return nil
	})
}

// intentModelOf is the model the intent stages of an ask run on: the request's
// IntentModel, and its Model when it names none (spec §19 ruling 13). The
// answer's model, the retrieval stages and the agent keep Model.
func intentModelOf(req AskRequest) language.ChatModel {
	if req.IntentModel != nil {
		return req.IntentModel
	}
	return req.Model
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

// hitsFromRoots maps the KB tag of every hit from a fused search to the root
// of that knowledge base. With one root, an untagged hit belongs to it.
func hitsFromRoots(roots []agent.Root, hits []index.Hit) []Hit {
	out := make([]Hit, len(hits))
	for i, h := range hits {
		kb, root := h.KB, ""
		for _, r := range roots {
			if r.ID == kb {
				root = r.Path
				break
			}
		}
		if root == "" && len(roots) == 1 {
			kb, root = roots[0].ID, roots[0].Path
		}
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

// allRuns is a copy of the runs of the answer's own retrieval, for deriving
// the outcome status from how each stage ran.
func (r *askRetriever) allRuns() []retrieval.Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]retrieval.Run(nil), r.runs...)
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
