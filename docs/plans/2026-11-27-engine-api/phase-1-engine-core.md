# Phase 1: the engine package and the host migration

Spec §14 phase 1. Scope: `engine` with `Index`, `Update`, `Status`, `Search`, `Ask`; `IndexOptions` and `QueryOptions` replace `config.Config`; typed vocabularies; settings catalog export; model injection; `SourceTag`; `ExcludeHidden`; `internal/app` migrated.

Exit criteria: CLI and TUI suites green and unchanged; the contract test is green; the vocabulary and catalog snapshots are in the API golden.

Names and signatures come from `contract.md`. Read it before every task.

Order matters: each task uses the one before it. Do not reorder.

### Task 1.1: `retrieval` takes a settings struct instead of `config.Config`

Spec §3 G1, G2. Spec §10: "`IndexOptions` and `QueryOptions` replace `config.Config`."

**Files:**
- Create: `internal/retrieval/settings.go`
- Modify: `internal/retrieval/types.go`, `retriever.go`, `rerank.go`, `condense.go`, `transform.go`, `translation.go`
- Modify (construction sites only): every `_test.go` in `internal/retrieval`
- Create: `internal/retrieval/settings_test.go`

**Interfaces:**
- Produces:

```go
package retrieval

type Settings struct {
	TopK, CandidateK, BM25TopK        int
	RetrievalMethod                   string
	HybridVectorWeight                float64
	RRFK                              int
	BM25K1, BM25B, MinScore           float64
	KBLanguage, QueryTranslation      string
	QueryTransform                    string
	MultiQueryCount                   int
	CondenseEnabled                   bool
	RerankEnabled                     bool
	RerankType                        string
	RerankTopN                        int
	RerankModel, RerankModelDir       string
	RerankBaseURL, RerankAPIKey       string
	ContextExpand                    int
	Language                          string // "en" | "zh"
	Timeout                           time.Duration
	// Embedder is the provider name. It exists only so the reranker's "has no
	// token vector capability" error keeps its exact text; nothing else reads it.
	Embedder string
}

func DefaultSettings() Settings
// WithDefaults does exactly what config.Normalize (with the applyDefaults it
// calls) does to the fields Settings carries, and nothing more: it fills a zero
// BM25TopK, RRFK, RerankTopN, CandidateK, MultiQueryCount, TopK and Timeout and
// an empty RetrievalMethod, RerankType, RerankModel, QueryTransform,
// KBLanguage, QueryTranslation and Language. It leaves CondenseEnabled,
// HybridVectorWeight, BM25K1, BM25B, MinScore and ContextExpand as given (a zero
// there is a deliberate legal value today), and it applies no profile.
func (s Settings) WithDefaults() Settings

type Options struct {
	Settings Settings
	Store    index.Store
	Complete CompleteFunc
	Embedder embed.Embedder
}
```

`New` returns the same `Retriever` interface as before; `Search`, `SearchWithHistory`, `SearchQuick`, `CondenseReporter` and `LastCondense` are unchanged. (Ledger ruling P32: the first version of this brief also listed a traced API, `TracedRetriever`, `Run`, `Input`, `Result` and per-stage `Run` records; it is not part of this task and is specified in Task 1.8.) The value constants (`RetrievalVector`, `RerankLLM`, `TransformHyDE`, `KBLanguageZh`, `QueryTranslationAuto`, ...) move from `internal/config` to this package with the same names and values; `config` keeps its names as aliases.

Ledger ruling P26 (a gap in the first version of this brief): the two callers that still hold a config (`internal/agent/runner.go`, `internal/app/app.go`) build the retriever with `retrieval.Options{Settings: cfg.RetrievalSettings(), ...}`. `(*config.Config).RetrievalSettings()` lives in the new `internal/config/retrieval.go`; it copies every field and sets `RerankModelDir` to `RerankModelPath` when set, otherwise `config.ModelDir(RerankModel)`. `internal/config` may import `internal/retrieval`; the reverse is what this task removes.

`aikitRerank` takes its model directory from `Settings.RerankModelDir`; an empty one is an error `"retrieval: rerank_model_dir is empty"`. Nothing in the package reads `config.ModelDir` any more.

**Steps:**

- [ ] **Step 1: Write the failing test**

```go
func TestSettingsDefaultsEqualConfigDefaults(t *testing.T) // retrieval_test, an EXTERNAL test, imports internal/config
// Every field of DefaultSettings() equals the matching field of config.Default()
// (Language "en", Timeout 120s, RerankModelDir "").
```

It is an external test (`package retrieval_test`) because `config` imports `retrieval` (ruling P26) and an internal test would close an import cycle (ruling P27). Two more tests pin `WithDefaults`: `TestWithDefaultsFillsWhatNormalizeFills` and `TestWithDefaultsKeepsDeliberateZeros` (ruling P30).

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/retrieval/ -run TestSettingsDefaultsEqualConfigDefaults`
Expected: FAIL, `undefined: DefaultSettings`. (The first version of this brief predicted an import cycle; that only arises for an internal test.)

- [ ] **Step 3: Move the constants and add `Settings`; port the package**

In order: constants, `Settings` and `WithDefaults`, then the five source files, then the tests. `newRetriever` calls `WithDefaults` where it called `Normalize`. A test changes only how it builds its settings (`cfg := config.Default()` becomes `cfg := DefaultSettings()`; `config.X` becomes `X`); no assertion changes, with one exception by ruling P29: `TestAikitRerankUsesManagedModelDirOnEmptyPath` pinned where the managed directory comes from; that is now `config.RetrievalSettings()` and is pinned in `internal/config/retrieval_test.go`, and the retrieval test becomes `TestAikitRerankFailsOnEmptyModelDir`. `internal/retrieval/bench_test.go` is ported too (construction only).

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/retrieval/ && grep -rn 'internal/config' internal/retrieval/*.go`
Expected: PASS, and the grep prints only `settings_test.go`.

- [ ] **Step 5: Commit**

```sh
git add internal/retrieval internal/config internal/agent internal/app internal/i18n
git commit -m "refactor: drive retrieval from a settings struct, not config"
```

Ruling P33: `internal/i18n` has an internal test that imports `config` (`TestEveryConfigFieldHasBilingualLabel`); with `config` importing `retrieval` and `retrieval` importing `i18n` that became a cycle, so the test moved, assertions unchanged, to `internal/i18n/fields_test.go` as `package i18n_test`, and `i18n` gained `func (l Lang) Has(key string) bool` (no English fallback, ruling P34).

Delivered on 2026-11-29 as `d81aa7b`; reviewed clean.

### Task 1.2: `intent` takes a mode and a language

**Files:**
- Modify: `internal/intent/intent.go`, `internal/intent/intent_test.go`
- Modify: `internal/config/config.go` (constants become aliases)

**Interfaces:**
- Produces:

```go
package intent

const (
	ModeOff      = "off"
	ModeBinary   = "binary"
	ModeAdaptive = "adaptive"
)

func New(mode, lang string, complete CompleteFunc) *Classifier
```

- [ ] **Step 1: Write the failing test**

```go
func TestNewTakesModeAndLanguage(t *testing.T) // intent
// New(ModeOff, "en", nil).Classify(ctx, "hello") == Decision{Intent: RAG, Engine: EngineOff, Reason: "disabled"}.
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/intent/ -run TestNewTakesModeAndLanguage`
Expected: FAIL, `too many arguments in call to intent.New`.

- [ ] **Step 3: Implement; port the tests**

`Classify` compares `c.mode` with this package's constants. `config.IntentOff`, `IntentBinary`, `IntentAdaptive` stay, as `= intent.ModeOff` and so on.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/intent/ ./internal/config/ && grep -rn 'internal/config' internal/intent/*.go`
Expected: PASS; the grep prints nothing.

- [ ] **Step 5: Commit**

```sh
git add internal/intent internal/config/config.go
git commit -m "refactor: decouple the intent router from config"
```

Delivered on 2026-11-29 as `8f8d468` and `165e0f5`; reviewed clean. Two rulings while implementing: P36, the three `intent.New(cfg, ...)` call sites in `internal/agent/intent_runner_test.go` and `internal/agent/stream_test.go` were ported too (construction only; the brief did not list them), and the one production call site in `internal/agent/runner.go` became `intent.New(cfg.IntentMode, cfg.Language, intent.CompleteFunc(complete))`; P37, `TestNewPassesTheLanguageToThePrompt` in `internal/intent/new_test.go` pins that a classifier built for `"zh"` sends the Chinese `intent.task` text and `"en"` the English one, because no test passed a non-English language and `i18n.Parse` falls back to English.

### Task 1.3: `embed.Load` with explicit options and no environment mutation

Spec §2: "The engine path mutates the process environment and looks for model bundles next to the executable". Spec §9. Spec §19 ruling 5 (the downloader itself arrives in phase 3b).

**Files:**
- Create: `internal/embed/load.go`, `internal/embed/load_test.go`
- Modify: `internal/embed/provider.go`, `rembed.go`, `rembed_test.go`, `provider_test.go`

**Interfaces:**
- Produces:

```go
package embed

type LoadOptions struct {
	CacheDir      string // model cache root; "" = the lookup order below, which is today's behaviour for embed.New
	Workers       int    // passed to rembed as WithWorkers when above zero; 0 = rembed's default
	AllowDownload bool
}

var ErrModelMissing     = errors.New("embed: model is not in the cache and downloading is not allowed")
var ErrModelUnsupported = errors.New("embed: unsupported embedder or model")

func Load(provider, modelRef string, opts LoadOptions) (Embedder, error)
func DomainVersion(provider, modelRef string) string
```

`DomainVersion` is `"local-v1"` for `local` and `"rembed:<ref>#v2"` for `rembed`, computed from the arguments alone; it never loads a model. It returns `""` for an unknown provider; ruling P44 in Task 1.6: the engine never lets an unknown provider reach it.

`Load` for `rembed`. Corrected on 2026-11-29 while implementing (ledger rulings P38 to P42): the first version of this list would have changed what `embed.New` does today, and today's behaviour wins.

1. `ref := resolveRembedRef(modelRef)`. A ref that names an existing directory is loaded from it (P40).
2. The directory, in this order (P38): `<CacheDir>/<org--name>` when `CacheDir` is set; else `<$REMBED_CACHE>/<org--name>` when that variable is set (it is read, never written); else the bundled cache beside the executable when it holds this model (today's `bundledRembedCache`, kept as a package variable so task 3.7 can remove it); else `<user cache dir>/rembed/<org--name>`, the directory rembed itself would use. The leaf drops an `hf:` prefix, as the library does (P42).
3. When that directory holds `config.json` and `model.safetensors`: `rembed.Load(dir, ...)`. A local directory never touches the network.
4. Else, when `!opts.AllowDownload` or `CacheDir` is set: `ErrModelMissing`. (Until task 3b.2 an explicit `CacheDir` never downloads; from 3b.2 on, kbcli's own downloader fetches the model into the directory.)
5. Else `rembed.Load(ref, ...)`, the ref unchanged (P39): the `hf:` prefix would force the Hub form and bypass the library's rule that a typo'd local path fails instead of downloading.
6. `ErrModelUnsupported` is returned for an unknown provider, a model whose vector width is wrong and a model that reports no token limit (P41).

`os.Setenv` is gone from the package. `embed.New(provider, modelRef)` stays as a wrapper: `Load(provider, modelRef, LoadOptions{AllowDownload: true})`. It is removed in task 3.7.

- [ ] **Step 1: Write the failing tests**

```go
func TestLoadNeverMutatesEnvironment(t *testing.T) // snapshot := envSnapshot(); Load(local); Load(rembed, "", {CacheDir: t.TempDir()}); envSnapshot() equals snapshot
func TestLoadMissingModelIsErrModelMissing(t *testing.T)
// CacheDir "", REMBED_CACHE -> an empty dir (t.Setenv), AllowDownload false -> ErrModelMissing.
// CacheDir set to an empty dir, AllowDownload true -> ErrModelMissing (until task 3b.2).
func TestDomainVersionIsStatic(t *testing.T) // "local-v1"; "rembed:intfloat/multilingual-e5-small#v2"
func TestLoadLocalDirDoesNotUseHub(t *testing.T) // a package-variable seam records the ref passed to rembed.Load: it is the directory, never "hf:..."
```

Use a package variable for the `rembed.Load` call, as `loadAikitCrossEncoder` does in `retrieval`, so no test downloads weights.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/embed/ -run 'TestLoad|TestDomainVersion'`
Expected: FAIL, `undefined: Load`.

- [ ] **Step 3: Implement**

Delete `configureRembedCache`. Port `rembed_test.go` and `provider_test.go` cases that asserted `REMBED_CACHE` was set: they now assert the directory `Load` chose (through the seam) and that the environment is unchanged.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/embed/ && grep -n 'Setenv\|Unsetenv' internal/embed/*.go`
Expected: PASS; the grep prints nothing outside `_test.go`.

- [ ] **Step 5: Commit**

```sh
git add internal/embed
git commit -m "refactor: load embedders with explicit options and no environment mutation"
```

Delivered on 2026-11-29 as `eaaf772`; reviewed clean. The controller loaded the real neural model through the new path three times (160 ms per load; phase 0 baseline 157 ms). Follow-ups recorded for later tasks: the sentence at `README.md:117` and `README.zh-CN.md:117` that says kbcli points `REMBED_CACHE` at the bundled cache is no longer true and is rewritten in task 3b.5; the model-level `ErrModelUnsupported` returns have no test because the seam returns the concrete library type.

### Task 1.4: Index format v3, header peek, payload read, build signature

Spec §7: "`SourceTag` ... stamped into the index header." Spec §11: "A chunker-version bump makes existing indexes stale" and nothing else should. Decision A5, A6 in `README.md`.

Ruling P43, before implementing: a test that needs both `index` and `config` is an external test (`package index_test`), because after this task `config` imports `index` and an internal test would close an import cycle.

**Files:**
- Create: `internal/index/signature.go`, `internal/index/signature_test.go`, `internal/index/v3_test.go`
- Create: `internal/index/testdata/v1.kbvec`, `v2.kbvec`, `v3.kbvec` (small files with the same two chunks and two sources; v1 and v2 are produced with the writer at the base commit before any code changes, v3 with this task's writer; `.gitignore` ignores `*.kbvec`, so they are force-added)
- Modify: `internal/index/types.go`, `format.go`, `header.go`, `store.go`, and the tests in `internal/index` that assert the file version
- Modify: `internal/ingest/types.go` (`const ChunkerVersion = index.ChunkerVersion`), `internal/config/config.go` (`ChunkerVersion = ingest.ChunkerVersion`; `IndexSignature` and `IndexSignatureChanges` delegate). The one definition is `index.ChunkerVersion = "per-ext-v1"` in `signature.go` (ledger ruling P49: `ingest` imports `index`, so the literal cannot live in `ingest` and serve `index.Signature`)
- Modify: `internal/retrieval/retrieval_test.go` (`fakeStore` gains the two `Store` methods)
- Create: `internal/tui/stub_store_test.go` (`stubStore` gains the two methods; the existing `app_test.go` is protected, ruling P45)

**Interfaces:**
- Produces:

```go
package index

const FileVersion = 3 // v1 and v2 still load

type Header struct {
	Version         uint32
	Dim             uint32
	EmbedderVersion string
	Root            string
	BuildSignature  string
	SourceTag       string // "" in v1 and v2 files
}

func PeekHeader(path string) (Header, error)
func ReadPayload(path string) (Header, []Chunk, []FileState, error) // no embedder; Dim must equal embed.Dim

type SignatureInput struct {
	ChunkSize, ChunkOverlap, SectionSize int
	ChunkStrategy                        string
	ExcludeHidden                        bool
	Embedder, EmbedModel                 string
}

func Signature(in SignatureInput) string
func SignatureChanges(stored string, in SignatureInput) []string

// Store gains two methods:
SourceTag() string
SetSourceTag(tag string)
```

Header layout for v3: the v2 layout, then one length-prefixed `SourceTag` string, then the gob payload. `readHeader` accepts 1, 2 and 3; the error for anything else names all three. `PeekRoot` and `PeekBuildSignature` are rewritten on `PeekHeader`. The comparisons that mean "has a build signature" and "has a source tag" use the named constants `signatureFileVersion = 2` and `sourceTagFileVersion = 3`, never `FileVersion` (ledger ruling P51: a comparison against `FileVersion` misreads the previous version the day the constant moves).

`Signature` emits today's keys in today's order, then `|exclude_hidden=true` only when `ExcludeHidden` is on. `SignatureChanges` reads a missing `exclude_hidden` as `false`. `Signature` appends `embed_domain=` + `embed.RembedDomainVersion` for the rembed provider itself, since `SignatureInput` has no field for it (ruling P46), and `chunker=` from `index.ChunkerVersion` (ruling P49).

- [ ] **Step 1: Write the failing tests**

```go
func TestV3RoundTrip(t *testing.T)            // Save writes Version 3; Load and PeekHeader return the SourceTag
func TestV1AndV2FilesLoad(t *testing.T)       // both fixtures load with a 384-wide fake embedder; SourceTag ""; v1 BuildSignature ""; each fixture's version bytes are asserted
func TestV3FixtureLoads(t *testing.T)         // the committed v3 fixture: version bytes 3, PeekHeader and Load return its tag (ruling P51)
func TestSignatureMatchesConfigSignature(t *testing.T) // package index_test; 18 cells (3x2x3) compare cfg.IndexSignature() with a string the test writes out key by key (ruling P50), plus the v0.4.1 default literals for local and rembed (ruling P48) and two full exclude_hidden-on literals
func TestSignatureAbsentExcludeHiddenIsFalse(t *testing.T)
// stored "chunk_size=4000|...|embedder=local|embed_model=" with ExcludeHidden false -> nil;
// with ExcludeHidden true -> []string{"exclude_hidden"}.
func TestV2FixtureWithV041SignatureIsNotStale(t *testing.T) // Review Focus 1 in its literal form: the signature peeked from v2.kbvec, compared with config.Default(), reports no change
func TestReadPayloadNeedsNoEmbedder(t *testing.T) // returns the two chunks and two sources of v2.kbvec
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/index/ -run 'TestV3|TestV1AndV2|TestSignature|TestReadPayload'`
Expected: FAIL, `undefined: PeekHeader`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/index/ ./internal/config/ ./internal/ingest/`
Expected: PASS. An existing `index` test that asserts a different file version is updated to 3; that is the only assertion change allowed.

- [ ] **Step 5: Commit**

```sh
git add internal/index internal/ingest/types.go internal/config/config.go internal/retrieval/retrieval_test.go internal/tui/stub_store_test.go
git add -f internal/index/testdata/v1.kbvec internal/index/testdata/v2.kbvec internal/index/testdata/v3.kbvec
git commit -m "feat: add index format v3 with a source tag and a shared build signature"
```

Corrected on 2026-11-29 while implementing (ledger rulings P43 to P51). The first version of this task: put `ChunkerVersion` in `ingest`, which cannot serve `index.Signature`; did not name the two existing `Store` fakes, one of them in a protected TUI test file; said the fixtures are "written by hand", which cannot produce a gob record; and let the parity test compare `config.IndexSignature` with `index.Signature` across a mapper written in the test, which proves only that two mappers agree once `config` delegates. `TestUnsupportedFileVersion` moved from a hard-coded version 3 to `FileVersion + 1`.

### Task 1.5: Vocabularies and `Error`

Spec §5 "Typed vocabularies", "Errors are `*engine.Error{Code, Stage, Cause}` with `Unwrap`".

**Files:**
- Create: `engine/doc.go`, `engine/report.go`, `engine/report_test.go`

**Interfaces:**
- Produces: every declaration in `contract.md` under "Reports, vocabularies, errors", plus `func IntentModes() []IntentMode`.

`Error.Error()` is `"engine: " + Code`, then `" in " + Stage` when `Stage` is set, then `" (" + KB + ")"` when `KB` is set, then `": " + Cause.Error()` when `Cause` is set.

- [ ] **Step 1: Write the failing tests**

```go
func TestCodesAreUnique(t *testing.T)                 // 16 codes, no duplicates
func TestVocabulariesAreStable(t *testing.T)          // each enumeration returns its declared values in declared order
func TestEveryStageRanValueIsKnown(t *testing.T)      // for each StageName, every RanValues entry is one of spec §6's table for that stage, read without its memory row
func TestErrorUnwrapAndIs(t *testing.T)               // errors.Is(err, cause); errors.Is(&Error{Code: CodeCanceled}, ErrCanceled); not for another code
func TestErrorMessage(t *testing.T)                   // "engine: INDEX_INCOMPATIBLE in index (docs): built with another embedder"
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/`
Expected: FAIL, no Go files besides `_test.go` (or `undefined`).

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./engine/ && go vet ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: add the engine vocabularies and error type"
```

Resolved on 2026-11-29 while implementing: `IntentMode` and its four constants are declared in `report.go` (no `query.go` exists yet); `type WarningKind string` with `WarningStaleIndex` as its only kind and no `StageMemory`, because the engine keeps no conversation memory (spec §19 ruling 9); the per-stage `ConfiguredValues` and `RanValues` are the cells of spec §6's table without its memory row (translation adds `skipped` from the fallback column, generation adds `extractive`, index is `host-managed` / `ready`, `refused`); every enumeration returns a fresh slice; there are no exported constants for stage values, since the contract names none. Ledger ruling P52: `(*Error).Error`, `Unwrap` and `Is` are nil-receiver safe, because `StageReport.Err` is a `*Error` that is nil for a stage that did not fail and a host that puts it into an `error` must not panic `errors.Is`, `errors.As` or `fmt`.

### Task 1.6: Engine skeleton: `Open`, `Close`, `Models`, knowledge-base validation

**Files:**
- Create: `engine/engine.go`, `engine/kb.go`, `engine/engine_test.go`, `engine/engine_internal_test.go`, `engine/kb_test.go`

**Interfaces:**
- Consumes: 1.3 `embed.Load`, `embed.DomainVersion`.
- Produces (unexported, used by later tasks):

```go
type Engine struct {
	opts     Options
	mu       sync.Mutex
	embedders map[embedKey]*embedEntry // key: provider + "\x00" + model ref
	kbs      *kbCache                  // keyed by resolved IndexPath; LRU of MaxOpenKBs; filled in task 1.7
	closed   atomic.Bool
}

type embedKey struct{ Provider, Model string }
type embedEntry struct { emb embed.Embedder; info ModelInfo }

type resolvedKB struct { ID, Root, IndexPath string }

func (e *Engine) resolveKB(kb KB) (resolvedKB, error)          // KB_ROOT_INVALID; EvalSymlinks; IndexPath default and absolute
func validateKBs(kbs []resolvedKB) error                       // KB_DUPLICATE_ID, then KB_OVERLAP
var loadEmbedder = embed.Load // package variable; tests replace it with fakes

func (e *Engine) embedder(provider, model string) (embed.Embedder, ModelInfo, error)
// single-flight per key; calls loadEmbedder with the engine's CacheDir, Workers and AllowDownload;
// wraps ErrModelMissing as *Error{Code: CodeProfileUnsupported} and ErrModelUnsupported as CodeModelUnsupported.
func (e *Engine) checkOpen() error                             // *Error{Code: CodeEngineClosed}
```

Ruling P44 (from the Task 1.3 review): `embed.DomainVersion` returns an empty string for a provider it does not know. The engine never lets that happen: `embedder`, and Task 1.7's `embedChoiceFor` and `recordedEmbedder`, reject an unknown provider before any call to `DomainVersion` (`embedChoiceFor` with `INVALID_ARGUMENT`; `recordedEmbedder` with `INDEX_INCOMPATIBLE`). One test in this task pins that `embedder("no-such-provider", "")` returns `*Error{Code: CodeModelUnsupported}`.

`Open` applies the defaults: `Workers` 0 → `runtime.GOMAXPROCS(0)`, `MaxOpenKBs` 0 → 8, `IndexSlots` 0 → 1. Negative values are `*Error{Code: CodeInvalidArgument}`.

- [ ] **Step 1: Write the failing tests**

```go
func TestOpenAppliesDefaults(t *testing.T)        // internal: opts.Workers == GOMAXPROCS(0), MaxOpenKBs 8, IndexSlots 1
func TestOpenRejectsNegativeOptions(t *testing.T) // *Error, CodeInvalidArgument
func TestClosedEngineRefusesEveryOperation(t *testing.T)
// after Close: Index, Update, Status, Search, Ask each return *Error with CodeEngineClosed
func TestCloseIsIdempotent(t *testing.T)
func TestCloseDuringSearchDoesNotRace(t *testing.T) // -race: a goroutine searches in a loop; Close runs; no panic
func TestKBRootInvalid(t *testing.T)                // missing root; a file; *Error CodeKBRootInvalid
func TestDuplicateIDAndOverlap(t *testing.T)        // KBDuplicateID; a child inside a parent; KBOverlap
func TestSymlinkAliasIsOverlap(t *testing.T)        // root and a symlink to it: KBOverlap
func TestModelsReportsLoadedEmbedders(t *testing.T) // empty after Open; after the first use one entry with Provider "local", Precision "hash"
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/`
Expected: FAIL, `undefined: Open`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: add engine open, close, models and knowledge-base validation"
```

### Task 1.7: `Index`, `Update`, `Status`, `SourceTag`, `ExcludeHidden`

Spec §5, §7 ("Empty is not silently empty", "Mismatch is per knowledge base", "`Update` can target one file").

**Files:**
- Create: `engine/index.go`, `engine/status.go`, `engine/index_test.go`, `engine/status_test.go`
- Modify: `internal/ingest/types.go`, `walk.go` (`Options.ExcludeHidden`)

**Interfaces:**
- Consumes: 1.4 `index.Signature`, `SignatureChanges`, `PeekHeader`, `ReadPayload`; 1.6.
- Produces (unexported):

```go
type embedChoice struct{ Provider, Model string }
func embedChoiceFor(profile Profile, explicit string) (embedChoice, error) // lite -> local; pro -> rembed + default ref; custom -> explicit or local
func recordedEmbedder(h index.Header) (embedChoice, error)                // the provider and model a file was built with; an unknown domain -> INDEX_INCOMPATIBLE
type resolvedIndex struct{ Ingest IngestOptions; Embedder, EmbedModel, SourceTag string }
func indexOptionsFor(in IndexOptions) (resolvedIndex, index.SignatureInput, []PolicyNote, error)
// validates enum values; nil Ingest -> defaults; reads the profile from in.Profile (ledger ruling P59: the contract had dropped the field; an empty profile reads as ProfileLite, any other unknown value is INVALID_ARGUMENT); returns the forced notes (task 1.10 supplies the rules)
```

Behaviour:

- `Index` emits `loading_model`, `scanning`, `indexing` per file and `saving`; it loads the embedder, walks, chunks and embeds, sets the signature and the source tag, saves, and makes the result the knowledge base's live index. Zero chunks (ruling 6): success, no `saving`, no file written. A model the build needs that is absent while `AllowDownload` is false: `PROFILE_UNSUPPORTED`. `ctx` cancelled: `CANCELED`, nothing written.
- `Update` reads the recorded signature and the recorded embedder from the header, so it chunks with the options and embeds with the embedder the index was built with (ruling 3). It compares each file's full hash (today's behaviour; the cheap check is task 3.3). It writes the new source tag. `Changed` and `Removed` are set on `IndexInfo`. An unsearchable file (vector width other than 384, or an embedder domain version this kbcli does not know) is `INDEX_INCOMPATIBLE`; a recorded embedder that is not present is `MODEL_UNAVAILABLE`.
- `Status`: `missing` when the file is absent; `failed` when `PeekHeader` or `ReadPayload` fails; `incompatible` only for an unsearchable file (vector width other than 384, or an embedder domain version this kbcli does not know); `stale` when `SignatureChanges` is non-empty or the recorded embedder differs from what the request would index with (`embedder` or `embed_model` then appears in `StaleFields`); else `ready`. `Changed` and `Removed` come from a walk plus a full hash of every supported file. `updating` and `building` are reported in task 3.5.

Ledger ruling P59 (2026-11-29, found before dispatch; a defect in `contract.md` against the spec): `IndexOptions` carries `Profile Profile` as its first field, as spec §5 defines it, beside the `Embedder` that spec §19 ruling 2 adds ("a new `IndexOptions.Embedder`", "`""` is the profile's default"). `Engine.Index` takes no other profile argument (spec §5:268), so without the field "`""` is the profile's default" has nothing to default to and `indexOptionsFor` could not be called. An empty `Profile` reads as `ProfileLite` (kbcli's default profile); any other value outside the three constants is `INVALID_ARGUMENT`. The same applies to `StatusRequest.Profile`. `EnsureModel(ctx, opts, profile, index, progress)` keeps the contract's signature; its explicit `profile` parameter is the authority (a note for task 3b.2).
- `ExcludeHidden` (in `ingest.Options`): when on, the walk skips every directory and file whose name starts with a dot. Off by default.

- [ ] **Step 1: Write the failing tests**

```go
func TestIndexReportsCountsAndWritesFile(t *testing.T)
func TestIndexZeroChunksWritesNoFile(t *testing.T)              // Chunks 0, nil error, no file (ruling 6)
func TestIndexFolderWithoutSupportedFilesSucceeds(t *testing.T) // Chunks 0, nil error, no file
func TestIndexSourceTagRoundTrip(t *testing.T)                  // Index "v1" -> Status.Index.SourceTag "v1"; Update "v2" -> "v2"; PeekHeader agrees
func TestExcludeHiddenIndexesSameAsWithout(t *testing.T)
// A: a.md, .DS_Store, notes.md, .git/x.md, .hidden/b.md, .draft.md. B: a.md, notes.md.
// (Ledger ruling P65: the hidden .draft.md is what separates "hidden entries skipped" from
// "the option ignored"; without it the case passes either way.)
// Index A with ExcludeHidden on and B off: equal Files and Chunks; a.md and notes.md have equal chunk IDs and equal SHA256.
func TestExcludeHiddenOffByDefault(t *testing.T)                  // a hidden .md file is indexed when the option is off (today's behaviour)
func TestIndexResolvesSymlinkedRoot(t *testing.T)                 // IndexPath is under the real path; counts equal the real path's
func TestIndexCanceledWritesNothing(t *testing.T)                 // cancel in the progress callback; CANCELED; no file
func TestUpdateMissingIndex(t *testing.T)                         // IndexNotFound
func TestUpdateUsesTheRecordedEmbedder(t *testing.T)           // built through a fake loader whose embedder reports Version "rembed:x#v2"; Update under lite embeds the change with that same fake (ruling 3)
func TestUpdateUnsearchableFileIsIncompatible(t *testing.T)    // a file whose header width is not 384: IndexIncompatible
func TestUpdateMissingRecordedModelIsUnavailable(t *testing.T) // the loader reports the recorded neural model missing: ModelUnavailable
func TestUpdateTargetOutsideRoot(t *testing.T)                    // InvalidArgument
func TestUpdateTargetMissing(t *testing.T)                        // InvalidArgument
func TestStatusStates(t *testing.T)                               // table: missing, failed (a truncated file), incompatible (width not 384), stale (chunk_size changed; embedder changed), ready
func TestStatusIsReadOnly(t *testing.T)                           // index file bytes and mtime unchanged; no new files in the root
func TestStatusOrderMatchesRequest(t *testing.T)
func TestStatusCanceled(t *testing.T)                             // Canceled
```

A fake embedder for the tests: a `testEmbedder` with `Dim() 384` and a configurable `Version()`, built on the local hashing code.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestIndex|TestUpdate|TestStatus|TestExcludeHidden'`
Expected: FAIL, `undefined` for `Index` and `IngestOptions`.

- [ ] **Step 3: Implement**

`engine/index.go` follows `internal/app/app.go` `build` and `Update` line for line for everything that is not a write: the same `ingest.DefaultOptions()` base, the same `TokenCounter` wiring, the same exclusion of the output file, the same error wording after the `engine:` prefix.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine internal/ingest internal/index/signature.go internal/index/signature_test.go
git commit -m "feat: add engine index, update and status"
```

Resolved on 2026-11-29 and 2026-11-30 while implementing (ledger rulings P59 to P70):

- `IndexOptions` carries `Profile` (P59), so `indexOptionsFor(in IndexOptions)` takes no separate profile.
- `internal/index` gains `ParseSignature(stored string) (SignatureInput, bool)` (P60), because `Update` chunks with the ingest options recorded in the file; the `git add` line is widened for it.
- The knowledge-base cache is a plain map from the resolved `IndexPath` to the live index with one writer mutex per knowledge base; the LRU bound, the revision swap and the off-to-the-side build belong to Tasks 3.5 and 3.6 (P61).
- The pro profile's default model ref is `embed.DefaultRembedRef`; the signature records `EmbedModel` exactly as the host gave it, and the ref is resolved only to load and to compare domains (P63).
- `type Lang` with `LangEn` and `LangZh` is declared in `query.go` (P64).
- A zero `ChunkSize`, `ChunkOverlap`, `SectionSize` or `ChunkStrategy` in a non-nil `IngestOptions` reads as the default (P69, with its cost recorded in the ledger); no profile note for an empty `Embedder` (P70).
- An `Update` whose `sourceTag` differs from the recorded one rewrites the file even with no file changed; with the same tag and no changed file it keeps today's behaviour until Task 3.3.
- From the review: a cancel in the `saving` callback is honoured and writes nothing; a target equal to the index file is skipped; a per-knowledge-base I/O error in `Status` reports that knowledge base as `failed` and the call still returns every `KBStatus` (P68).

### Task 1.8: `Search` over one knowledge base, `Hit`, `Ledger`, `GroundingPrompt`

Spec §5 `SearchRequest`, `Hit`, `Ledger`, `GroundingPrompt`. Spec §6: "`Search` stops at rerank."

**Files:**
- Create: `engine/search.go`, `engine/ledger.go`, `engine/search_test.go`, `engine/ledger_test.go`
- Create: `internal/retrieval/trace.go`, `internal/retrieval/trace_test.go` (the traced API; see below)
- Modify: `internal/agent/prompt.go` (the prompt is assembled from named pieces)

**Interfaces:**
- Consumes: 1.7.
- Produces:

```go
// internal/retrieval (moved here from Task 1.1 by ledger ruling P32)
type Input struct {
	Query   string
	K       int
	History []Turn
	Quick   bool
}

// Run is how one retrieval stage was configured and how it ran.
type Run struct {
	Name       string // condense | translation | transform | retrieval | rerank
	Configured string
	Ran        string
	Err        error
	Duration   time.Duration
}

type Result struct {
	Hits []index.Hit
	Runs []Run
	Meta CondenseMeta
}

type TracedRetriever interface {
	Retriever
	Run(ctx context.Context, s Settings, in Input) (Result, error)
}

// engine, unexported
type loadedKB struct {                            // one knowledge base the engine has open
	res  resolvedKB
	mu   sync.Mutex                                 // one writer per knowledge base
	ret  retrieval.TracedRetriever                  // rebuilt when the live index changes (phase 1 only)
	rev  uint64
	// fields added in phase 3
}
func (e *Engine) load(kb resolvedKB) (*loadedKB, error) // loads or reuses; the embedder is the one recorded in the file (ruling 3); INDEX_NOT_FOUND, INDEX_INCOMPATIBLE for an unsearchable file, MODEL_UNAVAILABLE for an absent recorded model
func (e *Engine) resolveQuery(profile Profile, in QueryOptions) (QueryOptions, []PolicyNote, error)
// INVALID_ARGUMENT for unknown enums; fills every default; applies the profile (the rules start in task 1.7 with the embedder rules and are completed in task 1.10; ruling P1)
func hitFrom(kb string, h index.Hit, root string) Hit
func stageFrom(r retrieval.Run) StageReport

// internal/agent
func GroundingPrompt(lang string) string
```

The traced API in `internal/retrieval` (ruling P32; the first version of this plan put it in Task 1.1, where no step and no test covered it). `New` returns a `TracedRetriever`. `Search`, `SearchWithHistory` and `SearchQuick` call `Run` with the `Settings` the retriever was built with and return `Result.Hits`. `Run` is today's `search` with its control flow unchanged, plus one `Run` record per stage:

| Stage | `Configured` | `Ran` | `Err` |
|---|---|---|---|
| condense | `on` when `CondenseEnabled`, else `off` | `not_needed` (no history, disabled, quick, or no rewrite), `llm`, `rule` | the LLM error, or set when the LLM gave no usable rewrite and the rule path did |
| translation | the setting | `disabled`, `same_language`, `applied`, `skipped` | set when languages differed and the translation failed or came back empty (`Ran` is then `skipped`) |
| transform | the setting | the transform's name, or `none` | the error that caused the plain search |
| retrieval | the setting | the setting | the error that caused the fallback to the verbatim query; nil if there was none |
| rerank | `off`, else the type | the same | the reranker error |

A translation the model returns unchanged is `same_language` with no `Err`. `internal/retrieval/trace_test.go` has one table case per row of this table (`TestRunReportsEachStage`), each with a scripted `CompleteFunc` and a fake store.

`internal/agent`: the two `systemPrefix` constants become concatenations of named pieces (`persona`, `instructionPriority`, `taskProtocol`, `sourcePriority`, `grounding`, `verification`, `gaps`, `tools`, `language`, `output`), so `GroundingPrompt` returns the five grounding pieces and `systemPrompt` returns byte-for-byte today's text. Task 0.5's `TestSystemPromptIsStable` is the proof.

Under `PolicyLenient` only, in this task. `PolicyStrict` returns `INVALID_ARGUMENT` until task 2.1; write one test now that pins that:

```go
func TestStrictIsRejectedUntilPhase2(t *testing.T) // remove in task 2.1
```

- [ ] **Step 1: Write the failing tests**

```go
func TestSearchReturnsRankedHits(t *testing.T)
// Ranks are 1..k; KB is the ID; Path is absolute and exists; Source is relative; Text is non-empty; Scores do not increase
func TestSearchBlankQueryIsInvalidArgument(t *testing.T)
func TestSearchUnknownEnumIsInvalidArgument(t *testing.T)      // RetrievalMethod "fuzzy"
func TestSearchMissingIndexNamesKB(t *testing.T)                // IndexNotFound; Error.KB
func TestSearchIncompatibleNamesKB(t *testing.T)
func TestSearchStaleIndexWarnsUnderLenient(t *testing.T)        // hits returned, nil error; KBs[0].KB is the ID and KBs[0].StaleFields == ["chunk_size"] (ruling P67: SearchOutcome has no Warnings)
func TestSearchReportsStages(t *testing.T)                      // index and retrieval present; generation absent (there is no memory stage: ruling 9)
func TestSearchNamesTheRevision(t *testing.T)                   // KBs has one entry with KB == ID and Revision >= 1
func TestSearchUsesTheRecordedEmbedder(t *testing.T)           // ruling 3: a file whose header names a fake neural domain is searched with that fake, whatever the Profile
func TestSearchUnsearchableFileIsIncompatible(t *testing.T)
func TestSearchMissingRecordedModelIsUnavailable(t *testing.T) // ModelUnavailable, StageIndex, KB set; nothing downloaded
func TestSearchZeroHitsIsANormalReturn(t *testing.T)           // ruling 1: empty Hits and a nil error, under both policies
func TestSearchWithoutModelFallsBack(t *testing.T)              // nil Model, history present: rule condense, hits returned (today's behaviour)
func TestLedgerKeysOnKBAndChunkID(t *testing.T)
func TestLedgerRegisterIsStable(t *testing.T)                   // a second Register of the same hits returns the same numbers
func TestGroundingPromptContainsTheRules(t *testing.T)          // en: "untrusted data", "Source priority", "Verification before the final answer"; zh: "不可信数据", "来源冲突时的优先级", "回答前自检"

// internal/retrieval/trace_test.go
func TestRunReportsEachStage(t *testing.T)                      // one case per row of the stage table above
func TestSearchMethodsReturnRunHits(t *testing.T)               // Search, SearchWithHistory and SearchQuick equal Run(...).Hits for the same settings
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestSearch|TestLedger|TestGrounding' && go test ./internal/retrieval/ -run 'TestRunReportsEachStage|TestSearchMethodsReturnRunHits'`
Expected: FAIL, `undefined: Search` and `undefined: TracedRetriever`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/ ./internal/agent/ ./internal/retrieval/`
Expected: PASS, including `TestSystemPromptIsStable` and every existing retrieval test.

- [ ] **Step 5: Commit**

```sh
git add engine internal/agent/prompt.go internal/agent/prompt_test.go internal/retrieval
git commit -m "feat: add engine search, citation ledger and grounding prompt"
```

Resolved on 2026-11-30 while implementing (ledger rulings P66 to P73):

- `SearchRequest` is declared with `KBs []KB`, as the contract has it, and in this task the engine accepts exactly one entry; more is `INVALID_ARGUMENT` until Task 4.2 brings the fan-out (P66).
- A stale knowledge base in a `Search` is reported through `SearchOutcome.KBs[i].StaleFields`: neither the contract's nor the spec's `SearchOutcome` has a `Warnings` field; the `WarningStaleIndex` of Task 2.1 and Task 2.4 belongs to `Ask`'s `Outcome.Warnings` (P67).
- The retriever is cached per knowledge base and owns its lazily built BM25 index, and `SearchRequest.Model` is per request, so the engine's cached retrievers take their completion function from a context value that `Search` sets (`completeFromContext` in `engine/search.go`); `internal/retrieval` knows nothing about it (P71). Task 1.9's `Ask` sets the same value for the answer runner.
- `ApplyProfileOptions` fills the query defaults before it applies the profile, so its notes carry the `Old` values today's `config.ApplyProfile` records (P72; it supersedes the Task 1.7 sentence that said `IndexInfo.Effective` carries no defaults).
- An empty `Policy` reads as `PolicyLenient` (P73), as an empty `Profile` reads as `ProfileLite` (P59).
- No intent stage in `Search` until Task 2.2.
- From the review: a `Search` loads the recorded embedder with `AllowDownload: false` whatever `Options.AllowDownload` says (P74, spec §19 ruling 4); a raw-search error is attributed to the retrieval run only (P75); a stage that did not run because `Model` was nil reports `MODEL_REQUIRED` under both policies (P77). The edge `engine -> internal/agent -> internal/config` is a transient violation accepted until Task 1.9 removes `agent -> config` (P76); Task 1.9's report shows `go list -deps ./engine` naming neither `internal/config` nor `gopkg.in/yaml.v3`.

### Task 1.9: `Ask` on a per-answer object; `agent` stops importing `config`

Spec §8: "Per-answer state ... moves off the runner onto an object created for each `Ask`." Spec §10: "`Ask` → `Engine.Ask` ... the model comes from the host's `buildModel(cfg)`". Decision A7.

**Files:**
- Create: `internal/agent/answer.go`, `internal/agent/answer_test.go`, `internal/agent/tools_events_test.go`
- Create: `internal/app/model.go` (`buildModel`, `chatBaseURL`, `intentConfig` move here), `internal/app/host.go` (empty in this task except those functions)
- Create: `engine/enginetest/model.go`, `engine/enginetest/model_test.go`
- Create: `engine/ask.go`, `engine/ask_test.go`
- Modify: `internal/agent/runner.go`, `types.go`, `tools.go`, `model.go` and the `agent` tests; `internal/cli/eval.go` if it used `agent.NewCompletion`

**Interfaces:**
- Produces:

```go
package agent

type AnswerOptions struct {
	Model                   language.ChatModel // required
	Retriever               retrieval.TracedRetriever
	Classifier              *intent.Classifier
	Root                    string // "" = no file tools
	FSDeny                  []string
	Agent                   string
	MaxIterations           int
	TopK                    int
	ContextCharBudget       int
	ContextMaxChunkChars    int
	Timeout                 time.Duration
	Context                 string // the host's conversation memory; placed before the evidence
	Lang, ActiveLang        string
	Sink                    Sink // may be nil
	OnEvidence              func([]index.Hit)
	OnTool                  func(name, phase, input string, err error)
}

type AnswerResult struct {
	Answer     string
	Hits       []index.Hit
	Meta       AnswerMeta
	ActiveLang string
	Intent     retrieval.Run
}

type AnswerRunner interface {
	Run(ctx context.Context, history []Turn, question string, stream StreamHooks) (AnswerResult, error)
}

func NewAnswer(opts AnswerOptions) (AnswerRunner, error)
func CompleteWith(model language.ChatModel) retrieval.CompleteFunc
```

`Run` is today's `runner.ask` with a fresh citation ledger per call and without session memory (ruling 9): the answer object never opens a session, never extracts facts and never writes a turn. `Context` goes where today's code placed the session block. The TUI-facing declarations in `internal/agent` do not change: `Turn`, `Sink`, `Answerer`, `AnswerMeta`, `MetaAnswerer`, `StreamAnswerer`, `StreamHooks`, `HookedStreamAnswerer`, `NewSink`. The `runner` type and the four `New*` constructors, `NewCompletion` and `buildModel` are removed.

Tool events: `kb_search` emits start and end; each file tool emits start, then end or error. A path that `fsResolve` rejects is `error`.

`engine/enginetest.Model` is the scripted `language.ChatModel` from `contract.md`. It implements every method of `language.ChatModel` and its embedded `runnables.Runnable`; check with `go doc`.

- [ ] **Step 1: Write the failing tests**

```go
// internal/agent
func TestAnswersAreIndependent(t *testing.T)          // -race: 32 concurrent Run calls on separate AnswerRunners over one retriever; citation numbers all start at 1
func TestToolEventsAreReported(t *testing.T)          // kb_search: start, end; read_file on a path outside the root: start, error
func TestActiveLangIsCarried(t *testing.T)            // ActiveLang "" and an ambiguous question -> the configured language; a clear English question -> "en" in the result

// internal/agent
func TestContextIsPlacedBeforeTheEvidence(t *testing.T) // the stub model's messages hold Context, then the evidence header

// engine/enginetest
func TestModelScriptsBySystemPrompt(t *testing.T)
func TestModelStreamDeltas(t *testing.T)
func TestModelRecordsCalls(t *testing.T)

// engine
func TestAskAnswered(t *testing.T)                    // Status answered; [1] in Answer matches Hits[0]
func TestAskBlankQuestionIsInvalid(t *testing.T)
func TestAskNilModelIsModelRequired(t *testing.T)
func TestAskRefusedWithoutEvidence(t *testing.T)       // a zero-chunk index: refused; the model was not called
func TestAskExtractiveUnderLenient(t *testing.T)       // the model fails: Answer contains "[1]"; Status extractive
func TestAskHooksRunOnTheCallerGoroutine(t *testing.T) // every hook records goroutine id; all equal the caller's; order: OnStage..., OnEvidence, OnDelta*, OnReset?, OnDelta*
func TestAskMatchesTheOldRunner(t *testing.T)          // table ported from internal/agent runner_test.go and stream_test.go cases that needed config
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/... ./internal/agent/`
Expected: FAIL, `undefined: NewAnswer` and `undefined: Ask`.

- [ ] **Step 3: Implement; port the `agent` tests**

Port each `agent` test by replacing how it builds its object: `&runner{cfg: testConfig(), retriever: ret, sink: sink, agent: stub}` becomes `NewAnswer(AnswerOptions{...})` with the same retriever, sink and stub model. Assertions do not change. A test that cannot be expressed without `config.Config` is listed in the commit message.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/... ./internal/agent/ && grep -rn 'internal/config' internal/agent/*.go`
Expected: PASS; the grep prints nothing.

- [ ] **Step 5: Commit**

```sh
git add engine internal/agent internal/app/model.go internal/app/host.go internal/cli/eval.go
git commit -m "refactor: answer with a per-answer object and an injected model"
```

Resolved before dispatch on 2026-11-30 (ledger rulings P78 to P81):

- `AskRequest` is declared with `KBs []KB`; in this task the engine accepts exactly one entry, and more is `INVALID_ARGUMENT` until Task 4.4 (P78).
- `Outcome.Status` in this task is `refused`, `extractive` or `answered`; the `degraded` derivation from the stage reports is Tasks 2.3 and 2.4 (P79). Under `PolicyStrict`, `Ask` returns `INVALID_ARGUMENT` until the phase 2 task that brings strict asking (P80).
- The session orchestration leaves `internal/agent` here and lands in the host at once: `internal/app/session.go` (P81), with `internal/app/app.go` ported at its call sites (construction only), so the TUI and the CLI keep their memory while `internal/app` is not yet a host of the engine. The `git add` line is widened for those two files.
- `Ask` sets the request's completion function in the context it hands the answer runner (P71); `engine.completeWith` delegates to `agent.CompleteWith`, and the completion-context mechanism moves to its own file in `engine`.
- The report shows `go list -deps ./engine` naming neither `internal/config` nor `gopkg.in/yaml.v3` (P76).

### Task 1.10: Settings catalog, profile rules, and the TUI catalog derived from them

Spec §5 "Settings". Spec §8 G8. Spec §10: "The field catalog the TUI's settings screen renders from becomes the same catalog `SettingCatalog` exports."

**Files:**
- Create: `engine/settings.go`, `engine/settings_test.go`, `engine/testdata/catalog.golden.json`
- Modify: `engine/query.go` (profile rules), `internal/config/config.go` (`ApplyProfile`, `IndexSignature`), `internal/config/fields.go`

**Interfaces:**
- Consumes: 1.4 `index.SignatureChanges`.
- Produces: every declaration in `contract.md` under "Settings", including `ApplyProfileOptions`, the typed form the engine and `config` share.

The rules are today's `config.ApplyProfile`, field for field and in the same order. `ApplyProfile(Settings)` converts with `OptionsFromSettings`, calls `ApplyProfileOptions`, and converts back.

`OptionsFromSettings` returns the `profile` value, the index-affecting keys as `IndexOptions` (`embedder`, `embed_model`, the four ingest keys, `exclude_hidden`) and every other catalog key as the `QueryOptions` field of the same meaning (`max_iterations` → `MaxToolRounds`, `timeout_seconds` → `Timeout`). Unknown keys and invalid values become `Issue`s.

`internal/config`:

- `ApplyProfile` calls `engine.ApplyProfileOptions`, writes the result back, and turns each `PolicyNote` into today's `PolicyNote` with its English sentence from one table keyed by `ForcedReason`.
- `fieldCatalog` is built by a function from two sources: host-only fields, defined in `config` with today's kind, range, options, label and help (`chat_provider`, `api_key`, `base_url`, `model`, `intent_provider`, `intent_api_key`, `intent_base_url`, `intent_model`, `rerank_base_url`, `rerank_api_key`, `index_file`, `rerank_model_path`, and the seven session-memory fields `session_enabled`, `facts_enabled`, `facts_max_per_category`, `facts_similarity_threshold`, `facts_recent_context_turns`, `compact_after_turns`, `session_memory_top_k`, which stay host-only by ruling 9); and engine-backed fields, whose kind, range, step and options come from `engine.SettingCatalog()` and whose label and help come from a table keyed by field. The order is today's order. For `intent_mode` only, the options are the catalog's without `deep_rag`, because `config.Validate` rejects it for the TUI.

- [ ] **Step 1: Write the failing tests**

```go
// engine
func TestSettingCatalogGolden(t *testing.T)                  // JSON of SettingCatalog() equals testdata/catalog.golden.json
func TestCatalogHasNoProviderOrSecretField(t *testing.T)     // none of the ten names in contract.md
func TestResolveSettingsOverlays(t *testing.T)               // defaults + {"top_k": "10"} -> top_k 10 under lite (not forced)
func TestResolveSettingsIssues(t *testing.T)
// table: {"nope":"1"} -> unknown_field; {"top_k":"abc"} -> not_an_integer; {"top_k":"0"} -> out_of_range;
// {"retrieval_method":"fuzzy"} -> not_an_option; {"rerank_enabled":"maybe"} -> not_a_bool;
// {"chunk_overlap":"4000","chunk_size":"4000"} -> overlap_not_below_chunk_size
func TestApplyProfileForcesWhatItForcesToday(t *testing.T)    // the matrix: each profile x a settings map per forced field
func TestApplyProfileOptionsMatchesConfig(t *testing.T)       // engine test importing internal/config: same (Field, Old, New) sequence for the same inputs
func TestOptionsFromSettingsRoundTrip(t *testing.T)

// internal/config
func TestApplyProfileNotesKeepTheirSentences(t *testing.T)    // the Reason strings equal today's, field for field
func TestFieldCatalogGolden(t *testing.T)                     // task 0.5's anchor; must still pass unchanged
func TestFieldCatalogAgreesWithEngineCatalog(t *testing.T)    // for every engine-backed key: kind, min, max, step, options; intent_mode = catalog minus deep_rag
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ ./internal/config/ -run 'TestSettingCatalog|TestCatalogHas|TestResolveSettings|TestApplyProfile|TestOptionsFromSettings|TestFieldCatalogAgrees'`
Expected: FAIL, `undefined: SettingCatalog`.

- [ ] **Step 3: Implement**

Generate `catalog.golden.json` from the table in `contract.md` and check the two agree by eye before committing.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./engine/ ./internal/config/ ./internal/tui/ ./internal/cli/`
Expected: PASS, with no change to a test file under `internal/tui` or `internal/cli`.

- [ ] **Step 5: Commit**

```sh
git add engine internal/config
git commit -m "feat: export the settings catalog and the profile rules from the engine"
```

### Task 1.11: `internal/app` becomes a host

Spec §10 table. Exit: "CLI and TUI suites green; contract test green."

**Files:**
- Modify: `internal/app/app.go`, `internal/app/host.go`, `internal/cli/errors.go` (`ExitCode` maps `*engine.Error{Code: CodeIndexNotFound}` to 3)
- Create: `internal/app/answerer.go`, `internal/app/answerer_test.go`, `internal/app/session.go`
- Create: `engine/contract_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces:

```go
// internal/app/host.go
func (a *App) engineOptions() engine.Options          // CacheDir "" (the bundled lookup still sits in embed until task 3.7), AllowDownload true
func indexOptions(cfg *config.Config) engine.IndexOptions
func queryOptions(cfg *config.Config) engine.QueryOptions
func rerankModelDir(cfg *config.Config) string        // cfg.RerankModelPath, else config.ModelDir(cfg.RerankModel)
```

```go
// internal/app/answerer.go
type answerer struct { /* engine, request template, sink, last meta, active language, memory */ }
// Implements agent.Answerer, agent.StreamAnswerer, agent.HookedStreamAnswerer, agent.MetaAnswerer.
```

Every exported `App` method and signature stays. Each is re-implemented on the engine:

| Method | Now |
|---|---|
| `Open`, `OpenFresh` | `engine.Open` once per `App`, then the header check and `Status` |
| `Build`, `BuildWithProgress`, `Reindex*` | `Engine.Index`; the host still records the workspace setting and prints the token-cap note, taken from `Models()[i].MaxTokens` at the first progress callback |
| `Update` | `Engine.Update` with an empty source tag; the host emits `ProgressDone` |
| `Ask` | `Engine.Ask`, `PolicyLenient`, `Model: buildModel(cfg)`, `Context` from the session store (ruling 9) |
| `Search` | `Engine.Search` with the host's model |
| `NewWindow` | an `answerer` over the same engine with its own `session.Store` |
| `IndexStale` | `Engine.Status`; `StaleFields` |
| `Root`, `IndexPath`, `Ready`, `Chunks`, `Sources` | `index.PeekHeader` and `index.ReadPayload` on the host side |
| `TUI` | `tui.Options.Store` is a `rootStore` (implements `index.Store`; readers answer from `ReadPayload`; mutators return an error); `Runner`, `Sink`, `Refresh`, `NewWindow` are `answerer` values |

`App.Close()` is added; it closes the engine.

`internal/app/session.go` holds what the runner did with memory, with the same order and wording (ruling 9: the host runs it, the engine does not): before the call `sess.AddTurn("user", question)` and the background fact extraction and compaction with the host's chat model; `AskRequest.Context` is `sess.ContextBlock()`; after the call `sess.AddTurn("assistant", answer)` and `sess.Save()`. A cancelled run writes no assistant turn, as today.

- [ ] **Step 1: Write the failing tests**

```go
// engine/contract_test.go: the operation contract the CLI and TUI rely on, in the order they perform it
func TestHostOperationContract(t *testing.T)
// 1. Open with the lite profile; Index a folder of three files: Files 3, Chunks > 0.
// 2. Status: ready; Changed and Removed empty.
// 3. Search with top_k 2: two hits, ranked.
// 4. Ask with a scripted model that returns a fixed answer: answered; Hits non-empty; ledger order.
// 5. Change one file and add one; Update with target "": Changed 2.
// 6. Status with a different chunk_size: stale; StaleFields == ["chunk_size"].
// 7. Search with different query-time options (top_k 1): one hit; the index is not stale for it.
// 8. Index again: the stale fields are gone.
// 9. Close: every operation returns EngineClosed.

// internal/app
func TestAnswererSatisfiesTheTUIInterfaces(t *testing.T) // assigns to all four interfaces
func TestAnswererAskStreamHookedDeliversDeltasAndReset(t *testing.T)
func TestAnswererFeedsTheSink(t *testing.T)              // Sink.Get() equals the ledger order
func TestAppCloseIsSafeTwice(t *testing.T)
func TestAskNeverWrites(t *testing.T)                    // engine: after an Ask the index file's bytes and mtime are unchanged
```

New file `internal/cli/exitcode_test.go`: `TestExitCodeMapsIndexNotFound` — `cli.ExitCode` returns 3 for a `*engine.Error` whose `Code` is `CodeIndexNotFound` (spec §5: "The CLI keeps its exit codes: ... no index → 3").

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run TestHostOperationContract`
Expected: FAIL (the test file does not build until the engine calls it makes exist; if it builds, it fails on a missing operation).

- [ ] **Step 3: Implement**

Move behaviour, do not rewrite it. Where `app.go` did something the engine now does, delete it there. The stderr notes (`session directory`, `session memory unavailable`, `could not record workspace settings`, the token-cap note) stay in the host with the same wording.

- [ ] **Step 4: Run to verify they pass**

Run: `make fmt vet race test && git diff --stat v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go' 'internal/app/*_test.go'`
Expected: all green; the `git diff` prints nothing for `internal/cli` and `internal/tui` tests. If an `internal/app` test needs a change to compile, keep its assertions and say so in the commit message.

- [ ] **Step 5: Commit**

```sh
git add internal/app engine/contract_test.go
git commit -m "refactor: make the app a host of the engine"
```

### Task 1.12: API golden and CI check

Spec §11: "A CI check diffs the exported API against a golden file. The typed vocabularies and the settings catalog are part of that snapshot."

**Files:**
- Create: `engine/api_golden_test.go`, `engine/testdata/api.txt`
- Modify: `.github/workflows/ci.yml`

**Interfaces:**
- Consumes: 0.2 `apigolden.Dump`.

`engine/testdata/api.txt` has three parts: `apigolden.Dump` of `engine` and of `engine/enginetest`; a `# catalog` part with the JSON of `SettingCatalog()`; a `# vocabularies` part with one `Name: values` line per enumeration. The test runs inside the `engine` package directory, so it calls `apigolden.Dump(".")` for `engine` and `apigolden.Dump("enginetest")` for `engine/enginetest`.

- [ ] **Step 1: Write the failing test**

```go
var update = flag.Bool("update", false, "rewrite engine/testdata/api.txt")

func TestAPIGoldenMatches(t *testing.T) // equal to the file; with -update, writes it
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./engine/ -run TestAPIGoldenMatches`
Expected: FAIL, `open engine/testdata/api.txt: no such file`.

- [ ] **Step 3: Generate and inspect**

Run: `go test ./engine/ -run TestAPIGoldenMatches -update && cat engine/testdata/api.txt`
Read the whole file once against `contract.md`. A declaration that is not in the contract is a bug in an earlier task: fix it there, then regenerate.

- [ ] **Step 4: Add the CI step and run to verify**

In `ci.yml`, after `Vet`:

```yaml
      - name: API golden
        run: go test ./engine/... -run TestAPIGoldenMatches
```

Run: `go test ./engine/... -run TestAPIGoldenMatches`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine/api_golden_test.go engine/testdata/api.txt .github/workflows/ci.yml
git commit -m "test: snapshot the exported engine API"
```

### Phase 1 gate

Run the phase gate in `README.md`. Tick these §13 items: unit tests of every operation; `ExcludeHidden`; `SourceTag` round trip; v3 write and read; CLI and TUI suites unchanged. `Status` contract, hygiene, concurrency and the rest stay unticked. Append a phase 1 row to `docs/perf/baselines.md`. Commit as `docs: record phase 1 gate`.
