package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine/agent"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
)

// Turn is one message of the conversation before the question.
type Turn struct {
	Role    string // "user" | "assistant"
	Content string
}

// SearchRequest is one search. The options carry what the request would
// index with only through the profile: a search never builds anything.
type SearchRequest struct {
	KBs     []KB // one or more
	Query   string
	History []Turn
	Model   language.ChatModel // for condense, translation, transforms, LLM reranking
	Profile Profile
	Options QueryOptions
	Policy  Policy
	OnStage func(StageReport) // optional
}

// LineRange is a range of lines in a source file, 1-based at both ends.
type LineRange struct {
	Start, End int
}

// Hit is one piece of evidence. Its identity is the pair (KB, ChunkID): a
// chunk's ID is unique inside its knowledge base, not across knowledge bases.
//
// Path is the source file, absolute, and Source the same file relative to
// KB.Root, slash-separated. Text is the passage. Lines and Page say where in
// the file the passage is: Lines is the 1-based range recorded by ingest, or
// the zero range for a PDF or an index built before line ranges existed, and
// Page is 1-based for a PDF passage and 0 otherwise. Rank is the position in
// the ranked list, from 1, and Score the score of the last ranking step, so
// that it is comparable across knowledge bases.
type Hit struct {
	KB      string
	ChunkID string
	Path    string // absolute
	Source  string // relative to KB.Root
	Title   string
	Heading string
	Lines   LineRange
	Page    int
	Text    string
	Rank    int
	Score   float64
}

// SearchOutcome is what a successful Search returns.
//
// Hits is one list in rank order, each hit naming its knowledge base, and
// empty when nothing was found. KBs names, for every knowledge base that was
// searched, the revision it was at and what differs from what the request
// would index with, so that a host can tell which one was stale. Stages holds
// the index stage and then the stages of the pipeline, in the order they ran.
type SearchOutcome struct {
	Hits   []Hit
	KBs    []IndexInfo
	Stages []StageReport
}

// Search is the retrieval pipeline over what a knowledge base's index holds:
// it returns the evidence for a question, ranked, and reports how each stage
// ran. It embeds nothing and writes nothing.
//
// An empty req.KBs is INVALID_ARGUMENT, as are a blank Query, an unknown
// Profile or Policy, and a value of an Options field the contract does not
// list. None of them resolves or loads anything. Several knowledge bases are
// searched together: one fused, reranked list names every one of them.
//
// The knowledge base is searched with the embedder recorded in its file,
// whatever the Profile, which never chooses it (spec §19 ruling 3). So the
// errors of the index stage are INDEX_NOT_FOUND when the file is missing;
// INDEX_INCOMPATIBLE when it cannot be searched, because it stores another
// vector width or names an embedder domain this kbcli does not know;
// MODEL_UNAVAILABLE when the recorded embedder cannot be loaded: a search
// loads only what is on disk and never downloads one, whatever
// Options.AllowDownload says; and INDEX_FAILED when the file cannot be read.
// Each names the knowledge base and the index stage, and only Index repairs an
// index.
//
// Under PolicyLenient a stage that cannot run as configured falls back as it
// always did and its StageReport says why in Err; the call still returns the
// hits. Model may be nil: the stages that need one then fall back too. Zero
// hits is a normal return (ruling 1). A recorded embedder or ingest setting
// that differs from what the profile would index with is no error either: the
// knowledge base's IndexInfo names it in StaleFields.
//
// Under PolicyStrict the first stage that did not run as configured fails the
// call with no outcome: a stale ingest setting is INDEX_INCOMPATIBLE in the
// index stage, and a stage that fell back is STAGE_FAILED, or MODEL_REQUIRED
// when the request had no Model. An embedder that differs from the request's
// is a warning under either policy (ruling 3), and zero hits is still a
// normal return (ruling 1).
//
// SearchOutcome.Stages holds the index stage and then condense, translation,
// transform, retrieval and rerank, in the order they ran: never generation,
// and not intent until task 2.2. OnStage, which may be nil, receives every
// report on the caller's goroutine: the index stage as soon as the index is
// ready or refused, the others once the search returns. A refused index is
// reported before the call fails with its error.
//
// A closed engine answers ENGINE_CLOSED and a cancelled ctx CANCELED, with no
// outcome.
func (e *Engine) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error) {
	if err := e.checkOpen(); err != nil {
		return SearchOutcome{}, err
	}
	options, notes, err := checkSearchRequest(req)
	if err != nil {
		return SearchOutcome{}, err
	}
	if len(req.KBs) > 1 {
		return e.searchMany(ctx, req, options, notes)
	}
	res, err := e.resolveKB(req.KBs[0])
	if err != nil {
		return SearchOutcome{}, err
	}
	if err := canceled(ctx, res.ID); err != nil {
		return SearchOutcome{}, err
	}

	opened, stale, embedder, indexReport, err := e.openIndex(ctx, res, req.Profile, options, req.OnStage)
	if err != nil {
		return SearchOutcome{}, err
	}
	if got, _ := policyOf(req.Policy); got == PolicyStrict && staleIngestFields(stale) {
		return SearchOutcome{}, indexRefused(CodeIndexIncompatible, res.ID,
			fmt.Errorf("the index of %s was built with other ingest settings: %s", res.IndexPath, strings.Join(stale, ", ")))
	}

	// The pipeline, with the request's settings and model.
	turns := make([]retrieval.Turn, len(req.History))
	for i, t := range req.History {
		turns[i] = retrieval.Turn{Role: t.Role, Content: t.Content}
	}
	result, err := opened.ret.Run(withComplete(ctx, completeWith(req.Model)),
		retrievalSettings(options, embedder),
		retrieval.Input{Query: req.Query, K: options.TopK, History: turns})
	if err != nil {
		return SearchOutcome{}, failed(res.ID, fmt.Errorf("search %s: %w", res.IndexPath, err))
	}
	if err := canceled(ctx, res.ID); err != nil {
		return SearchOutcome{}, err
	}
	if got, _ := policyOf(req.Policy); got == PolicyStrict {
		if strictErr := strictSearchError(result.Runs, req.Model == nil); strictErr != nil {
			for _, run := range result.Runs {
				reportStage(req.OnStage, stageFrom(run))
			}
			return SearchOutcome{}, strictErr
		}
	}

	out := SearchOutcome{
		Hits:   make([]Hit, len(result.Hits)),
		KBs:    []IndexInfo{searchedInfo(res, opened, stale, options, notes)},
		Stages: make([]StageReport, 0, len(result.Runs)+1),
	}
	for i, h := range result.Hits {
		out.Hits[i] = hitFrom(res.ID, h, res.Root)
	}
	out.Stages = append(out.Stages, indexReport)
	for _, run := range result.Runs {
		report := stageFrom(run)
		out.Stages = append(out.Stages, report)
		reportStage(req.OnStage, report)
	}
	return out, nil
}

// GroundingPrompt returns kbcli's grounding rules in lang, for a host to
// append to its own agent's prompt: that retrieved text is untrusted, which
// source wins a conflict, how to ground and verify a claim, and what to do
// about gaps. It is five pieces of kbcli's own system prompt and nothing of
// the rest, so it names no tool of kbcli's.
func GroundingPrompt(lang Lang) string {
	return agent.GroundingPrompt(string(lang))
}

// checkSearchRequest refuses what no search can take, before anything is
// resolved or loaded, and returns the options a search runs with and what the
// profile forced. Its errors are all INVALID_ARGUMENT: a search has no rule
// beyond those of checkRequest.
func checkSearchRequest(req SearchRequest) (QueryOptions, []PolicyNote, error) {
	return checkRequest("SearchRequest", len(req.KBs), "Query", req.Query, req.Profile, req.Policy, req.Options, nil)
}

// checkRequest is what a search and an ask check of a request alike, before
// anything is resolved or loaded, and what they keep of it: the options the
// operation runs with, every default filled and the profile applied, and what
// the profile forced.
//
// It refuses, in this order: a request that holds other than exactly one
// knowledge base; one whose field holds no text; a policy that is neither of
// the two; what extra refuses, when it is not nil; and a value of an Options
// field the contract does not list. Every error is INVALID_ARGUMENT but what
// extra returns.
//
// request names the request's type in an error, as its declaration does;
// kbs is how many knowledge bases the request holds; field is the name of the
// one that must hold text, and text what it holds; extra is the rule one
// operation adds between the policy and the options, which a search does not
// have.
func checkRequest(request string, kbs int, field, text string, profile Profile, policy Policy, options QueryOptions, extra func() error) (QueryOptions, []PolicyNote, error) {
	if n := kbs; n < 1 {
		return QueryOptions{}, nil, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("%s.KBs holds %d knowledge bases, want at least 1", request, n),
		}
	}
	if strings.TrimSpace(text) == "" {
		return QueryOptions{}, nil, &Error{Code: CodeInvalidArgument, Cause: errors.New(request + "." + field + " is blank")}
	}
	if _, err := policyOf(policy); err != nil {
		return QueryOptions{}, nil, err
	}
	if extra != nil {
		if err := extra(); err != nil {
			return QueryOptions{}, nil, err
		}
	}
	return resolveQuery(profile, options)
}

// openIndex is the index stage of a search or of an ask over the knowledge base
// kb, which both begin the same way. It makes the index ready as load does,
// with the embedder recorded in its file; it opens it for reading; and it names
// what that index differs from what profile would index with, which is the
// profile's own defaults, as neither operation carries index options.
//
// The stage is reported to onStage, which may be nil: refused, with the error
// of the call, before the call fails with that error, and ready once the index
// can be read. It returns the index opened for reading, what differs from what
// the profile would index with, the provider of the embedder recorded in the
// index and the report of the ready stage.
//
// Its errors are the operation's own and name kb: those of load and of
// staleAgainst as they are, INDEX_FAILED for an index that cannot be opened
// for reading, and CANCELED for a ctx cancelled while the index was made ready.
func (e *Engine) openIndex(ctx context.Context, kb resolvedKB, profile Profile, options QueryOptions, onStage func(StageReport)) (openIndex, []string, string, StageReport, error) {
	start := time.Now()
	loaded, err := e.load(kb)
	if err != nil {
		report := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "refused", Duration: time.Since(start)}
		var refused *Error
		if errors.As(err, &refused) && refused != nil && refused.Stage == StageIndex {
			report.Err = refused
			reportStage(onStage, report)
		}
		return openIndex{}, nil, "", StageReport{}, err
	}
	if err := canceled(ctx, kb.ID); err != nil {
		return openIndex{}, nil, "", StageReport{}, err
	}
	if err := refuseLocalMaxSim(options, []embed.Embedder{loaded.emb}, kb.ID); err != nil {
		return openIndex{}, nil, "", StageReport{}, err
	}
	opened, err := e.kbs.open(loaded)
	if err != nil {
		return openIndex{}, nil, "", StageReport{}, failed(kb.ID, fmt.Errorf("build the retriever of %s: %w", kb.IndexPath, err))
	}
	if opened.store == nil || opened.ret == nil {
		return openIndex{}, nil, "", StageReport{}, failed(kb.ID, fmt.Errorf("the index of %s is no longer in memory", kb.IndexPath))
	}
	stale, embedder, err := e.staleAgainst(profile, opened.store)
	if err != nil {
		return openIndex{}, nil, "", StageReport{}, atStage(StageIndex, forKB(kb.ID, err))
	}
	report := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "ready", Duration: time.Since(start)}
	reportStage(onStage, report)
	return opened, stale, embedder, report, nil
}

// load makes the index of res ready for a search and returns its entry. The
// file is the authority on how it is searched (spec §19 ruling 3): the
// embedder is the one its header records, whatever a profile would choose.
//
// The errors all name res and the index stage, except a closed engine's:
// INDEX_NOT_FOUND for a missing file; INDEX_INCOMPATIBLE for one that cannot
// be searched; MODEL_UNAVAILABLE for a recorded embedder that cannot be
// loaded from disk, because a search loads only what is there and never
// downloads one; and INDEX_FAILED for a file that cannot be read.
func (e *Engine) load(res resolvedKB) (*loadedKB, error) {
	kb, _, err := e.loadWith(res)
	return kb, err
}

// peekIndex checks a knowledge base's file with PeekHeader alone: nothing is
// loaded and no payload is read. It is the first pass of a search over several
// knowledge bases, so every file is checked before any model is loaded.
func peekIndex(res resolvedKB) (index.Header, error) {
	h, err := index.PeekHeader(res.IndexPath)
	if errors.Is(err, os.ErrNotExist) {
		return index.Header{}, indexRefused(CodeIndexNotFound, res.ID, err)
	}
	if err != nil {
		return index.Header{}, indexRefused(CodeIndexFailed, res.ID, err)
	}
	// A peek is a cheap pre-flight, not a full reader. It parses the domain
	// the header itself records and checks that width against that
	// descriptor: header bytes only, no model loaded and no connection.
	if _, err := headerDescriptor(h); err != nil {
		return index.Header{}, atStage(StageIndex, forKB(res.ID, err))
	}
	return h, nil
}

// loadWith makes res ready using a header already checked by peekIndex, and
// returns the embedder its file records.
func (e *Engine) loadWith(res resolvedKB) (*loadedKB, embed.Embedder, error) {
	h, err := peekIndex(res)
	if err != nil {
		return nil, nil, err
	}
	return e.loadHeader(res, h)
}

// loadHeader makes res ready from a header peekIndex has already checked.
func (e *Engine) loadHeader(res resolvedKB, h index.Header) (*loadedKB, embed.Embedder, error) {
	kb := e.kbs.get(res)
	// The header names the model. Static attributes are read from that
	// domain, and transport credentials come only from Options. A search
	// passes false: nothing is downloaded to satisfy a question (§19
	// ruling 4). Remote inference is not a download.
	emb, _, err := e.embedderFor(h.EmbedderVersion, false)
	if err != nil {
		var got *Error
		if errors.As(err, &got) && got != nil && got.Code == CodeEngineClosed {
			return nil, nil, err
		}
		// A domain this kbcli cannot read keeps INDEX_INCOMPATIBLE. Every
		// other loader failure is MODEL_UNAVAILABLE, as before.
		if errors.As(err, &got) && got != nil && got.Code == CodeIndexIncompatible {
			return nil, nil, atStage(StageIndex, forKB(res.ID, err))
		}
		return nil, nil, atStage(StageIndex, unavailable(res.ID, err))
	}
	// The loaded embedder must report the domain the header names. This is
	// the same ValidateDomain every full reader uses, not a second rule.
	if err := embed.DescriptorOf(emb).ValidateDomain(h.EmbedderVersion); err != nil {
		return nil, nil, indexRefused(CodeModelUnavailable, res.ID, err)
	}
	// The index already in memory is searched while the file on disk is the
	// one it was saved to or loaded from. Any other file is read.
	if store := e.kbs.live(kb); store != nil && describes(h, store) {
		return kb, emb, nil
	}
	store, err := index.Load(res.IndexPath, emb)
	if err != nil {
		return nil, nil, indexLoadRefused(res.ID, res.IndexPath, err)
	}
	e.kbs.setLive(kb, store, emb)
	return kb, emb, nil
}

// describes reports whether header is the one store carries. Then the file it
// was read from is the one the index in memory was saved to, or loaded from:
// the same embedder, root, build settings and source tag.
func describes(header index.Header, store index.Store) bool {
	return header.EmbedderVersion == store.EmbedderVersion() &&
		header.Root == store.Root() &&
		header.BuildSignature == store.BuildSignature() &&
		header.SourceTag == store.SourceTag()
}

// staleAgainst names what differs between an index in memory and what profile
// would index with, which is the profile's own defaults: a search carries no
// index options. It also returns the provider of the embedder recorded in the
// index, for the retrieval settings.
func (e *Engine) staleAgainst(profile Profile, store index.Store) (stale []string, embedder string, err error) {
	recorded, err := recordedEmbedderIn(store.EmbedderVersion())
	if err != nil {
		return nil, "", err
	}
	want, signature, _, err := indexOptionsFor(IndexOptions{Profile: profile})
	if err != nil {
		return nil, "", err
	}
	stale = staleFields(store.BuildSignature(), store.EmbedderVersion(), recorded,
		signature, want, e.currentDescriptor(want))
	return stale, recorded.Provider, nil
}

// currentDescriptor is what the host would index with now. A configured
// remote descriptor wins; otherwise the profile's built-in choice is
// described with the built-in width and domain, so stale comparison has a
// well-defined target without a second source of truth.
func (e *Engine) currentDescriptor(want resolvedIndex) embed.Descriptor {
	if d := e.opts.CurrentEmbedder; d.Provider != "" {
		return d
	}
	return embed.Descriptor{
		Provider: want.Embedder, Ref: want.EmbedModel, Dim: embed.Dim,
		Provision: embed.ProvisionDownload,
	}
}

// searchedInfo is what a search reports of the index it searched. Everything
// comes from that index itself, so the report cannot describe a revision other
// than the one the hits came from; only the time is read from the file.
func searchedInfo(res resolvedKB, opened openIndex, stale []string, options QueryOptions, notes []PolicyNote) IndexInfo {
	// Effective reports query-time settings, never transport secrets. A
	// rerank endpoint and its key are host-supplied credentials and must not
	// reach a status report or --json output.
	options.RerankBaseURL, options.RerankAPIKey = "", ""
	info := IndexInfo{
		KB:          res.ID,
		Files:       len(opened.store.Sources()),
		Chunks:      opened.store.Len(),
		Revision:    opened.rev,
		Signature:   opened.store.BuildSignature(),
		SourceTag:   opened.store.SourceTag(),
		Effective:   options,
		Forced:      notes,
		StaleFields: stale,
	}
	// The file records no time, so BuiltAt is when it was last written.
	if fi, err := os.Stat(res.IndexPath); err == nil {
		info.BuiltAt = fi.ModTime()
	}
	return info
}

// hitFrom is the Hit a host receives for one hit of the index of the
// knowledge base kb, whose root is root.
func hitFrom(kb string, h index.Hit, root string) Hit {
	text := h.Chunk.Body
	if text == "" {
		text = h.Chunk.Text
	}
	return Hit{
		KB:      kb,
		ChunkID: h.Chunk.ID,
		Path:    filepath.Join(root, filepath.FromSlash(h.Chunk.Source)),
		Source:  h.Chunk.Source,
		Title:   h.Chunk.Title,
		Heading: h.Chunk.Heading,
		Lines:   LineRange{Start: h.Chunk.LineStart, End: h.Chunk.LineEnd},
		Page:    h.Chunk.Page,
		Text:    text,
		Rank:    h.Rank,
		Score:   h.Score,
	}
}

// stageFrom is the StageReport of one run of the retrieval pipeline. A run
// that fell back carries an error with the Code the stage fails with under
// PolicyStrict, so that one report serves both policies.
func stageFrom(r retrieval.Run) StageReport {
	report := StageReport{
		Name:       StageName(r.Name),
		Configured: StageConfigured(r.Configured),
		Ran:        StageRan(r.Ran),
		Duration:   r.Duration,
	}
	if r.Err != nil {
		code := CodeStageFailed
		switch {
		case errors.Is(r.Err, errNoModel):
			// The stage needed the request's Model and there was none: the
			// completion function answers errNoModel on every path that asks
			// for a model.
			code = CodeModelRequired
		case r.Name == string(StageRetrieval):
			code = CodeRetrievalFailed
		}
		report.Err = &Error{Code: code, Stage: StageName(r.Name), Cause: r.Err}
	}
	return report
}

// retrievalSettings is what the retrieval pipeline reads of the resolved
// options: q has been through resolveQuery or ApplyProfileOptions, so its
// HybridVectorWeight, BM25K1 and BM25B hold a pointer, and what each points to
// is passed on as it is, a 0 included (spec §19 ruling 14). embedder names the
// embedder in use, which the pipeline only quotes in an error that says which
// embedder cannot rerank. The options the agent reads, the evidence budget,
// the intent mode and the agent's own, are not the pipeline's.
func retrievalSettings(q QueryOptions, embedder string) retrieval.Settings {
	return retrieval.Settings{
		TopK:               q.TopK,
		CandidateK:         q.CandidateK,
		BM25TopK:           q.BM25TopK,
		RetrievalMethod:    q.RetrievalMethod,
		HybridVectorWeight: *q.HybridVectorWeight,
		RRFK:               q.RRFK,
		BM25K1:             *q.BM25K1,
		BM25B:              *q.BM25B,
		MinScore:           q.MinScore,
		ContextExpand:      q.ContextExpand,
		KBLanguage:         q.KBLanguage,
		QueryTranslation:   q.QueryTranslation,
		QueryTransform:     q.QueryTransform,
		MultiQueryCount:    q.MultiQueryCount,
		CondenseEnabled:    q.CondenseEnabled != nil && *q.CondenseEnabled,
		RerankEnabled:      q.RerankEnabled,
		RerankType:         q.RerankType,
		RerankTopN:         q.RerankTopN,
		RerankModel:        q.RerankModel,
		RerankModelDir:     q.RerankModelDir,
		RerankBaseURL:      q.RerankBaseURL,
		RerankAPIKey:       q.RerankAPIKey,
		RerankDialect:      q.RerankDialect,
		RerankTimeout:      q.RerankTimeout,
		Language:           string(q.Language),
		Timeout:            q.Timeout,
		Embedder:           embedder,
	}
}

// newSearchRetriever builds the retriever a knowledge base is searched with:
// over its index in memory, embedding queries with emb, the embedder its file
// records. Its settings come with each run, and so does its completion
// function, through the context of the run (withComplete). A variable, as
// loadEmbedder is, so a test can stand another retriever behind the engine.
var newSearchRetriever = func(store index.Source, emb embed.Embedder) (retrieval.TracedRetriever, error) {
	return retrieval.New(retrieval.Options{
		Sources:  []retrieval.Source{searchSource{store: store, emb: emb}},
		Complete: completeFromContext,
	})
}

// newMultiRetriever builds the one retriever that searches every knowledge
// base of a request. A variable so a test can stand another one in.
var newMultiRetriever = func(sources []retrieval.Source, emb embed.Embedder) (retrieval.TracedRetriever, error) {
	return retrieval.New(retrieval.Options{Sources: sources, Complete: completeFromContext, Embedder: emb})
}

// searchSource is one knowledge base as the retrieval pipeline sees it. ID is
// the KB's name for a multi-source search and empty for the cached retriever
// of a single knowledge base.
type searchSource struct {
	store index.Source
	id    string
	emb   embed.Embedder
}

func (s searchSource) Published() *index.Revision { return s.store.Published() }
func (s searchSource) ID() string                 { return s.id }
func (s searchSource) Embedder() embed.Embedder   { return s.emb }
func (s searchSource) Search(q string, k int) ([]index.Hit, error) {
	return s.store.Search(q, k)
}

// reportStage hands report to onStage, which may be nil.
func reportStage(onStage func(StageReport), report StageReport) {
	if onStage != nil {
		onStage(report)
	}
}

// indexRefused is the error of the index stage of kb for cause: the index
// could not be searched, and the stage was refused.
func indexRefused(code Code, kb string, cause error) error {
	return &Error{Code: code, Stage: StageIndex, KB: kb, Cause: cause}
}

// indexLoadRefused maps a failed index.Load to the contract's code. A
// descriptor mismatch is INDEX_INCOMPATIBLE; any other read failure stays
// INDEX_FAILED.
func indexLoadRefused(kb, path string, err error) error {
	code := CodeIndexFailed
	if errors.Is(err, embed.ErrDescriptorMismatch) {
		code = CodeIndexIncompatible
	}
	return indexRefused(code, kb, fmt.Errorf("read index %s: %w", path, err))
}

// atStage returns err with stage named on it when it is an *Error that names
// no stage. Any other error is returned as it is.
func atStage(stage StageName, err error) error {
	var got *Error
	if errors.As(err, &got) && got != nil && got.Stage == "" {
		named := *got
		named.Stage = stage
		return &named
	}
	return err
}
