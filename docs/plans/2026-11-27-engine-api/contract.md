# Contract: the exported `v0.5.0` surface

This is the reference for names. A task that produces one of these declarations implements it exactly as written here; where a task's own text repeats a signature, this file wins. Values are final. The rulings of 2026-11-28 (spec §19) are applied.

> Amendment: `docs/specs/2026-12-07-remote-model-descriptor-spec.md` reworks
> `Options`, `IndexOptions`, `QueryOptions`, `ModelInfo` and the embedder
> vocabulary for v0.7.0. Read both documents; the amendment wins where they
> differ. The historical phase plans are unchanged.

Import paths: `github.com/ProjAnvil/kbcli/engine`, `github.com/ProjAnvil/kbcli/engine/enginetest`, and `github.com/projanvil/langchain-golang/core/language` for `language.ChatModel`. The engine is a self-contained nested module in the kbcli checkout. The root product module remains `github.com/ProjAnvil/kbcli`; hosts import only the engine module and do not receive TUI dependencies.

## Engine, models and knowledge bases

```go
// Package engine is kbcli's public engine: indexing, status, search and
// grounded asking over folders that hold a knowledge-base index. The TUI, the
// CLI and external hosts are all callers of this package.
package engine

type Options struct {
	CacheDir      string // model cache root; "" = rembed's own lookup. Never set through the process environment.
	Workers       int    // cap on embedding and inference workers; 0 = GOMAXPROCS
	MaxOpenKBs    int    // LRU bound on loaded knowledge bases; 0 = 8
	IndexSlots    int    // concurrent index jobs across the engine; 0 = 1
	AllowDownload bool   // may a missing model be downloaded? Default false.
	// ModelFetch overrides the built-in downloader for both model kinds.
	// nil means model.Fetch is used when AllowDownload is true.
	ModelFetch func(ctx context.Context, spec model.Spec, progress func(model.Progress)) error
	ModelStateFile  string // cross-process progress file; "" disables query
	ModelBundleRoot string // root of bundled offline models; "" = none
	// RemoteEmbedders registers host-owned remote models by ref or domain key.
	// CurrentEmbedder is the model the host would index with now.
	RemoteEmbedders map[string]embed.Descriptor
	CurrentEmbedder embed.Descriptor
}

func Open(opts Options) (*Engine, error)
func (e *Engine) Close() error
func (e *Engine) Models() []ModelInfo

type ModelInfo struct {
	Provider  string    // "local" | "rembed" | "remote"
	Model     string    // the model ref; "" for the hash embedder
	Dim       int       // vector width of this model
	Domain    string    // retrieval-domain tag
	Provision string    // "download" | "remote"
	Precision string    // "hash" | "int8" | "fp32"
	MaxTokens int       // input token limit; 0 when the provider has none
	LoadedAt  time.Time
}

type ModelProgress = model.Progress

func (o Options) ModelSpecs(index IndexOptions, query QueryOptions) []model.Spec

// EnsureModels provisions each spec, skipping complete ones. A missing model
// with AllowDownload false is PROFILE_UNSUPPORTED; a failed fetch is
// DOWNLOAD_FAILED. It returns the status of each spec.
func EnsureModels(ctx context.Context, opts Options, specs []model.Spec, progress func(model.Progress)) ([]model.Status, error)

// ModelStatus reports spec state without downloading.
func (e *Engine) ModelStatus(specs []model.Spec) []model.Status

type KB struct {
	ID        string // the host's stable name; unique in one request
	Root      string // the folder; the engine resolves symlinks
	IndexPath string // optional; "" = <Root>/.kbvec
}

type Profile string

const (
	ProfileLite   Profile = "lite"
	ProfilePro    Profile = "pro"
	ProfileCustom Profile = "custom"
)

type IngestOptions struct {
	ChunkSize     int
	ChunkOverlap  *int           // nil = 200; engine.Int(0) is a real zero (spec §19 ruling 14)
	SectionSize   int
	ChunkStrategy string // "auto" | "fixed"
	ExcludeHidden bool
}

type IndexOptions struct {
	Profile    Profile        // ProfileLite | ProfilePro | ProfileCustom; "" reads as ProfileLite (spec §5; ruling P59)
	Embedder   string         // "local" | "rembed" | "remote"; "" = the profile's default (spec §19 ruling 2, a new field beside Profile)
	EmbedModel string         // model ref for a neural embedder; "" = the default model
	Ingest     *IngestOptions // nil = defaults
	SourceTag  string         // the host's fingerprint of the folder; stamped into the index
}

const (
	PhaseLoadingModel = "loading_model"
	PhaseScanning     = "scanning"
	PhaseIndexing     = "indexing"
	PhaseSaving       = "saving"
)

type Progress struct {
	Phase                  string // one of the four Phase constants
	FilesDone, FilesTotal int
	Chunks                 int
	Current                string
}

type IndexInfo struct {
	KB          string
	Files       int
	Chunks      int
	Revision    uint64
	Changed     int
	Removed     int
	BuiltAt     time.Time
	Signature   string
	SourceTag   string
	Effective   QueryOptions
	Forced      []PolicyNote
	StaleFields []string
}

func (e *Engine) Index(ctx context.Context, kb KB, opts IndexOptions, progress func(Progress)) (IndexInfo, error)
func (e *Engine) Update(ctx context.Context, kb KB, target, sourceTag string, progress func(Progress)) (IndexInfo, error)

type StatusRequest struct {
	Profile    Profile
	Embedder   string         // the embedder the host would index with; "" = the profile's default
	EmbedModel string         // the model the host would index with
	Ingest     *IngestOptions // the ingest options the host would index with; nil = defaults
	Deep       bool           // hash every supported file; default compares size and modification time first
}

type KBState string

const (
	KBReady        KBState = "ready"
	KBUpdating     KBState = "updating"
	KBBuilding     KBState = "building"
	KBMissing      KBState = "missing"
	KBIncompatible KBState = "incompatible"
	KBStale        KBState = "stale"
	KBFailed       KBState = "failed"
)

type KBStatus struct {
	KB      string
	State   KBState
	Changed []string // relative to KB.Root, slash-separated
	Removed []string // relative to KB.Root, slash-separated
	Index   IndexInfo
}

func (e *Engine) Status(ctx context.Context, kbs []KB, req StatusRequest) ([]KBStatus, error)
```

Rules that hold for `Index`, `Update` and `Status`:

- Every `KB.Root` is resolved with `filepath.EvalSymlinks`; a root that does not exist or is not a directory is `KB_ROOT_INVALID`. `KB.IndexPath` is made absolute; its parent need not exist yet for `Index`.
- `Index` reports `Files` and `Chunks`. Zero chunks, for any reason: success, and no file is written. An index file that already exists at `IndexPath` is left untouched.
- `Update` returns `INDEX_NOT_FOUND` when the index file is missing, `INDEX_INCOMPATIBLE` when the file cannot be searched (vector width other than 384, or an embedder domain version this kbcli does not know), and `MODEL_UNAVAILABLE` when the embedder recorded in the file is not present. It chunks with the ingest options and embeds with the embedder recorded in the file. `target` is `""` (the whole folder), one file, or a sub-directory, relative to `KB.Root` or absolute. A target outside `KB.Root` or one that does not exist is `INVALID_ARGUMENT`.
- `Status` returns one `KBStatus` per `KB`, in request order. It embeds nothing and writes nothing. `incompatible` is only the unsearchable file of the rule above. A recorded embedder or a recorded ingest setting that differs from what the request would index with is `stale`, and `StaleFields` names `embedder`, `embed_model` or the ingest key.
- `progress` may be nil. It is called on the caller's goroutine and never concurrently.

## Query-time options

```go
type Lang string

const (
	LangEn Lang = "en"
	LangZh Lang = "zh"
)

type IntentMode string

const (
	IntentOff      IntentMode = "off"
	IntentBinary   IntentMode = "binary"
	IntentAdaptive IntentMode = "adaptive"
	IntentDeepRAG  IntentMode = "deep_rag"
)

// Retrieval methods, rerankers, transforms and languages. Untyped so they
// compare with the strings a Settings map carries.
const (
	RetrievalVector = "vector"
	RetrievalBM25   = "bm25"
	RetrievalHybrid = "hybrid"

	RerankCrossEncoder = "cross_encoder"
	RerankLLM          = "llm"
	RerankAikit        = "aikit"
	RerankLocalMaxSim  = "local_maxsim"

	TransformNone          = "none"
	TransformHyDE          = "hyde"
	TransformMultiQuery    = "multi_query"
	TransformDecomposition = "decomposition"
	TransformStepBack      = "step_back"

	KBLanguageAuto = "auto"
	KBLanguageEn   = "en"
	KBLanguageZh   = "zh"

	QueryTranslationAuto = "auto"
	QueryTranslationOn   = "on"
	QueryTranslationOff  = "off"

	AgentReact = "react"
	AgentDeep  = "deep"
)

// QueryOptions are query-time. Passed on every call. Never invalidates an
// index. A zero value means the profile default.
type QueryOptions struct {
	TopK                 int
	CandidateK           int
	BM25TopK             int
	RetrievalMethod      string
	HybridVectorWeight   *float64 // nil = 0.5; engine.Float(0) is a real zero (spec §19 ruling 14)
	RRFK                 int
	BM25K1               *float64 // nil = 1.5; engine.Float(0) is a real zero
	BM25B                *float64 // nil = 0.75; engine.Float(0) is a real zero
	MinScore             float64
	ContextExpand        int
	ContextCharBudget    int
	ContextMaxChunkChars int
	RerankEnabled        bool
	RerankType           string
	RerankTopN           int
	RerankModel          string
	RerankModelDir       string
	RerankBaseURL        string
	RerankAPIKey         string
	RerankDialect        string        // "cohere_v1" | "cohere_v2" | "tei" | "infinity"
	RerankTimeout        time.Duration // 0 = 15s; independent of Timeout
	KBLanguage           string
	QueryTranslation     string
	QueryTransform       string
	MultiQueryCount      int
	CondenseEnabled      *bool
	IntentMode           IntentMode
	Language             Lang
	Agent                string
	FSDeny               []string
	MaxToolRounds        int
	Timeout              time.Duration
}

func Bool(b bool) *bool
func Float(f float64) *float64 // for the three float fields whose legal range includes 0
func Int(i int) *int           // for IngestOptions.ChunkOverlap

type Policy string

const (
	PolicyLenient Policy = "lenient"
	PolicyStrict  Policy = "strict"
)
```

Defaults (what a zero field resolves to): `top_k 6`, `candidate_k 40`, `bm25_top_k 20`, `retrieval_method hybrid`, `hybrid_vector_weight 0.5`, `rrf_k 60`, `bm25_k1 1.5`, `bm25_b 0.75`, `min_score 0`, `context_expand 0`, `context_char_budget 16000`, `context_max_chunk_chars 1600`, `rerank_enabled off`, `rerank_type aikit`, `rerank_top_n 5`, `rerank_model ms-marco-MiniLM-L-6-v2`, `kb_language auto`, `query_translation auto`, `query_transform none`, `multi_query_count 4`, `condense_enabled on`, `intent_mode adaptive`, `language en`, `agent react`, `max_iterations 50`, `timeout 120s`. These equal `config.Default()` today; task 1.10 pins that with a test.

Ingest defaults: `chunk_size 4000`, `chunk_overlap 200`, `section_size 1000`, `chunk_strategy auto`, `exclude_hidden off`.

## Search

```go
type Turn struct {
	Role    string // "user" | "assistant"
	Content string
}

type SearchRequest struct {
	KBs     []KB              // one or more
	Query   string
	History []Turn
	Model   language.ChatModel // for condense, translation, transforms, LLM reranking
	Profile Profile
	Options QueryOptions
	Policy  Policy
	OnStage func(StageReport) // optional
}

type LineRange struct {
	Start, End int // 1-based
}

type Hit struct {
	KB      string
	ChunkID string
	Path    string // absolute
	Source  string // relative to KB.Root
	Title   string
	Heading string
	Lines   LineRange
	Page    int     // 1-based for PDF passages; 0 otherwise
	Text    string
	Rank    int
	Score   float64
}

type SearchOutcome struct {
	Hits   []Hit // one list in global order
	KBs    []IndexInfo
	Stages []StageReport
}

func (e *Engine) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error)

type Ledger struct{ /* unexported */ }

func NewLedger() *Ledger
func (l *Ledger) Register(hits []Hit) (numbers []int, all []Hit)

func GroundingPrompt(lang Lang) string
```

`Search` rules (spec §5, §6, §7, §14, §19):

- `KBs` empty, a blank `Query`, an unknown `Profile` or `Policy`, or an unknown enum value in `Options`: `INVALID_ARGUMENT`, nothing embedded.
- A `KB.ID` used twice: `KB_DUPLICATE_ID`. A `KB.Root` inside another: `KB_OVERLAP`. Both compare resolved roots.
- A missing index file: `INDEX_NOT_FOUND` with `Error.KB` set. A file that cannot be searched (vector width other than 384, or an embedder domain version this kbcli does not know): `INDEX_INCOMPATIBLE` with `Error.KB` set. Only `Index` repairs it.
- Every knowledge base is searched with the embedder recorded in its own file. Knowledge bases with different embedders may share one request. The request's `Profile` never chooses the embedder of a search.
- An embedder recorded in a file that is not present on disk: `MODEL_UNAVAILABLE` with `Error.KB` set. Nothing is downloaded to satisfy a search.
- Ingest settings or an embedder that differ from what the request would use are reported in `IndexInfo.StaleFields` as a warning under `PolicyLenient`; they are `INDEX_INCOMPATIBLE` under `PolicyStrict` only when ingest settings drifted (an embedder that differs is never an error on a search).
- `Model` may be nil. A stage that needs it then runs as unavailable: Lenient falls back as today; Strict fails with `MODEL_REQUIRED` at that stage.
- Zero hits is a normal return: `Hits` is empty and the error is nil, under both policies.
- It reports the index, intent, condense, translation, transform, retrieval and rerank stages. Never generation.
- `Hit.Score` is the score of the last ranking step.

## Ask

```go
type AskRequest struct {
	KBs        []KB               // one or more
	Question   string
	History    []Turn
	Context    string             // optional text the host supplies from its own conversation memory; placed before the evidence
	ActiveLang Lang               // the answer language carried from the previous turn; "" = none
	Model      language.ChatModel // required
	IntentModel language.ChatModel // optional; nil = Model. The intent classifier and the direct answer use it (spec §19 ruling 13)
	Profile    Profile
	Options    QueryOptions
	Policy     Policy
}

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

type ToolEvent struct {
	Name  string
	Phase string
	Input string
	Err   error
}

type Hooks struct {
	OnStage    func(StageReport)
	OnEvidence func([]Hit)
	OnTool     func(ToolEvent)
	OnDelta    func(string)
	OnReset    func()
}

type Status string

const (
	StatusAnswered   Status = "answered"
	StatusDegraded   Status = "degraded"
	StatusExtractive Status = "extractive"
	StatusRefused    Status = "refused"
)

type AnswerMeta struct {
	Intent, IntentReason, IntentEngine string
	Condensed                          bool
	Original, Rewritten, Method, SearchQuery string
	QueryLang, KBLang                        string
	Translated                               bool
	TranslateFrom, TranslateTo               string
	Degraded                                 bool
	Reason                                   string
}

type Outcome struct {
	Status     Status
	Answer     string
	Hits       []Hit // one list in global order across the knowledge bases
	Stages     []StageReport
	KBs        []IndexInfo // in request order
	Warnings   []Warning
	ActiveLang Lang // the language this answer used; carry it into the next request
	Meta       AnswerMeta // the answer's diagnostics; the zero value when no answer ran
}

func (e *Engine) Ask(ctx context.Context, req AskRequest, hooks Hooks) (Outcome, error)
```

`Ask` rules: every `Search` rule about the request, plus:

- `Model` nil: `MODEL_REQUIRED`.
- A blank `Question`: `INVALID_ARGUMENT`.
- `Outcome.Status` is `failed` only as an error: the call returns `*engine.Error` and no `Outcome`. `Outcome.Answer` is never empty for the four returned statuses.
- `Outcome.Meta` is a copy of the agent's answer diagnostics: the intent, condense and translation detail and the reason for a fallback. It is the zero value when no answer ran (a `Search` has no answer at all). Facts, session title and summary counts are host-owned and are not in `AnswerMeta`.
- With several knowledge bases, evidence and file paths are written `<KB.ID>/<Source>`, and `ls`, `glob`, `grep` and `read_file` resolve that form. A relative path without a knowledge-base name is an error that asks for the prefix. With one knowledge base the tools take bare relative paths, as today.
- `FSDeny` names path fragments (slash-separated, relative to `KB.Root`) the file tools must not read. A call that touches one reports `ToolDenied` and returns an error result to the model. Empty keeps today's fixed skip lists.

## Reports, vocabularies, errors

```go
type StageName string

const (
	StageIndex       StageName = "index"
	StageIntent      StageName = "intent"
	StageCondense    StageName = "condense"
	StageTranslation StageName = "translation"
	StageTransform   StageName = "transform"
	StageRetrieval   StageName = "retrieval"
	StageRerank      StageName = "rerank"
	StageGeneration  StageName = "generation"
)

type StageConfigured string
type StageRan string

type StageReport struct {
	Name       StageName
	Configured StageConfigured
	Ran        StageRan
	Duration   time.Duration
	Err        *Error
}

const WarningStaleIndex WarningKind = "stale_index" // Lenient only

type Warning struct {
	Kind WarningKind
	KB   string
	Err  *Error
}

type Code string

const (
	CodeInvalidArgument    Code = "INVALID_ARGUMENT"
	CodeEngineClosed       Code = "ENGINE_CLOSED"
	CodeKBRootInvalid      Code = "KB_ROOT_INVALID"
	CodeKBDuplicateID      Code = "KB_DUPLICATE_ID"
	CodeKBOverlap          Code = "KB_OVERLAP"
	CodeIndexNotFound      Code = "INDEX_NOT_FOUND"
	CodeIndexIncompatible  Code = "INDEX_INCOMPATIBLE"
	CodeIndexFailed        Code = "INDEX_FAILED"
	CodeProfileUnsupported Code = "PROFILE_UNSUPPORTED"
	CodeModelRequired      Code = "MODEL_REQUIRED"
	CodeModelUnsupported   Code = "MODEL_UNSUPPORTED"
	CodeModelUnavailable   Code = "MODEL_UNAVAILABLE"
	CodeStageFailed        Code = "STAGE_FAILED"
	CodeRetrievalFailed    Code = "RETRIEVAL_FAILED"
	CodeLimitReached       Code = "LIMIT_REACHED"
	CodeCanceled           Code = "CANCELED"
	CodeCloseFailed        Code = "CLOSE_FAILED" // Engine.Close, when a loaded model fails to release (spec §19 ruling 15)
)

var ErrCanceled = errors.New("engine: canceled")

type Error struct {
	Code  Code
	Stage StageName // "" when no stage applies
	KB    string    // KB.ID when the error is about one knowledge base
	Cause error
}

func (e *Error) Error() string
func (e *Error) Unwrap() error
func (e *Error) Is(target error) bool // true for ErrCanceled when Code is CodeCanceled

func StageNames() []StageName
func (StageName) ConfiguredValues() []StageConfigured
func (StageName) RanValues() []StageRan
func WarningKinds() []WarningKind
func Codes() []Code
func IntentModes() []IntentMode
```

Which `Code` a failed stage returns under `PolicyStrict`:

| Stage | Code |
|---|---|
| index (missing, unsearchable, stale ingest settings) | `INDEX_NOT_FOUND`, `INDEX_INCOMPATIBLE` |
| an embedder recorded in a file and not present, any policy | `MODEL_UNAVAILABLE`, stage `index` |
| intent, condense, translation, transform, rerank, generation | `STAGE_FAILED`; `MODEL_REQUIRED` when `Model` was nil |
| retrieval | `RETRIEVAL_FAILED` |
| `ctx` already cancelled or cancelled mid-call | `CANCELED`, and `errors.Is(err, ErrCanceled)` is true |

`CodeModelUnsupported`: an embedder model that cannot be used at all (wrong vector width). `CodeModelUnavailable`: an embedder recorded in an index file that is not present or cannot be loaded; nothing is downloaded to satisfy a search or an ask. `CodeProfileUnsupported`: a model a build needs that is absent while `AllowDownload` is false. `CodeLimitReached`: the agent used all `MaxToolRounds` without answering. `CodeIndexFailed`: a build, an update or a read of an index file failed.

## Settings

```go
type SettingKind string

const (
	SettingInt    SettingKind = "int"
	SettingFloat  SettingKind = "float"
	SettingBool   SettingKind = "bool"
	SettingEnum   SettingKind = "enum"
	SettingString SettingKind = "string"
)

type SettingSpec struct {
	Key, Group     string
	Kind           SettingKind
	Min, Max, Step float64
	Options        []string
	IndexAffecting bool
	Default        string
}

type Settings map[string]string
type Issue struct{ Field, Rule string }

func SettingCatalog() []SettingSpec
func ResolveSettings(defaults, overrides Settings) (Settings, []Issue)
func ApplyProfile(Settings) (effective Settings, forced []PolicyNote)
func OptionsFromSettings(s Settings) (Profile, IndexOptions, QueryOptions, []Issue) // addition, see README notes
func ApplyProfileOptions(index IndexOptions, query QueryOptions) (IndexOptions, QueryOptions, []PolicyNote)

type ForcedReason string

const (
	ForcedLiteEmbedder          ForcedReason = "lite_embedder"
	ForcedLiteRerankOff         ForcedReason = "lite_rerank_off"
	ForcedLiteTranslation       ForcedReason = "lite_query_translation"
	ForcedProEmbedder           ForcedReason = "pro_embedder"
	ForcedProRerankType         ForcedReason = "pro_rerank_type"
	ForcedProRerankOn           ForcedReason = "pro_rerank_on"
	ForcedProTranslation        ForcedReason = "pro_query_translation"
	ForcedProRetrievalMethod    ForcedReason = "pro_retrieval_method"
	ForcedProCandidateK         ForcedReason = "pro_candidate_k"
	ForcedProBM25TopK           ForcedReason = "pro_bm25_top_k"
	ForcedCustomEnglishReranker ForcedReason = "custom_english_reranker"
)

func ForcedReasons() []ForcedReason

type PolicyNote struct {
	Field  string
	Old    string
	New    string
	Reason ForcedReason
}
```

The catalog, in order. Groups are stable keys; the host supplies labels. Booleans are `"on"` / `"off"`.

| Key | Group | Kind | Range or options | Index-affecting | Default |
|---|---|---|---|---|---|
| `profile` | models | enum | lite, pro, custom | | lite |
| `embedder` | models | enum | local, rembed | yes | local |
| `embed_model` | models | string | | yes | (empty) |
| `rerank_enabled` | models | bool | | | off |
| `rerank_type` | models | enum | local_maxsim, aikit, cross_encoder, llm | | aikit |
| `rerank_top_n` | models | int | 1..50 step 1 | | 5 |
| `rerank_model` | models | string | | | ms-marco-MiniLM-L-6-v2 |
| `rerank_model_dir` | models | string | | | (empty) |
| `agent` | foundation | enum | react, deep | | react |
| `timeout_seconds` | foundation | int | 1..600 step 10 | | 120 |
| `max_iterations` | foundation | int | 1..50 step 1 | | 50 |
| `language` | foundation | enum | en, zh | | en |
| `chunk_size` | ingest | int | 100..8000 step 100 | yes | 4000 |
| `chunk_overlap` | ingest | int | 0..2000 step 20 | yes | 200 |
| `section_size` | ingest | int | 100..8000 step 100 | yes | 1000 |
| `chunk_strategy` | ingest | enum | auto, fixed | yes | auto |
| `exclude_hidden` | ingest | bool | | yes | off |
| `top_k` | retrieval | int | 1..50 step 1 | | 6 |
| `candidate_k` | retrieval | int | 1..200 step 5 | | 40 |
| `retrieval_method` | retrieval | enum | vector, bm25, hybrid | | hybrid |
| `bm25_top_k` | retrieval | int | 1..200 step 5 | | 20 |
| `hybrid_vector_weight` | retrieval | float | 0..1 step 0.05 | | 0.5 |
| `rrf_k` | retrieval | int | 1..200 step 5 | | 60 |
| `bm25_k1` | retrieval | float | 0..10 step 0.1 | | 1.5 |
| `bm25_b` | retrieval | float | 0..1 step 0.05 | | 0.75 |
| `min_score` | retrieval | float | 0..1 step 0.01 | | 0 |
| `context_expand` | retrieval | int | 0..10 step 1 | | 0 |
| `context_char_budget` | retrieval | int | 1000..64000 step 1000 | | 16000 |
| `context_max_chunk_chars` | retrieval | int | 100..4000 step 100 | | 1600 |
| `kb_language` | transform | enum | auto, en, zh | | auto |
| `query_translation` | transform | enum | auto, on, off | | auto |
| `query_transform` | transform | enum | none, hyde, multi_query, decomposition, step_back | | none |
| `multi_query_count` | transform | int | 2..8 step 1 | | 4 |
| `condense_enabled` | transform | bool | | | on |
| `intent_mode` | intent | enum | off, binary, adaptive, deep_rag | | adaptive |

Provider and secret fields never appear: `chat_provider`, `api_key`, `base_url`, `model`, `intent_provider`, `intent_api_key`, `intent_base_url`, `intent_model`, `rerank_base_url`, `rerank_api_key`. Nine host-only fields are not engine settings: `index_file`, `rerank_model_path`, and the seven session-memory fields `session_enabled`, `facts_enabled`, `facts_max_per_category`, `facts_similarity_threshold`, `facts_recent_context_turns`, `compact_after_turns`, `session_memory_top_k`. Memory belongs to the host (ruling 9).

`Issue.Rule` is one of `unknown_field`, `not_an_integer`, `not_a_float`, `not_a_bool`, `out_of_range`, `not_an_option`, `overlap_not_below_chunk_size`.

## `engine/enginetest`

```go
package enginetest

// Model is a scripted language.ChatModel. A script matches a substring of the
// system prompt; the first matching script answers. A call with no script
// returns the Default.
type Model struct{ /* unexported */ }

type Script struct {
	Content string   // the reply to Invoke
	Stream  []string // the deltas Stream delivers; nil = Stream fails
	Err     error    // both Invoke and Stream fail with it
}

func NewModel() *Model
func (m *Model) Default(content string) *Model
func (m *Model) On(systemSubstring string, s Script) *Model
func (m *Model) Calls() []Call // {System, User string, Streamed bool}, in call order

// Faults is the stage fault injector: a Model that fails exactly one stage.
type Faults struct{ /* unexported */ }

const (
	FaultIntent      = "intent"
	FaultCondense    = "condense"
	FaultTranslation = "translation"
	FaultTransform   = "transform"
	FaultRerank      = "rerank"
	FaultGeneration  = "generation"
	FaultGenStream   = "generation_stream"
)

func Failing(stage string) *Model

// Wiring is what RunStrictMatrix needs from a host.
type Wiring struct {
	Engine  *engine.Engine
	KB      engine.KB           // built from Fixture
	Options engine.QueryOptions // enables condense, auto translation, a transform and llm reranking
}

// Fixture writes one short English document and one longer Chinese document
// (more chunks, so the corpus language is zh) to dir.
func Fixture(dir string) error

// History is a two-turn history that triggers the condense gate.
func History() []engine.Turn

func RunStrictMatrix(t testing.TB, w Wiring)
```

`RunStrictMatrix` cases, each under `PolicyStrict` and each asserting `errors.As(err, &*engine.Error)`, the `Stage`, and that no `Outcome` came back:

| Case | Request | Expected |
|---|---|---|
| `index/missing` | `KB` with a root that has no `.kbvec` | `INDEX_NOT_FOUND`, stage `index` |
| `index/unsearchable` | an index file whose header width is not 384 | `INDEX_INCOMPATIBLE`, stage `index`, `Error.KB == KB.ID` |
| `intent` | `Failing(FaultIntent)`, `IntentMode: IntentAdaptive` | `STAGE_FAILED`, stage `intent` |
| `condense` | `Failing(FaultCondense)`, `History()`, condense on | `STAGE_FAILED`, stage `condense` |
| `translation` | `Failing(FaultTranslation)`, an English query over the Chinese passages | `STAGE_FAILED`, stage `translation` |
| `transform` | `Failing(FaultTransform)`, `QueryTransform: hyde` | `STAGE_FAILED`, stage `transform` |
| `rerank` | `Failing(FaultRerank)`, `RerankEnabled`, `RerankType: llm` | `STAGE_FAILED`, stage `rerank` |
| `generation` | `Failing(FaultGeneration)` | `STAGE_FAILED`, stage `generation` |
| `generation_stream` | `Failing(FaultGenStream)`, streaming hooks | `STAGE_FAILED`, stage `generation`, and `Invoke` was not called |
| `model_required` | `Model: nil` on `Search` with `History()` and condense on | `MODEL_REQUIRED`, stage `condense` |

The retrieval-stage fault needs an embedder a host cannot inject (the engine owns its embedders), so `engine`'s own tests pin it (task 2.4), not `enginetest`.

## CLI surface added by the rulings

```
kbcli status [--json]
kbcli model download [--embed-model <ref>] [--rerank-model <name>] [--json]
```

`kbcli status` prints the config file path, the profile, the chat model (provider, base URL, model name, whether a key is set), each model the profile needs with its directory and state, and the knowledge base of the current directory. A model's state is one of `installed`, `missing`, `downloading <percent>`, `incomplete`. `--json` prints the same as one JSON object.

`kbcli model download` downloads what the current profile needs and is missing (or the one model named by a flag), blocks until done, prints progress lines to stderr and exits 0.

A command that needs a model that is missing (`index`, `reindex`, `update`, `search`, `ask`) does not download. It fails with `model <ref> is not downloaded; run 'kbcli model download'` and exit code 2.

`kbcli search --json` prints one JSON object with one `result` list in global rank order, for one directory or several:

```json
{
  "query": "retry policy",
  "result": [
    { "dir": "/abs/docs", "kb": "docs", "rank": 1, "score": 0.87,
      "source": "guide/retry.md", "path": "/abs/docs/guide/retry.md",
      "heading": "Retry", "body": "…", "id": "…" }
  ]
}
```

`kb` is the directory's base name; a repeated base name gets a suffix (`docs`, `docs-2`). `kbcli ask --json` keeps its envelope; each hit in it gains `kb` and `path`.

`kbcli ask` and `kbcli reindex` take several `--dir`. `reindex` rebuilds each in the given order, stops at the first failure with a non-zero exit, and rejects `--out` and `--index` with more than one `--dir`. Every other command and the TUI reject more than one `--dir` with `--dir may be given more than once only for "kbcli search", "kbcli ask" and "kbcli reindex"`.
