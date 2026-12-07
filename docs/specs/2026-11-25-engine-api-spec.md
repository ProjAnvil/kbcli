# Engine API: kbcli as a dispatchable knowledge-base engine

- Date: 2026-11-25; revised 2026-11-26 (several knowledge bases in one search: §5, §7, §14; the ordering rule: §14; updates and rebuilds beside the search: §7, §8; source files out of the batch: §18); revised 2026-11-27 (owner's answers: §11, §17); revised 2026-12-01 (owner's nested-module ruling: §5, §9, §11, §20)
- Status: **Direction approved. Implementation in progress on `feat/engine-api`.**
- Companion spec (the consumer): Sentia `docs/specs/2026-11-25-kbcli-dispatch-kb-qa-spec.md`
- Target release: **`v0.5.0`, a minor version** (public `engine` package). The owner ruled on 2026-11-27 that this batch ships as a minor version.

## 1. Intent

Everything kbcli knows about retrieval and grounded answering lives in the
`engine` module. The only ways to reach it are the TUI and the CLI. Sentia, in
the same GitHub organization, needs to drive kbcli programmatically: point it
at a knowledge base, index it, search several knowledge bases at once, ask
questions with streaming, supply its own `language.ChatModel`, and get back a
result it can trust. Today that is impossible without copying code.

This spec makes **one engine with many hosts**. The CLI and the TUI become
hosts of a public engine API, exactly like Sentia is. Whatever the TUI can do,
a host can do through the same calls — by construction, not by promise.

Five requirements from the consumer shape the contract:

- **No silent degradation.** Today every LLM-dependent stage fails open and
  `kbcli ask` exits 0 with a fallback answer. That stays for a person at a
  terminal. For a host it is not acceptable, because a fallback is
  indistinguishable from a real answer unless the host is told. Degradation
  becomes an **outcome the engine reports**, and a policy removes it.
- **Evidence only, called from the host's own agent.** The consumer's chat is
  one agent that also drives workflows. It asks kbcli for reranked evidence
  through a single tool, passes its model **and its conversation context**,
  fixes the intent route behind the tool, and then reads the files and writes
  the answer itself (§4.1).
- **The host owns index management.** What is in a knowledge base, when it is
  rebuilt and how change is detected are the host's decisions. kbcli builds,
  and it builds without interrupting answers (§7).
- **Several knowledge bases in one search.** The owner ruled on 2026-11-26:
  a query may be given several folders, each with its own `.kbvec`, and gets
  back one reranked list. Which folders are knowledge bases is the
  consumer's users' choice; a project's own documents and SCV's analysis
  folder are what its owner picks today (§7, §14).
- **Update and rebuild beside the search.** The owner ruled on
  2026-11-26: a host must be able to tell whether each knowledge base
  changed, and updates and rebuilds must run while searches continue,
  never interrupting the version in use (§7, §8).

## 2. What exists today

All items verified on 2026-11-25 at `v0.4.1`.

| Fact | Evidence |
|---|---|
| Code outside the module cannot import kbcli's packages | probe: `use of internal package github.com/ProjAnvil/kbcli/internal/retrieval not allowed` |
| The chat model is built inside the engine from `config.Config` (API key read from `~/.kbcli/config.yaml`) | `internal/agent/runner.go:116`, `internal/agent/model.go:37-48` |
| One knowledge base per process: one root and one index file per `App` | `internal/app/app.go:42-57`, `Open(cfg, root, indexPath)` at `:61`; the CLI has one `--dir` and one `--index`, `internal/cli/root.go:58-59` |
| A runner carries per-answer state, so one runner cannot serve concurrent asks | `internal/agent/runner.go:44-67`, reset at `:346` |
| BM25 is rebuilt from a deep copy of every chunk (vectors included) whenever the store revision changes | `internal/retrieval/retriever.go:50-59`, `internal/index/store.go:298` |
| A symlinked root indexes **0 files and exits 0** | probe: `kbcli index ./to-docs` → `chunks indexed: 0`; the real path → 2,124 chunks |
| The engine path mutates the process environment and looks for model bundles next to the executable | `internal/embed/rembed.go:94,106`, `:49`, `internal/rerankmodel/rerankmodel.go:57` |
| Only document types are indexed: `.md .markdown .mdx .txt .text .csv .html .htm .pdf .docx` | `internal/ingest/walk.go:24-28` |
| A fixed list of generated directories and every hidden directory are skipped, and so is `.kbvec`; a hidden **file** with a supported extension is indexed | `internal/ingest/walk.go:32-37`, `:102-114` |
| The index file is already written atomically: temp file, fsync, rename over the target | `internal/index/store.go:165-209` |
| An index is read into memory whole; no file handle stays open | `internal/index/store.go:46-100` |
| Every LLM-dependent stage fails open; a failed stream is re-run through `Invoke` | `internal/retrieval/retriever.go:187-216`, `condense.go:54-94`, `rerank.go:71-73`, `internal/agent/runner.go:398-404`, `:458-464`, `:196-205` |
| `kbcli ask` returns a fallback answer with exit code 0 | `internal/cli/ask.go:29-33`, `internal/agent/runner.go:174-179` |
| Stage results reach callers as free-form strings; forced-setting reasons are English sentences | `internal/agent/types.go:36-58`, `internal/config/config.go:199-203, 299-343` |
| A profile forces only the embedder, the rerank switch and type, query translation, retrieval method, `candidate_k` and `bm25_top_k`; every other knob stays settable under `lite` and `pro` | `internal/config/config.go:295-346` |
| Intent modes are `off`, `binary`, `adaptive`; with `off` every message takes the full pipeline | `internal/config/config.go:46-48`, `internal/intent/intent.go:65-68` |
| The settings catalog is data already (52 fields, 8 groups) but lives under `internal/config` | `internal/config/fields.go` |
| Builds and tests pass on Sentia's dependency versions | with langchain-golang `v0.14.4` + rembed `v0.3.1-0.20260826212454-19d673b357bd`: `go build ./...` green; `go vet` and `go test` green for `retrieval`, `intent`, `agent`, `index`, `session`, `embed`; `GOOS=windows` cross-compile green |
| The retrieval core links to 3.7 MB | probe build of `internal/retrieval` with `-ldflags "-s -w"` |
| An index file is about 3.4 KB per chunk, and every `Update` rewrites it whole | measured: 7,182,204 bytes for 2,124 chunks (3,381 bytes each); `internal/app/app.go` `Update` ends in `store.Save(out)` |
| A chunk's ID is its path **relative to its knowledge base's root** plus its ordinal. The same relative path in two knowledge bases gives the same ID | `internal/ingest/dispatch.go:18-21`, `:58` (`chunkID`); `relPath`, `internal/ingest/walk.go:141-154` |
| The index file records its root, the vector width and the embedder version; loading refuses a file whose width or version differs from the embedder | `internal/index/store.go:65-69`, header at `:190-194` |
| BM25's inverse document frequency is computed over one store's chunks | `internal/retrieval/bm25.go:146`, index built at `internal/retrieval/retriever.go:57` |
| `Update` edits the live index one source at a time: `DropSource`, then `Add`, two lock acquisitions apart | `internal/app/app.go:570-573` |
| `Update` reads and hashes every supported file on every call. Size and modification time are recorded per source but not compared first | `internal/app/app.go:557`; `FileState`, `internal/index/types.go:38-44` |
| `Update` saves the whole file even when no source changed | `internal/app/app.go:592` |
| `IndexStale` compares index-affecting settings only. Nothing reports which files changed | `internal/app/app.go:626-637` |
| The first retrieval after any change rebuilds BM25 from a deep copy of every chunk, vectors included, and holds the retriever's lock meanwhile | `internal/retrieval/retriever.go:50-59`, `internal/index/store.go:298-306` |
| `Save` takes a snapshot under the read lock and does the disk write unlocked | `internal/index/store.go:165-181` |
| A rebuild saves over the live path, then swaps the in-memory store. A change made during the build is lost when it publishes | `internal/app/app.go:461`, `:475` |

## 3. Goals, non-goals, anti-goals

### Goals

- **G1 — Public engine API, used by kbcli itself.** `internal/app`, `internal/cli`
  and `internal/tui` call the same package a host calls.
- **G2 — The host supplies everything.** Model, context, paths, profile,
  options and policy arrive as arguments. The engine reads no `~/.kbcli` state.
- **G3 — Many knowledge bases, many concurrent asks** in one process.
- **G4 — Typed outcomes and typed vocabularies.** Every call reports what was
  configured, what ran and what failed, with values a host can enumerate.
  A `Strict` policy removes every fallback.
- **G5 — The host owns the material folder.** The engine indexes what is in
  it and records the tag the host gives it.
- **G6 — Updates and rebuilds never interrupt a search.** Each builds the
  next revision off to the side, writes it, then swaps it in. A search only
  ever reads a published revision.
- **G7 — A pinned intent route.** A host agent that has already decided to
  consult the knowledge base can fix the route to deep RAG.
- **G8 — The settings catalog is exported.** Hosts render kbcli's non-provider
  settings from data and never hardcode a field.
- **G9 — Library hygiene.** No environment mutation, no implicit network, no
  stdio writes, bounded goroutines. This is a goal; §9 is the operative rule,
  amended by `2026-12-07-remote-model-descriptor-spec.md`.
- **G10 — A test suite hosts can run.** The strict fault matrix ships as code a
  host executes against its own wiring.
- **G11 — Several knowledge bases in one search.** A knowledge base is a
  folder with its own index. A search takes several, fans out, fuses by rank
  and reranks once; an update rewrites only the knowledge base it belongs
  to (§7, §14).

### Non-goals

- A wire protocol or `serve` mode (§4, approach B). Not planned: the owner ruled on 2026-11-27.
- Sharing one loaded embedding model between the engine and a host's own
  embedder (§18).
- **Source files.** kbcli does not index a repository's source files in this
  release. A knowledge base is any folder, in principle one that holds only
  source as well. That is not supported today: the ingest covers document
  types only, so such a folder indexes nothing. Treating code as plain text
  is possible and is not in this batch, and kbcli does not parse source.
  The consumer takes another road: its users register SCV's analysis folder
  as the code knowledge base, and its agent reads source with its own tools
  (§18).
- An MCP surface.
- Anything Sentia-specific. The API knows hosts, not products.
- Changing the TUI's offline-first behaviour.

### Anti-goals — a failure even if the code works

- A second, thinner code path for hosts. There is one pipeline.
- Any fallback reachable under `PolicyStrict`.
- An exported type that carries a `~/.kbcli` path, an environment variable or a
  YAML tag across the boundary.
- A free-form sentence where the host has to branch or translate.
- A TUI or CLI behaviour change caused by the host migration.
- An ask that waits for an index job.
- Indexing nothing and reporting success.

## 4. Approaches

### 4.0 Process boundary

**A. Drive the CLI as a subprocess.** Zero API work and the strongest isolation.
But `ask` is single-shot: no streaming, no history, the model comes from kbcli's
own config file, and every question pays a cold start. It also exits 0 on a
fallback answer. **Rejected: it degrades by construction.**

**B. A resident `kbcli serve` with a wire protocol.** Ruled out for good on 2026-11-27. Isolation and hosts in any
language, but it needs everything in C first and then adds a protocol, framing,
authentication, lifecycle and version negotiation. A `language.ChatModel` cannot
cross a process boundary. **Deferred: a thin adapter on top of C.** The types
below are kept data-first so that adapter stays thin.

**C. An in-process engine package.** Chosen on the owner's delegation. The
contract is checked by the compiler: the host pins a version in `go.mod`, and
an API change is a build error. The host's model is passed as an object.
Streaming is a callback. The cost is shared fate; §8 bounds what the engine
does to the host's CPU and memory.

### 4.1 How a host agent reaches the engine

The owner ruled on 2026-11-25, in two steps. First: the consumer's chat is one
agent (react or deep) that also calls workflows, "quick or deep" is not a
routing node, and there is **one tool**. Then: **kbcli does not write the
answer.** It returns the reranked evidence, and the host's agent reads and
searches the files itself.

| Shape | Why not |
|---|---|
| kbcli owns the loop; the host mounts its workflow tools | The workflow tools, the confirmation flow and the tool policies belong to the host's product |
| Two tools, quick and deep | Ruled out by the owner |
| kbcli as a specialist behind a return-direct tool, writing the answer | The previous draft. Ruled out by the owner: it nests a second agent loop, and its inner steps are a black box to the host's tool timeline |
| **One retrieval tool; the host agent reads and answers** | **Chosen.** One loop. Every step — search, read, grep — is a tool event of the host's agent |

"Tool calling" and "the host passes its client" are both true here, at
different layers: tool calling between the host's agent and kbcli, the host's
`language.ChatModel` between kbcli and the model, for the retrieval-side LLM
steps only.

What the host passes, and what it fixes:

- **The query**, in the user's words or rewritten by the host's agent.
- **History**, so that anaphora resolution runs inside kbcli.
- **The model.** `Search` uses it for condense, translation, transforms and
  LLM reranking. Nothing else.
- **The intent route, fixed to deep RAG.** `IntentModeDeepRAG` is a new mode
  value: no classifier is built, every query takes the full retrieval
  pipeline. It is a host setting behind the tool, never a tool parameter.
- **No automatic freshness work.** The host decides when to rebuild (§7).

What the host supplies itself, and kbcli therefore does not export to it:

- File reading and grep. They are the host's own tools over its own folder.
- The answer. kbcli exports its grounding rules as a prompt fragment (§5);
  the host appends them to its agent's system prompt.

kbcli's own agent loop (`Ask`), its bare-named file tools (`kb_search`, `ls`,
`glob`, `grep`, `read_file`), its session memory and its streaming preamble
handling stay for the TUI and the CLI, with behaviour unchanged. The bare
names would also collide with `deepagents`' built-ins
(`deepagents/middleware/filesystem.go:41-46`) if a host mounted them.

## 5. The contract

Module `github.com/ProjAnvil/kbcli/engine`, nested under the product module in
the same repository. Its public packages are `engine` and `engine/enginetest`.
The engine module must be self-contained; it must not require the root product
module. A host imports `github.com/ProjAnvil/kbcli/engine` only. The sketch
below binds names in intent, not in spelling.

```go
type Engine struct{ /* embedder cache, loaded knowledge bases, job coordination */ }

type Options struct {
    CacheDir      string // model cache root; "" = rembed's own lookup. Never set through the process environment.
    Workers       int    // cap on embedding and inference workers; 0 = GOMAXPROCS
    MaxOpenKBs    int    // LRU bound on loaded knowledge bases; 0 = 8
    IndexSlots    int    // concurrent index jobs across the engine; 0 = 1
    AllowDownload bool   // may a missing model be downloaded? Hosts decide. Default false.
}
func Open(Options) (*Engine, error)
func (e *Engine) Close() error
func (e *Engine) Models() []ModelInfo // what is loaded: provider, model ref, dim, domain, provision, precision, loaded-at

// KB is one knowledge base in kbcli's own shape: a folder with its index
// inside it. The host is authoritative for every path.
type KB struct {
    ID        string // the host's stable name; unique in one request, e.g. "docs" or "rp-RP0001"
    Root      string // the folder. Paths inside the index are relative to it; the engine resolves symlinks
    IndexPath string // optional; "" = <Root>/.kbvec
}

// Index-affecting. Sealed into the index file and compared on every later call.
type IndexOptions struct {
    Profile    Profile        // ProfileLite | ProfilePro | ProfileCustom
    EmbedModel string         // model ref for a neural embedder; "" = the default model
    Ingest     *IngestOptions // nil = defaults; ExcludeHidden is one of its fields
    SourceTag  string         // the host's fingerprint of the folder; stamped into the index
}
// Query-time. Passed on every call. Never invalidates an index. A zero value means the profile default.
type QueryOptions struct {
    // every setting that applies without a rebuild: top_k, candidate_k, bm25_top_k, rrf_k,
    // hybrid_vector_weight, bm25_k1/b, min_score, kb_language, query_translation,
    // query_transform, multi_query_count, condense_enabled, intent_mode, rerank_top_n,
    // rerank_model_dir, context_char_budget, context_max_chunk_chars, the session knobs,
    // Language, Agent, FSDeny, MaxToolRounds, Timeout
}

type Progress struct {
    Phase                  string // loading_model | scanning | indexing | saving
    FilesDone, FilesTotal int
    Chunks                 int
    Current                string
}
type IndexInfo struct {
    KB                     string // KB.ID
    Files, Chunks         int
    Revision              uint64
    Changed, Removed      int          // Update only
    BuiltAt               time.Time
    Signature             string       // the index-affecting settings, readable
    SourceTag             string       // what the host passed; "" when none
    Effective             QueryOptions // after the profile's forced changes
    Forced                []PolicyNote // typed: field, old, new, reason key
    StaleFields           []string     // ingest settings that drifted since the build
}

// Full build of one knowledge base in the background. Replaces the live index when complete. Asks never wait for it.
func (e *Engine) Index(ctx context.Context, kb KB, opts IndexOptions, progress func(Progress)) (IndexInfo, error)
// Incremental: re-index files whose content hash changed, drop removed ones, stamp sourceTag.
// target: "" = the whole folder; otherwise one file or a sub-directory, relative
// to kb.Root or absolute. Rewrites kb's index only. With nothing to apply
// it embeds nothing and writes nothing.
func (e *Engine) Update(ctx context.Context, kb KB, target, sourceTag string, progress func(Progress)) (IndexInfo, error)
// Present? Compatible? Which tag was it built from? What changed on disk?
// One result per KB, same order. Embeds nothing and writes nothing.
func (e *Engine) Status(ctx context.Context, kbs []KB, req StatusRequest) ([]KBStatus, error)
type StatusRequest struct {
    Profile    Profile
    EmbedModel string         // the model the host would index with
    Ingest     *IngestOptions // the ingest options the host would index with; nil = defaults
    Deep       bool           // hash every supported file; default compares size and mod time first
}
type KBState string // ready | updating | building | missing | incompatible | stale | failed
type KBStatus struct {
    KB      string   // KB.ID
    State   KBState
    Changed []string // supported files that differ from the index; empty unless ready or updating
    Removed []string // files the index holds that are no longer on disk
    Index   IndexInfo
}

type AskRequest struct {
    KB       KB
    Question string
    History  []Turn             // host-authoritative prior turns
    Memory   *MemoryState       // optional; nil = memory off by configuration
    Model    language.ChatModel // required: the engine never builds a model for a host
    Profile  Profile
    Options  QueryOptions
    Policy   Policy // PolicyLenient | PolicyStrict
}
type Hooks struct {
    OnStage    func(StageReport) // an optimization stage finished
    OnEvidence func([]Hit)       // full evidence, ledger order, republished on every change
    OnTool     func(ToolEvent)   // kb_search | ls | glob | grep | read_file: start | end | denied | error
    OnDelta    func(string)      // answer text
    OnReset    func()            // a tool round began: drop the text already delivered
}
func (e *Engine) Ask(ctx context.Context, req AskRequest, hooks Hooks) (Outcome, error) // the whole answerer; the TUI, the CLI, and hosts that want it

// The retrieval pipeline on its own: what the consumer's agent calls.
type SearchRequest struct {
    KBs     []KB              // one or more folders, searched together (§14). A host narrows a search by passing fewer.
    Query   string
    History []Turn             // enables anaphora resolution (condense)
    Model   language.ChatModel // for condense, translation, transforms, LLM reranking
    Profile Profile
    Options QueryOptions        // IntentModeDeepRAG for the consumer
    Policy  Policy
    OnStage func(StageReport)  // optional: stages as they finish
}

// Hit is one piece of evidence. Its identity is the pair (KB, ChunkID): a
// chunk's ID is unique inside its knowledge base, not across knowledge bases.
type Hit struct {
    KB      string    // KB.ID
    ChunkID string
    Path    string    // the source file, absolute
    Source  string    // the same file relative to KB.Root
    Title, Heading string
    Lines   LineRange // 1-based, in Path
    Text    string    // the passage
    Rank    int       // position in the fused, reranked list
    Score   float64   // the score of the last ranking step, so it is comparable across knowledge bases
}

type SearchOutcome struct {
    Hits []Hit // one list in global order, each Hit naming its KB; never grouped by knowledge base
    // KBs names the revision every searched knowledge base was at, so a host
    // can tell which one was stale.
    KBs    []IndexInfo
    Stages []StageReport
}
func (e *Engine) Search(ctx context.Context, req SearchRequest) (SearchOutcome, error)

// A per-turn citation ledger: several searches in one turn keep [n] stable.
// Entries are keyed by (Hit.KB, Hit.ChunkID).
type Ledger struct{ /* … */ }
func NewLedger() *Ledger
func (l *Ledger) Register(hits []Hit) (numbers []int, all []Hit)

// kbcli's grounding rules (source priority, untrusted retrieved text,
// verification before answering) for a host to append to its agent's prompt.
func GroundingPrompt(lang Lang) string

// Typed vocabularies. A host enumerates these to branch, translate and test.
type StageName       string // StageIndex | StageIntent | StageCondense | StageTranslation | StageTransform | StageRetrieval | StageRerank | StageGeneration | StageMemory
type StageConfigured string
type StageRan        string
type WarningKind     string // memory_extraction_failed | memory_compaction_failed | stale_index (Lenient only)
type Code            string
type ForcedReason    string
type IntentMode      string // IntentOff | IntentBinary | IntentAdaptive | IntentDeepRAG (pinned)

func StageNames() []StageName
func (StageName) ConfiguredValues() []StageConfigured
func (StageName) RanValues() []StageRan
func WarningKinds() []WarningKind
func Codes() []Code
func ForcedReasons() []ForcedReason
```

### Settings

kbcli's non-provider settings travel as data. A host renders the catalog; it
does not restate it. Which groups a host locks (the consumer locks the intent
route and session memory) is the host's page decision.

```go
type SettingSpec struct {
    Key, Group     string      // stable keys; the host supplies labels
    Kind           SettingKind // int | float | bool | enum | string
    Min, Max, Step float64
    Options        []string
    IndexAffecting bool
    Default        string
}
type Settings map[string]string

// Every non-provider, non-secret field. Provider and secret fields never appear.
func SettingCatalog() []SettingSpec
// Overlays overrides on defaults and validates. Issues name the field and the rule.
func ResolveSettings(defaults, overrides Settings) (Settings, []Issue)
// Applies the profile's forced changes and reports each with a typed reason.
func ApplyProfile(Settings) (effective Settings, forced []PolicyNote)
```

Rules that hold for every call:

- `ctx` cancellation stops the work. A cancelled call returns `ErrCanceled`
  and writes nothing.
- Hooks are called synchronously on the caller's goroutine, never concurrently.
- Errors are `*engine.Error{Code, Stage, Cause}` with `Unwrap`. `Code` is the
  typed `Code`: `INVALID_ARGUMENT`, `ENGINE_CLOSED`, `KB_ROOT_INVALID`,
  `INDEX_NOT_FOUND`, `INDEX_INCOMPATIBLE`, `INDEX_FAILED`,
  `PROFILE_UNSUPPORTED`, `MODEL_REQUIRED`, `MODEL_UNSUPPORTED`,
  `MODEL_UNAVAILABLE`, `STAGE_FAILED`, `RETRIEVAL_FAILED`, `LIMIT_REACHED`,
  `CANCELED`.
- The CLI keeps its exit codes: config → 2, no index → 3, LLM → 4,
  retrieval → 5.
- **Hits carry a location.** `Source`, `Heading`, and `LineStart` / `LineEnd`
  for text formats or `Page` for PDF. `Chunk` today has no line range; ingest
  records it.
- **Two kinds of settings, kept apart.** Index-affecting settings live in
  `IndexOptions`; query-time settings live in `QueryOptions`. A profile forces
  exactly the subset it forces today. A `lite` user's `top_k: 10` stays `lite`.
- **Prose stays out of the contract.** Whatever a host must branch on,
  translate or test against is a typed constant it can enumerate.

## 6. Outcomes and the Strict policy

```go
type Status string // answered | degraded | extractive | refused | failed

type Outcome struct {
    Status   Status
    Answer   string       // "" when failed
    Hits     []Hit        // ledger order: [n] in Answer is Hits[n-1]
    Stages   []StageReport
    Index    IndexInfo    // the index revision this answer was produced from
    Warnings []Warning
    Memory   *MemoryState // only when the host passed one
    Meta     AnswerMeta   // the answer's diagnostics, copied from the agent; zero in Search
}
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
type StageReport struct {
    Name       StageName
    Configured StageConfigured
    Ran        StageRan
    Duration   time.Duration
    Err        *Error
}
```

`Outcome.Meta` carries the diagnostics the answer object already made: the
intent decision, the condense and translation detail, and the reason for a
fallback. It passes them through unchanged so the host's TUI status line and
`kbcli ask --json` keep the fields they have always shown; a search has no
answer and reports none. The host's own counts (facts, session title, summary)
are not in this contract and stay with the host.

| Status | Meaning | Reachable under Strict |
|---|---|---|
| `answered` | The model produced a grounded answer and every configured stage ran as configured | yes |
| `degraded` | The model answered, but at least one configured stage fell back | **no** |
| `extractive` | No model answer; a deterministic extract of the top evidence | **no** |
| `refused` | Retrieval found no evidence; the engine refused without calling the model | yes |
| `failed` | Nothing presentable; returned as `*engine.Error` | yes |

| Stage | `Configured` | `Ran` | Lenient fallback | Strict |
|---|---|---|---|---|
| index | host-managed | `ready` \| `refused` | — | a refused index fails the call |
| intent | `off` \| `binary` \| `adaptive` \| `deep_rag` | `off` \| `llm` \| `rule` \| `deep_rag` | rule | `rule` fails the call |
| condense | `on` \| `off` | `not_needed` \| `llm` \| `rule` | rule | `rule` with history fails the call |
| translation | `auto` \| `on` \| `off` | `same_language` \| `applied` \| `disabled` | skipped | skipped fails the call |
| transform | `none` \| `hyde` \| `multi_query` \| `decomposition` \| `step_back` | the transform \| `none` | plain search | plain search fails the call |
| retrieval | `vector` \| `bm25` \| `hybrid` | same | original query | fails the call |
| rerank | `off` \| `aikit` \| `cross_encoder` \| `llm` \| `local_maxsim` | same | original order | original order fails the call |
| generation | always | `model` | `extractive`; stream failure re-run through `Invoke` | fails the call; no re-run |
| memory | `on` \| `off` | `applied` \| `off` \| `failed` | ignored | **warning**, the answer stands |

Six deliberate boundaries:

- `same_language` and `not_needed` are outcomes, not fallbacks.
- `intent: deep_rag` and `intent: off` are configured values, not fallbacks.
- `memory: off` is a configured value. A host that supplies memory another
  way sees `off` / `off` and nothing degraded.
- Memory is not answer-critical. A failed extraction is a `Warning`.
- Nothing in an `Ask` ever rebuilds.
- `Search` stops at rerank. It reports the index, intent, condense,
  translation, transform, retrieval and rerank stages, never generation or
  memory. Under `PolicyStrict` a stage that did not run as configured makes
  the call fail, and the host gets no hits.

Under `PolicyLenient` behaviour is unchanged; only reporting improves.

## 7. The knowledge base folder, its index file, updates and rebuilds

- **The host decides which folders are knowledge bases.** For the consumer
  that is its users' choice: today a project's documents, materialized from
  its database, and SCV's analysis folder. No path is special to the engine.
  The host may also discover candidate folders itself and offer them; to the
  engine a discovered folder is an ordinary `KB`.
  The engine indexes what its ingest rules cover and nothing else.
- **A knowledge base is a folder with its index inside it.** That is kbcli's
  own shape — `kbcli index <dir>` writes `<dir>/.kbvec` — and it is what the
  owner asked for on 2026-11-26: at query time, hand kbcli several folders
  that each hold a `.kbvec`. The index file is hidden, so the walk skips it
  and so does a host's fingerprint of the folder (`IngestOptions.ExcludeHidden`).
  `KB.IndexPath` may point elsewhere for a host that wants it out of the folder.
- **Several knowledge bases are searched together, and need no common parent.**
  Each keeps its own `Root`, because the paths inside an index file are
  relative to it. `Search` takes a list (§14).
- **Evidence identity is the pair (`KB.ID`, chunk ID).** A chunk's ID is
  derived from its path relative to its own root
  (`internal/ingest/dispatch.go:58`), so `README.md` in two knowledge bases has
  the same ID. Every `Hit` therefore names its `KB` and carries an absolute
  `Path`, and the ledger keys on the pair. Two checks are explicit: a `KB.ID`
  used twice in one request fails with `KB_DUPLICATE_ID`, and a `KB.Root` that
  lies inside another fails with `KB_OVERLAP`. The second is the one case where
  two knowledge bases hold the same file; keeping one copy quietly would hide
  the mistake.
- **Roots are resolved.** Every operation resolves every `KB.Root` with
  `filepath.EvalSymlinks`, which fixes the symlinked-root bug for every host.
- **Source tags are per knowledge base.** `IndexOptions.SourceTag` and
  `Update`'s `sourceTag` are stamped into the index header and returned by
  `Status`. The host fingerprints each folder, compares the tag, and decides
  whether to rebuild that knowledge base. The engine never computes change by
  itself and never rebuilds on its own.
- **Hidden entries.** Today only a fixed list of generated directories is
  skipped. `IngestOptions.ExcludeHidden` skips every entry whose name starts
  with a dot. It is off by default so TUI behaviour is unchanged; a host whose
  fingerprint ignores hidden files turns it on, so the two cannot disagree.
- **Empty is not silently empty.** `Index` reports `Files` and `Chunks`. If the
  walk found supported files and fewer chunks were written with no parse error,
  the call fails with `INDEX_FAILED`. A folder with no supported files indexes
  to zero chunks successfully and asks return `refused`.
- **Mismatch is per knowledge base.** *Incompatible*: the embedder domain
  differs; the vectors mean nothing under the request's profile. Every
  knowledge base of a search is loaded against that request's one embedder,
  as `index.Load` does today (`internal/index/store.go:65-69`), so a knowledge
  base built with another model cannot slip into a search. `Status` reports
  it, `Search` over it returns `INDEX_INCOMPATIBLE` naming the `KB`, and only
  `Index` repairs it. *Stale*: only ingest settings drifted and the vectors
  are still valid; `StaleFields` names them. Under `PolicyLenient` the search
  proceeds and reports them (today's INDEX STALE banner); under `PolicyStrict`
  the call fails with `INDEX_INCOMPATIBLE`.
- **The engine enforces this itself.** Never answering from an incompatible
  index is an engine invariant on `Ask` and `Search`.
- **`Update` is incremental and never rebuilds.** It uses the ingest options
  recorded in the file, so an index is never mixed across two chunkings. It
  returns `INDEX_NOT_FOUND` when the file is missing and
  `INDEX_INCOMPATIBLE` when the embedder domain differs.
- **Change detection is cheap.** Every source is recorded with its size and
  modification time as well as its content hash. A check compares size and
  time first and reads a file only when they differ. With nothing changed
  that is one `stat` per supported file. Today `Update` reads and hashes
  every file on every call (`internal/app/app.go:557`). `Status` runs the
  same check without embedding or writing, and reports the files that
  changed and the ones removed; `StatusRequest.Deep` hashes every file
  regardless of size and time.
- **`Update` can target one file, and stays inside one knowledge base.**
  `target` keeps what `kbcli update <path>` does today
  (`internal/app/app.go:500`): one file, or a sub-directory. With no target
  the whole folder is checked, so a host does not have to track which files
  moved. With nothing to apply it embeds nothing and writes nothing; today
  it rewrites the whole file regardless (`internal/app/app.go:592`). One
  call rewrites one index file, once, atomic replace. That cost scales with
  the knowledge base that changed, not with everything the host has. A
  deleted file cannot be the target; update its folder to drop it.

### Updates and rebuilds never interrupt a search

Every loaded knowledge base has a **published revision**: chunks, source
states and BM25 postings, immutable once published. `Search` and `Ask` read
it. `Update` and `Index` never write into it. Each builds the next revision
off to the side, writes it to disk, and only then swaps it in, in one
pointer assignment under that knowledge base's write lock. A search in
flight finishes on the revision it took; the next one gets the new one; the
old one is reclaimed when nothing references it. Every search names the
revision each knowledge base was at (`SearchOutcome.KBs[i].Revision`).

What the code does today, and why it has to change:

- `Update` edits the live index one source at a time — `DropSource`, then
  `Add` — so a search between the two sees that source's passages gone, and
  one in the middle of a many-file update sees part old, part new
  (`internal/app/app.go:570-573`).
- The first retrieval after any change rebuilds BM25 from a deep copy of
  every chunk, and holds the retriever's lock while it does
  (`internal/retrieval/retriever.go:50-59`).
- `IndexStale` reports whether the index-affecting settings moved, never
  whether a file did (`internal/app/app.go:626-637`).

**`Update`: apply what changed.**

1. Find the delta with the check above. No locks. Nothing to apply: stop.
2. Embed the changed sources. No locks. The embedder is not held
   exclusively; a build never keeps a search from embedding its query.
3. Build the next revision off to the side: the chunk list and the ID map
   copied and patched (vectors are immutable and shared), BM25 postings
   patched for the delta, never rebuilt whole.
4. Write it: `<KB.IndexPath>.tmp-<pid>-<seq>`, fsync, rename over
   `KB.IndexPath`. No lock is held for the I/O. The name keeps the leading
   dot, so a fingerprint taken meanwhile does not count it.
5. Swap the published pointer. One assignment.

**`Index`: rebuild.**

1. Build a complete new revision on the side, BM25 postings included, so the
   first search on it is not slow. The published revision is not touched for
   the whole build, however long.
2. **Catch up before publishing.** The engine journals every `Update` that
   succeeded on this knowledge base since the build started, and replays
   those files onto the new revision. It then runs the check once more
   against the sizes and times it recorded when it read each file, and
   applies whatever moved since. A change that lands during a one-hour
   rebuild is in the revision that comes out of it.
3. Write, then swap, as above.

**Rules that hold for both.**

- **One writer per knowledge base.** An `Update` and an `Index` on the same
  knowledge base serialize on its write lock. A build holds that lock only
  for the catch-up and the swap, never for the build itself, so an `Update`
  during a rebuild applies to the published revision at once and is
  journaled. Checks never queue behind either. Knowledge bases do not wait
  on one another.
- **Disk before memory.** A failed write or a crash leaves the published
  revision and the file in agreement: both complete, both the old one. A
  host clears its change records only when the call returns, so the change
  is applied again.
- **A job that fails or is cancelled leaves the published revision
  untouched.**
- **No change, no work.** An `Update` with nothing to apply embeds nothing
  and writes nothing.

## 8. Concurrency and resources

- **Reads and writes are separate lanes.** A search takes the published
  revision of each knowledge base and never queues behind an `Index` or an
  `Update`. **Per-knowledge-base state** is that pointer, swapped under a
  write lock. **Per-answer state** (citation ledger, stage collector, active
  language) moves off the runner onto an object created for each `Ask`.
- **One writer per knowledge base** (§7). `Index` holds the write lock only
  to catch up and to swap.
- **BM25 belongs to the revision** and is patched for the delta when the
  next revision is built. Nothing is rebuilt on a search. Today the first
  retrieval after a change rebuilds it and blocks other retrievals
  (`internal/retrieval/retriever.go:50-59`).
- **The engine owns the models it loads.** One embedder per (provider, model
  ref, precision, domain version), loaded on first use, closed with the
  engine. `Models()` reports what is resident. An embedder call from a build
  and one from a search are independent calls; neither waits for the other
  to finish a job.
- `IndexSlots` bounds concurrent builds across the engine and `Workers`
  bounds inference workers and ingest parallelism, so a long rebuild leaves
  CPU for searches. The target is in §12.
- **Loaded knowledge bases are bounded** by `MaxOpenKBs`; one that was
  evicted is loaded on its next use.
- Acceptance: `go test -race` with 32 concurrent searches during an `Index`
  and during an `Update` that changes 50 sources; no search blocks; no
  search observes a source missing or a mix of two revisions; every outcome
  names the revisions it used; p50 search latency during a full rebuild is
  within the budget in §12.

## 9. Library hygiene

Enforced by tests, not by convention. The `engine` package and everything it
imports must not:

- call `os.Setenv` or `os.Unsetenv`;
- call `os.Exit`;
- write to stdout or stderr;
- read or write under `$HOME/.kbcli`;
- look for model bundles next to `os.Executable()` unless the host passes that
  directory explicitly;
- open a network connection on one of three host-authorized paths: a model
  download behind `Options.AllowDownload`; a `cross_encoder` rerank against a
  `RerankBaseURL` the host passed; or remote embedding against a descriptor
  the host registered in `Options.RemoteEmbedders`. A missing model is
  `PROFILE_UNSUPPORTED`. Remote inference is not a download, so
  `Options.AllowDownload` never gates it.

The CLI and TUI keep their current behaviour by passing these things
explicitly. The engine module must not import the root product module,
`internal/config`, `internal/settings`, `internal/rerankmodel`, `internal/tui`,
`gopkg.in/yaml.v3`, or any TUI dependency. The engine module's support packages
are public Go packages so that the root product can keep compile-time type
identity; they are not part of the stable contract. Only `engine` and
`engine/enginetest` are supported host imports.

## 10. Host migration

`internal/app` becomes a host. The TUI and CLI keep their behaviour and tests.

| Today (`internal/app`) | After |
|---|---|
| `Open` / `OpenFresh` / `load` | `engine.Open` once, then `Status` |
| `Build` / `BuildWithProgress` / `Reindex*` | `Engine.Index` |
| `Update` | `Engine.Update` (sourceTag empty) |
| `Ask` | `Engine.Ask` with `PolicyLenient`; the model comes from the host's `buildModel(cfg)`; `QueryOptions` from the host's config |
| `Search` | `Engine.Search` |
| `NewWindow` | `Engine.Ask` with a per-window `MemoryState` |
| `IndexStale` | `Engine.Status` (`StaleFields`) |

Settings and the setup wizard stay host-side. Model download lives in the
engine's `engine/model` component so an engine-only host can provision both
the embedder and the reranker; see `2026-12-06-model-component-spec.md`. The
field catalog the TUI's settings screen renders from becomes the same catalog
`SettingCatalog` exports.

Parity is checked, not assumed: a contract test in `engine` exercises every
operation the CLI and TUI perform, and the existing suites must pass unchanged.

## 11. Compatibility and release

- langchain-golang moves `v0.14.3` → `v0.14.4` to match Sentia (verified green).
- **API stability.** Within `v0.5.x` the exported surface is additive-only; a
  breaking change is `v0.6.0`. A CI check diffs the exported API against a
  golden file. The typed vocabularies and the settings catalog are part of
  that snapshot.
- The root product module keeps the contract to itself under `internal/`. The
  nested engine module has public support packages only to give the root product
  compile-time type identity; hosts import only `engine` and `engine/enginetest`.
- The engine module is tagged `engine/vX.Y.Z`. The root product module keeps its
  `vX.Y.Z` tag. Both tags are in this repository.
- Version order: tag `engine/v0.5.0`, then tag the root `v0.5.0`, then the
  consumer bumps. No `replace` directive in any published `go.mod`. A committed
  `go.work` may contain a workspace-only `replace` so an untagged checkout can
  resolve the nested module; consumers outside the workspace never see it.
- A chunker-version bump makes existing indexes *stale*. That is the intended
  signal for a host to rebuild.
- **Release.** This batch ships as one minor version, `v0.5.0`. The latest tag
  is `v0.4.1`. `CHANGELOG.md` gets a `## [0.5.0]` entry in the Keep a
  Changelog format the file already uses. Phase 0's two fixes ride in the
  same release; a separate patch release is not required. Pushing the tag
  runs the release workflow, so the owner pushes it.
- **README.** `README.md` and `README.zh-CN.md` no longer say "The TUI is
  the whole product." (`README.md:16`, `README.zh-CN.md:16`). kbcli is one
  engine with a TUI and a CLI on top of it, and hosts import
  `github.com/ProjAnvil/kbcli/engine`. The sentence that kbcli imports no
  other ProjAnvil repository at build time or run time (`README.md:32`)
  stays true.

## 12. Performance budgets

Baselines are recorded first, then gated relative to themselves in CI.

| Path | Measured today (2026-11-25, arm64 Apple silicon, 2,124 chunks) | Target |
|---|---|---|
| `lite` retrieval, no model calls | not yet isolated | baseline in Phase 0; no regression afterwards |
| `pro` embedding, full build | ≈ 70 s for 2,124 chunks (about 30 chunks per second) | record a curve up to 100,000 chunks; a host schedules around it |
| `Update` of a small change | rewrites the index of the knowledge base the change belongs to: ≈ 3.4 KB per chunk of that index | one knowledge base per kind of material keeps each index small; a single index above 150,000 chunks (≈ 500 MB) is the case for splitting that one further |
| `Search` over several knowledge bases | not measured; the capability does not exist yet | the single searches run concurrently; one rerank of at most `candidate_k` passages, as today |
| `Status` check, nothing changed | today `Update` reads and hashes every supported file | one `stat` per supported file; no file opened |
| Search latency during a full `pro` rebuild | not measured | at most 2× the idle p50; if exceeded, lower the build's worker cap first |
| `pro` `local_maxsim` rerank, 50 candidates | ≈ 2.4 s p50 per query | ≤ 500 ms p50, by caching per-chunk token vectors |
| Model load | once per engine | shared across knowledge bases |

## 13. Testing

- Unit tests of every `engine` operation against fake models and fake stores.
- A **strict matrix**: for each stage and each failure injection, the call
  returns `failed` with that stage named and an empty `Answer`.
- Status contract: one golden `Outcome` per `Status`.
- **Swap**: concurrent asks during `Index`; every ask completes without
  waiting; a job killed before the rename leaves the old index live; a job
  killed between rename and swap leaves a restart on the new file.
- **Pinned intent**: `IntentModeDeepRAG` never constructs a classifier and the
  stage reports `deep_rag` / `deep_rag`.
- Concurrency: `-race`, asks during `Index` and `Update`.
- Hygiene: `HOME` in a temp dir and untouched; environment snapshot equal
  before and after; `AllowDownload=false` with an absent model yields
  `PROFILE_UNSUPPORTED` with no socket opened.
- Symlinked root indexes the same chunk count as the real path.
- `ExcludeHidden`: a folder with a `.DS_Store` and a `.git` directory indexes
  and hashes the same as without.
- `SourceTag` round trip through `Index`, `Update` and `Status`.
- **Several knowledge bases:** the same relative path in two knowledge bases
  stays two pieces of evidence through a search and through the ledger; an
  overlapping pair returns `KB_OVERLAP`; a repeated ID returns
  `KB_DUPLICATE_ID`; a knowledge base built with another embedder does not
  load; a search over a missing `.kbvec` names the knowledge base; the
  reranker is invoked once.
- **No partial state:** 32 concurrent searches during an `Update` that
  changes 50 sources never observe a source missing or a mix of two
  revisions.
- **No change, no write:** an `Update` that finds nothing leaves the index
  file's modification time unchanged.
- **Cheap check:** a `Status` with nothing changed opens no file for
  reading.
- **Catch-up:** start an `Index`, change and `Update` one source while it
  runs, let it publish; the published revision holds the new source.
- **Disk before memory:** a write that fails leaves the published revision
  and the file equal.
- `StatusRequest.Deep` finds a change that kept its size and modification
  time.
- Hits report line ranges and PDF pages.
- Index format: v3 round trip; v1 and v2 files load.
- CLI and TUI suites pass unchanged through the migration.
- Cross-compile matrix unchanged (`CGO_ENABLED=0`, five targets).

**`engine/enginetest`** ships the same machinery for hosts: a scripted
`language.ChatModel` fake, the stage fault injector, and the strict matrix as
a suite a host runs in its own repository against its own wiring. The public
`engine` package carries no test hook.

## 14. Work plan

| Phase | Scope | Exit criteria |
|---|---|---|
| 0 | Performance baselines; API golden scaffolding; fix the symlinked root and the zero-chunk success | regression tests for both; ships inside the minor release |
| 1 | `engine` package with `Index`, `Update`, `Status`, `Search`, `Ask`; `IndexOptions` and `QueryOptions` replace `config.Config`; typed vocabularies; settings catalog export; model injection; `SourceTag`; `ExcludeHidden`; `internal/app` migrated | CLI and TUI suites green; contract test green; vocabulary and catalog snapshots in the API golden |
| 2 | `StageReport`, `Status`, `PolicyStrict`; `IntentModeDeepRAG`; `enginetest`; TUI status line consumes the reports | strict matrix green inside kbcli |
| 3 | Per-answer state; **published revisions** (an update and a rebuild both build off to the side, write, then swap); incremental BM25; the cheap change check; `Models()`; worker caps; environment and executable lookups moved to hosts | the §13 tests green; hygiene tests green; `-race` clean |
| 4 | **Several knowledge bases in one search** (below): fan-out, fusion by rank, one rerank, `Hit.KB`; `kbcli search` takes `--dir` more than once | a docs-only update rewrites only the docs index; `README.md` in two knowledge bases stays two hits; a search returns one fused, reranked list |
| 5 | Hit locations; index format v3; README positioning (EN and zh-CN); CHANGELOG entry | tests green; ready to tag `v0.5.0` |
| 6 | `local_maxsim` token-vector cache; build-time curve | budget in §12 met |

Sentia's first batch needs phases 1–5. Phase 6 is not in this batch.
Tagging and pushing `v0.5.0` is the owner's action.

Implementation note (2026-12-01, after ruling 16): the paths named in this
spec and in the phase plans are pre-split. The engine support packages now
live under the engine module as `engine/index`, `engine/retrieval`,
`engine/embed`, `engine/ingest`, `engine/i18n`, `engine/agent` and, from phase
3, `engine/sparse`. The root's `internal/*` packages of those names are thin
compatibility aliases. `internal/rerankmodel` and `internal/app` remain in
the root product. Only `engine` and `engine/enginetest` are supported host
imports.

### Several knowledge bases in one search, and how others do it

One `.kbvec` per folder is kbcli's shape, and it stays. What changes is that
a search may be given several folders. Two measured facts make that worth
having:

- Every `Update` rewrites the whole file: about 3.4 KB per chunk, so
  100,000 chunks rewrite roughly 340 MB and 1,000,000 roughly 3.4 GB, for a
  change to one file.
- The whole file is resident, twice that during a swap.

The owner's direction (2026-11-26) is that knowledge bases are folders the
consumer's users pick, and a search takes several. Today its owner picks two
per project: the feature / spec / plan documents, and SCV's analysis folder,
one for every repository. Different things produce and change them, on
different schedules, so they are indexed separately and searched together.

Consequences:

- **An update stays inside its knowledge base.** Documents and code change on
  their own schedules, so they stop paying for each other.
- **Each knowledge base keeps its own root.** The paths in an index file are
  relative to it. The previous draft put every index under one shared root to
  keep chunk IDs apart; that is withdrawn. IDs are made unique where they
  leave the engine instead: every `Hit` names its `KB` (§7).
- **Knowledge bases load on demand.** Memory follows the hot set, not the
  corpus.

**How others search several knowledge bases at once.** Read at the source on
2026-11-26, except where marked:

| Who | How the knowledge bases are queried | How the lists become one |
|---|---|---|
| Dify | one thread per knowledge base, results pooled (`api/core/rag/retrieval/dataset_retrieval.py`, `multiple_retrieve`) | a second rerank over the pool; the code says "Skip second reranking when there is only one dataset". With rerank off, the pool is sorted by raw score (`calculate_vector_score`). The docs: rerank settings "apply only when the node searches two or more knowledge bases" |
| RAGFlow | one query against the document engine, knowledge bases as a filter: `filters["kb_id"] = r.KbIDs` (`internal/service/nlp/retrieval.go`, `GetFilters`) | one rerank over the candidates: "Retrieve candidates for reranking … Perform reranking via scoreSearchResult()". `rerank_candidates_count` defaults to 64 |
| FastGPT | one vector query filtered by `datasetId: { $in: datasetIds }` (`packages/service/core/dataset/search/defaultRecall/embeddingRecall.ts`). Separately, a workflow node joins the results of two or more knowledge-base search nodes | paths are fused by weighted RRF, `weight * (1 / (60 + rank))` (`packages/global/core/dataset/search/utils.ts`), then the rerank model scores the candidates. The merge node: 「按数据块 ID 自动去重，使用 RRF 重新计算综合排序」 |
| Open WebUI | the docs cover several queries, not several collections: results are "merged by rank (the top result of each query, then the second of each, and so on)" | "BM25, with re-ranking powered by CrossEncoder" |
| Vespa | each content node ranks its own hits | "re-ranking can occur after the content nodes have returned the merged top-scoring hits to the stateless container" (<https://docs.vespa.ai/en/phased-ranking.html>) |
| RAGRoute, federated search for RAG | candidates are fetched from the selected sources | they "are reranked jointly using a neural reranker to produce a global top-k list" (<https://arxiv.org/html/2502.19280>) |
| Elasticsearch | one request names several indices or an index pattern (<https://www.elastic.co/docs/reference/elasticsearch/rest-apis/search-multiple-data-streams-indices>). Each shard "maintains its own TF and DF statistics" (<https://www.elastic.co/blog/understanding-query-then-fetch-vs-dfs-query-then-fetch>) | the coordinating node merges by score; a pre-query for global frequencies exists for when local numbers distort it |
| Qdrant | recommends "a single collection with payload-based partitioning" in most cases, several collections when "you have a limited number of users and you need isolation" (<https://qdrant.tech/documentation/manage-data/collections/>) | — |
| Pinecone | one namespace per query. **Not verified:** from search summaries of Pinecone's support answer and blog; the pages were not opened | — |
| LlamaIndex | `QueryFusionRetriever` "combine[s] retrieval results from multiple queries and multiple indexes" (<https://docs.llamaindex.ai/en/stable/examples/retrievers/reciprocal_rerank_fusion/>) | reciprocal rank fusion |
| Cormack, Clarke and Buettcher, SIGIR 2009 | — | RRF "consistently yields better results than any individual system" (<https://dl.acm.org/doi/10.1145/1571941.1572114>) |

Two shapes, and both are established:

1. **One store, knowledge base as a filter** (RAGFlow, FastGPT, and what Qdrant
   recommends). Every score is computed on the same statistics. It needs one
   store, one schema and one lifecycle for everything.
2. **Several indexes, fan-out, merge** (Dify, Elasticsearch, LlamaIndex). Each
   index keeps its own lifecycle. The price is that raw scores from two
   indexes are not comparable, so the merge is by rank or a reranker runs
   after it. Dify makes the point in code: weighted-score reranking over
   knowledge bases with different embedding models raises
   `The configured knowledge base list have different embedding model, please set reranking model.`

kbcli's unit of storage is one file per folder, so it cannot filter across
knowledge bases in one query; and the consumer's knowledge bases are built on
different schedules. So kbcli takes the second shape.

**What that means for the engine:**

1. Condense runs **once** per search, not once per knowledge base.
2. Each knowledge base runs its own hybrid retrieval, concurrently: vector
   and BM25, fused by RRF with today's weights. BM25's IDF is computed per
   store (`internal/retrieval/bm25.go:146`), exactly like a shard's local
   document frequencies, so retrieval scores from two knowledge bases are not
   comparable.
3. **The rerank input is capped at `candidate_k` in total.** Today the
   reranker scores every candidate and the list is cut to `rerank_top_n`
   afterwards (`internal/retrieval/rerank.go:101`), so two knowledge bases
   would double the rerank work. When the candidate lists add up to more than
   `candidate_k`, they are fused by RRF, by rank, and cut to it. `fuseRRF`
   already does this for the vector and BM25 lists. RRF also keeps a small
   knowledge base from being crowded out before the reranker sees it: its
   first hit contributes what the first hit of any other does. Under the cap
   this step does not run.
4. **One rerank decides the order.** Reranking runs once, on the capped union,
   so passages from different knowledge bases compete under one scorer. A
   reranker's score depends on the query and the passage, not on which
   knowledge base the passage came from, so those scores can be compared.
   Retrieval scores cannot (item 2). `min_score` applies after it, as today.
5. **With rerank off, the fusion score is the order.** The `lite` profile has
   no reranker. Then step 3 always runs, and its RRF score ranks the result.
   Rank is the only thing two knowledge bases have in common.
6. Corpus language is a property of a knowledge base (`corpusLanguage` reads
   one store), so translation is decided per knowledge base: a Chinese
   document knowledge base and an English code one can take different search
   strings from one question.
7. Identity is (`KB.ID`, chunk ID), and overlapping folders are rejected (§7).

**One ordered list, not one list per knowledge base.** `SearchOutcome.Hits`
is a single list in global order, each `Hit` naming its `KB`. A host that
wants them grouped can group them. Why the order is worth a rerank (primary
sources, 2026-11-26):

- *Noise hurts.* "a clear pattern of progressive accuracy degradation as the
  number of distracting documents included in the context increases";
  "retrieving between 3 and 5 documents is the most effective choice"
  (Cuconasu et al., ICSE 2024, <https://arxiv.org/abs/2401.14887>).
- *More is not better.* "model performance saturates long before retriever
  performance saturates"; going from 20 to 50 retrieved documents gains about
  1% at a much longer input (Liu et al., TACL 2024,
  <https://arxiv.org/abs/2307.03172>).
- *Position matters.* Both papers find that a relevant passage at the start
  or the end of the context is used better than one in the middle. Lists
  grouped by knowledge base are ordered by source, not by relevance.
- *Concatenation captures little.* Lefortier et al. blended the ranked lists
  of two sources. Round-robin gained +1.90% ERR@5 and raw-score merging
  +0.02%; methods that learned a cross-source score gained +11% to +13%, and
  the oracle +26.06% (<https://staff.fnwi.uva.nl/m.derijke/wp-content/papercite-data/pdf/lefortier-blending-2014.pdf>).
  The same paper reports that, for two very different sources, one unified
  scorer did not beat one scorer per source. That is why the consumer's spec
  has its agent evaluate the ordering before release.

Without a cross-knowledge-base order, a result can bound its size only by
taking the top *n* from each knowledge base. One with nothing relevant then
still contributes *n* distractors, and the count grows with the number of
knowledge bases.

A search over *n* knowledge bases costs what the *n* single searches cost —
they run concurrently — plus one rerank of at most `candidate_k` passages,
which is what one search costs today. A host that knows which ones matter
passes fewer `KB`.

The CLI gets the same thing for `kbcli search`: `--dir` may be given more
than once. `kbcli ask` and the TUI keep one knowledge base, because their
file tools are rooted at one folder.

Splitting one kind of material further, by hash buckets, is only needed when
a single index outgrows the threshold in §12. It stays out of this spec.

## 15. Risks

- **API churn before 1.0.** kbcli is 17 commits old. The golden-API check and
  the additive-only rule are the mitigation.
- **TUI regressions during the host migration.** Mitigated by migrating with
  the existing suites as the gate.
- **A rebuild holds two revisions in memory** for the length of the build
  plus the tail of in-flight searches: all of the new one, and the old one's
  chunk list (an `Update` copies only that list; vectors are shared). A
  single large knowledge base makes that a real cost; one per kind of
  material bounds it.
- **Two resident copies of a neural embedder** when a host also loads one.
  Visible through `Models()`; not solved here.
- **The host's fingerprint and the engine's walk can disagree** on what counts
  as material. A curated folder (one file type, no hidden entries) keeps them
  equal; `ExcludeHidden` removes the commonest cause.
- **aikit is an experimental API**, pinned, and its cross-encoder is
  English-only.
- **One langchain-golang version for host and engine.**

## 16. Calls made in this document

The owner delegated the direction. These follow from the rulings; each is
overridable.

1. `engine` is a subpackage.
2. Hosts always inject the model.
3. The TUI and CLI stay `PolicyLenient`.
4. A pinned route is a new intent mode value, `deep_rag`, not a reuse of `off`.
5. The engine stamps the host's fingerprint and never computes change itself.
6. `ExcludeHidden` is opt-in, so TUI behaviour is unchanged.
7. Index files may live outside the folder.
8. `Index` swaps; `Update` is in place. Neither blocks an ask.
9. Rename before swap.
10. Index-affecting settings are sealed into the index; query-time settings
    are per call.
11. Stale ingest settings fail under `PolicyStrict` and only warn under
    `PolicyLenient`.
12. Vocabularies are typed and enumerable; the fault matrix ships in
    `enginetest`.
13. The engine resolves embedders through `embed.Descriptor` values the host
    registers in `Options.RemoteEmbedders`. Each `.kbvec` header names the
    model that built it; descriptors and credentials arrive only through
    `Options`, never per call.
14. The consumer takes evidence only. `Search` is its entry point and carries
    the host's history and model; `Ask` stays for the TUI, the CLI, and any
    host that wants the whole answerer.
15. A knowledge base is a folder with its own index, and a search may take
    several. The previous shape — several index files under one shared root —
    is withdrawn. Hash-bucket sharding of one kind is not in this spec.
16. A search over several knowledge bases returns one list in global order.
    One rerank decides the order. The cross-knowledge-base RRF only caps the
    rerank input at `candidate_k`, and ranks the list when rerank is off.
17. Evidence is identified by (`KB.ID`, chunk ID). Overlapping folders and
    repeated IDs are rejected, not deduplicated.
18. `kbcli search` takes several `--dir`. `kbcli ask` and the TUI stay on one
    knowledge base.
19. kbcli does not index source files in this release. The consumer's users
    register SCV's analysis folder as a knowledge base instead.
20. Searches read the published revision. `Update` and `Index` build the
    next revision off to the side, write it to disk, then swap it in. One
    writer per knowledge base. A build replays the updates applied while
    it ran before it publishes.
21. Change detection compares size and modification time first and reads a
    file only when they differ. `Status` reports what changed without
    embedding or writing. An `Update` with nothing to apply writes nothing.

## 17. Owner's answers

Asked as open questions on 2026-11-25. Answered by the owner on 2026-11-27.

1. **Positioning.** The README no longer states "The TUI is the whole
   product." kbcli is one engine with a TUI and a CLI, and hosts import the
   engine. This batch ships as a minor version (§11).
2. **No wire protocol.** There is no `kbcli serve`, and none is planned.
   Hosts import the Go package.
3. **Source files.** A knowledge base is any folder, in principle including
   one that holds only source. That is not supported today: the ingest covers
   document types only, so such a folder indexes nothing. Treating code as
   plain text is possible and is not in this batch, and kbcli does not parse
   source. The consumer takes another road: SCV's analysis folder is its code
   knowledge base, and its agent reads source itself.
4. **CLI.** `kbcli ask` stays as it is: no streaming, no history.

## 18. Deliberately outside this batch

The former "one embedding model shared with the host" item is resolved by
`embed.Descriptor` in `2026-12-07-remote-model-descriptor-spec.md`; it is no
longer outside this batch.

- **Mounted documents**, from the previous draft, are withdrawn. The consumer
  materializes everything into the folder, so the engine no longer needs a
  second source type. Index format v3 therefore adds only the header fields.
- **Source files.** Withdrawn on 2026-11-26. The previous draft had a host
  tool (SCV) emit a span list per repository and the engine cut the listed
  source files along it, embedding the code text. The owner's plan is that the
  consumer's users register SCV's analysis folder as a knowledge base by
  choice, which already holds code blocks and a file index, and that its
  agent reads source with its own tools. If symbol-level retrieval is wanted later, the analysis tool
  writes more documents into that folder. The engine does not open a source
  tree. The research behind the withdrawn design, kept for reference (checked
  against primary sources on 2026-11-25):
  - *Precomputed semantic index.* Code is cut along syntactic structure and
    the chunk itself is embedded, usually alongside keyword retrieval and
    reranking. GitHub Copilot semantic search runs a remote index (details
    not published). Continue's `@codebase` combined embedding retrieval with
    keyword search and reranked 25 results to 5.
  - *No vector index.* The agent searches at run time with grep, glob and
    file reads. Claude Code's author: "Early versions of Claude Code used
    RAG + a local vector db, but we found pretty quickly that agentic search
    generally works better." Cursor's current docs say it "does not store
    embeddings of your codebase for search". Sourcegraph left embeddings
    "for now", citing third-party code exposure, the upkeep of embeddings,
    and vector search above 100,000 repositories; it replaced them with
    indexed search using an adapted BM25 ranking.
  - *Why both were in the withdrawn design.* Sentia's askers are not in an
    editor iterating with grep; they ask in natural language without knowing
    identifier names. That design had the engine embed symbol chunks **and**
    the agent keep its file tools over the real source. The owner chose the
    agent's tools alone for this release.
  - Chunking evidence: cAST (Zhang et al., 2025,
    <https://arxiv.org/abs/2506.15655>) beat line-based chunking by 4.3
    points Recall@5 on RepoEval retrieval and 2.67 points Pass@1 on
    SWE-bench generation. Embedding model evidence: voyage-code-3 reports
    outperforming OpenAI-v3-large by 13.80% on average over 32 code
    retrieval datasets; the default `pro` model is a general text model.
- **Mixed-language corpora.** Measured 2026-11-25 (hit@6, small hand-written
  sets, no LLM): with the `pro` embedder, English questions against a
  Chinese-only corpus find the target 13/15; on the same documents plus 10
  English ones the same profile finds 6/15, below the hash embedder's 10/15
  on that mixed corpus. Same-language chunks fill the top ranks. kbcli
  assumes one corpus language. Language-aware candidate allocation is its own
  spec.
- `kbcli serve`. Not planned (owner, 2026-11-27).

## 19. Owner's rulings, 2026-11-28

The owner answered the implementation plan's ten questions and seven
follow-ups on 2026-11-28. Each ruling below overrides the section it names.
The original text above is left as written; where the two disagree, this
section wins.

1. **Zero hits is not a failure** (§6). An outcome of `refused` is a
   successful return with no evidence under both policies. Only real faults
   return an error code.
2. **The host never passes an embedder to `Search` or `Ask`** (§5, §7). The
   embedder a `.kbvec` was built with is recorded in that file's header, and
   the engine reads it there. The host chooses an embedder only when it
   calls `Index`, through a new `IndexOptions.Embedder` and
   `StatusRequest.Embedder` (`""` is the profile's default). The header names
   the model, while descriptors and credentials arrive only through
   `Options`; no per-call embedder is passed.
3. **Knowledge bases with different embedders may share one search or one
   ask** (§7 "Mismatch is per knowledge base", §13). Each knowledge base is
   searched with its own recorded embedder; the lists are merged by rank and
   one rerank decides the order. `INDEX_INCOMPATIBLE` is returned only for a
   file that cannot be searched at all: a header whose `Dim` disagrees with
   the descriptor its domain names, or a domain this kbcli cannot read. A recorded embedder
   that differs from what the host would index with is reported by `Status`
   as `stale`, with `embedder` or `embed_model` in `StaleFields`. `Update`
   uses the embedder recorded in the file; `Index` uses the one the host
   asks for.
4. **A model deleted by search or ask time is an error** (§5): `MODEL_UNAVAILABLE`. Nothing is downloaded to satisfy a search or an ask. Remote inference is not a download: `Options.AllowDownload` does not gate it. A missing registry entry for a recorded remote domain is `MODEL_UNAVAILABLE` with a reindex hint.
5. **kbcli downloads its own models** (§5 `Options`, §9). Models live under
   `~/.kbcli/model/`: the neural embedder at `model/rembed/<org>--<name>/`,
   the cross-encoder at `model/<name>/`. The engine is given that directory
   as `CacheDir`. Downloading is kbcli's own code, with progress. A question
   never triggers a download: the user picks a profile, kbcli is blocked
   until the model is there.
6. **Zero chunks is a success that writes no file** (§3 anti-goal, §7
   "Empty is not silently empty"). An `Index` that produces zero chunks, for
   any reason, returns success, writes no `.kbvec`, and leaves an existing
   one untouched.
7. **`kbcli ask` and `kbcli reindex` take several `--dir`** (§14, §17
   answer 4). `AskRequest` carries `KBs`; evidence and file paths are written
   `<KB.ID>/<Source>` when several knowledge bases are searched, and the file
   tools resolve that form. Other commands and the TUI keep one directory.
8. **`kbcli search --json` prints one JSON object**, never a bare list, with
   one `result` list in global rank order; each hit names its `dir`. The same
   shape is used for one directory.
9. **The engine keeps no conversation memory** (§5 `MemoryState`, §6
   `memory` stage, §10 `NewWindow`). Memory belongs to the host. The engine
   does embedding, retrieval with its optimizations (including anaphora
   resolution from the `History` the host passes) and evidence. A host
   supplies its own memory text through `AskRequest.Context`.
10. **The TUI status line reads the stage reports** (§14 phase 2). Its tests
    give a report and check what the TUI shows, including long reports.
11. **langchain-golang moves to `v0.14.4` first**, as the first commit of
    phase 0.
12. **Model management is in this release**, outside the phases of §14:
    `kbcli status` shows the profile, each model, whether it is downloaded
    and the download progress (`--json` for an upstream system to render);
    `kbcli model download` downloads what the profile needs. Commands that
    need a model that is missing stop with a hint instead of downloading.

Rulings given by the owner on 2026-11-30, while phase 1 was being
implemented. They bind like the twelve above.

13. **`AskRequest` carries an optional intent model** (§5 `AskRequest`,
    §10). `AskRequest.IntentModel language.ChatModel` is nil for most
    hosts, which means "use `Model`". The intent classifier and the direct
    (smalltalk) answer use it. kbcli's TUI and CLI map `intent_provider`,
    `intent_model`, `intent_api_key` and `intent_base_url` onto it, so a
    configuration with a separate intent provider behaves as it does in
    v0.4.1.
14. **An explicit zero is not the default** (§5 `QueryOptions`,
    `IngestOptions`). Four settings have a legal value of 0 and a non-zero
    default: `hybrid_vector_weight`, `bm25_k1`, `bm25_b` and
    `chunk_overlap`. Their fields are pointers (`*float64`, `*int`): nil
    means the default, and a pointer to 0 means 0. `engine.Float` and
    `engine.Int` build them. Every other field keeps "a zero value means
    the default".
15. **`Close` reports a failed release** (§5 `Close`, the error codes).
    `Engine.Close` returns `*engine.Error{Code: CodeCloseFailed, Cause:
    err}` when a loaded model fails to release, after it has closed the
    rest. `CLOSE_FAILED` is the seventeenth code.

Ruling given by the owner on 2026-12-01 while reviewing the module boundary.
It binds like the rulings above.

16. **The engine is a self-contained nested module** (§1, §5, §9, §11). The root
    `github.com/ProjAnvil/kbcli` module remains the complete kbcli product: the
    CLI import path and the TUI stay unchanged. The engine lives in the same
    checkout as `github.com/ProjAnvil/kbcli/engine`. A pure back-end host imports
    that module and gets no TUI dependency. The engine module must not require
    the root module. Packages the engine needs move into public support packages
    under the engine module; the root keeps thin compatibility wrappers so the
    existing CLI and TUI tests do not change. Model download moves to
    `engine/model`; the root product no longer keeps `internal/modelstore` or
    `internal/rerankmodel`. First-run setup stays host work.
