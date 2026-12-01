# Phase 3b: model management

Spec §19 rulings 5 and 12. Scope: kbcli downloads its own models into `~/.kbcli/model/` with progress; `kbcli status` shows the profile, each model, whether it is downloaded and the download progress; `kbcli model download` downloads what the profile needs; commands stop downloading on demand; the TUI provisions on its boot screen.

Exit criteria: all the tests below green; no command downloads a model because a question was asked; `kbcli status --json` is one JSON object an upstream system can render.

This phase sits after phase 3 because it needs the host migration (phase 1), the hygiene rules (3.7) and the `CacheDir` plumbing. Decision A12 in `README.md`.

Facts the tasks rely on, checked on 2026-11-28:

- Today's folder is `~/.kbcli/model/` (singular); only the cross-encoder lives there, at `~/.kbcli/model/<name>/` (`config.ModelDir`). The offline archive puts the embedder at `model/rembed/<org>--<name>/` and the cross-encoder at `model/<name>/`.
- rembed gives no progress callback and its hub package is internal, so kbcli needs its own downloader. The file-list rules below follow rembed's `internal/hub/hub.go` (Apache-2.0); kbcli is MIT, so the port carries a notice.
- `assets/model.sha256` pins every file of both default models.
- The TUI already has a boot screen with a progress bar for a missing cross-encoder (`tui.Options.EnsureModel`), and `internal/tui/boot_test.go` covers it. That test does not change.

### Task 3b.1: `internal/modelstore`: the downloader

**Files:**
- Create: `internal/modelstore/modelstore.go`, `internal/modelstore/pins.go`, `internal/modelstore/pins/model.sha256` (a byte-for-byte copy of `assets/model.sha256`, embedded), `internal/modelstore/state.go`
- Create: `internal/modelstore/modelstore_test.go`, `internal/modelstore/state_test.go`
- Create: `internal/modelstore/testdata/` (a small model directory served by an `httptest.Server` in the tests)

**Interfaces:**
- Produces:

```go
package modelstore

type Progress struct {
	File                  string
	Downloaded, Total     int64
	FilesDone, FilesTotal int
}

var ErrUnsupportedModel = errors.New("modelstore: model architecture is not supported")

// Fetch downloads the files of one Hugging Face sentence-transformers model
// into dir. A file that is already complete is skipped. Each file lands
// through a temp file and a rename, so an interrupted fetch never leaves a
// file that looks complete.
func Fetch(ctx context.Context, modelID, dir string, progress func(Progress)) error

// Complete reports whether dir holds every file the model needs.
func Complete(dir string) bool

// Option configures Fetch. WithBaseURL points it at another host; tests use it.
type Option func(*fetchOptions)
func WithBaseURL(url string) Option

// State is the progress of one download, for `kbcli status` in another process.
type State struct {
	Model      string    `json:"model"`
	State      string    `json:"state"` // "downloading" | "incomplete"
	Downloaded int64     `json:"downloaded"`
	Total      int64     `json:"total"`
	File       string    `json:"file"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func WriteState(path string, s State) error // atomic
func ReadState(path string) (State, error)  // os.ErrNotExist when there is none
```

The file list, in fetch order (each rule names its source in `hub.go`):

1. `config.json`. Read `model_type`; it must be one of `bert`, `distilbert`, `modernbert`, `qwen3`, `gemma3_text`, `gemma3`, `roberta`, `xlm-roberta`, `mpnet`, else `ErrUnsupportedModel`.
2. `tokenizer_config.json`. Read `tokenizer_class`.
3. The tokenizer files: `xlm-roberta`, or a class beginning `XLMRobertaTokenizer` → `sentencepiece.bpe.model`. `roberta` → `sentencepiece.bpe.model` (a 404 is fine), then `vocab.json` and `merges.txt`. `modernbert`, `qwen3`, `gemma3_text`, `gemma3` → `tokenizer.json`. Anything else → `sentencepiece.bpe.model` (a 404 is fine), else `vocab.txt`.
4. `1_Pooling/config.json` and `modules.json`.
5. `gemma3_text` and `gemma3` only: `2_Dense/config.json`, `2_Dense/model.safetensors`, `3_Dense/config.json`, `3_Dense/model.safetensors`.
6. The weights: `model.safetensors`; on a 404, `model.safetensors.index.json` and every shard it names. A shard name must be a plain file name.

Integrity: a file with a pin in the embedded `model.sha256` (key `<org>/<name>/<file>` for the cross-encoder, `rembed/<org>--<name>/<file>` for the embedder) is verified against it before the rename. Any other file is verified against the sha256 in the redirect's `X-Linked-Etag` when the host sends one, as rembed does.

`Fetch` calls `progress` on the caller's goroutine, never concurrently, at least once per file and at least every 256 KiB.

- [ ] **Step 1: Write the failing tests**

```go
func TestFetchDownloadsEveryFileOfAnXLMRobertaModel(t *testing.T) // the six e5 files, in order; Complete(dir) is true afterwards
func TestFetchSkipsCompleteFiles(t *testing.T)                    // a second Fetch makes no request for a file already present
func TestFetchResumeAfterInterruption(t *testing.T)               // the server fails midway: no file under its final name is partial; a second Fetch completes the model
func TestFetchVerifiesPinnedChecksum(t *testing.T)                // a pinned file served with other bytes: an error naming the file; nothing renamed
func TestFetchRejectsAnUnsupportedArchitecture(t *testing.T)     // model_type "llama": ErrUnsupportedModel, after config.json only
func TestFetchRejectsAShardNameThatEscapes(t *testing.T)          // "../x" in the index: an error
func TestFetchReportsProgress(t *testing.T)                      // FilesTotal 6; Downloaded reaches Total for each file; monotonic
func TestFetchCancelled(t *testing.T)                            // ctx cancelled mid-file: no partial file under a final name
func TestPinsMatchAssets(t *testing.T)                           // the embedded copy equals assets/model.sha256
func TestStateRoundTrip(t *testing.T)                            // WriteState then ReadState; ReadState of a missing file is os.ErrNotExist
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/modelstore/`
Expected: FAIL, the package has no tests to run against code (or `undefined: Fetch`).

- [ ] **Step 3: Implement**

Standard library only (`net/http`, `crypto/sha256`, `encoding/json`). The file header names the rembed source and its Apache-2.0 licence.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/modelstore/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/modelstore
git commit -m "feat: add the model downloader"
```

### Task 3b.2: `embed.Load` downloads into `CacheDir`; `engine.EnsureModel`

Spec §19 rulings 4 and 5: a missing model is never downloaded to satisfy a search or an ask; it is downloaded on request, into kbcli's own directory.

**Files:**
- Modify: `engine/embed/load.go`, `engine/embed/load_test.go` (post-split paths; the pre-split `internal/embed` names in this task are stale)
- Create: `engine/model.go`, `engine/model_test.go`
- Modify: `engine/engine.go`, `engine/index.go`, `engine/search.go`, `engine/ask.go`, `engine/status.go`
- Modify: `engine/testdata/api.txt` (regenerated)

**Interfaces:**
- Produces:

```go
// embed. Load gains a context and a progress callback; the downloader is
// injected because this module cannot import the root modelstore.
func Load(ctx context.Context, provider, modelRef string, opts LoadOptions, progress func(embed.Progress)) (Embedder, error)

// engine, as in contract.md
type ModelProgress struct {
	File                  string
	Downloaded, Total     int64
	FilesDone, FilesTotal int
}

func EnsureModel(ctx context.Context, opts Options, profile Profile, index IndexOptions, progress func(ModelProgress)) (ModelInfo, error)
```

`embed.Load` for `rembed`, step 4 of task 1.3: when the model is missing and `opts.AllowDownload` is true, `modelstore.Fetch(ctx, ref, dir, progress)` runs first, then `rembed.Load(dir, ...)`. The Hub form of `rembed.Load` is never called again. Because the self-contained engine module must not depend on the root product (spec §19 ruling 16), the downloader is injected: `engine.Options.ModelFetch` and `embed.LoadOptions.Fetch` carry the host's fetch function. See ruling P92.

The engine passes `AllowDownload: false` to the loader on every `Search`, `Ask`, `Update` and `Status`, whatever `Options.AllowDownload` says, and `Options.AllowDownload` on `Index`. So a long-lived engine opened with downloads allowed still never downloads because a question was asked.

`EnsureModel` resolves the embedder with `embedChoiceFor(profile, index.Embedder)` and its model ref (`index.EmbedModel`, else the default). `local` loads and returns. `rembed` loads through `embed.Load` with `opts` and the given context; a missing model with `AllowDownload` false is `*Error{Code: CodeProfileUnsupported}`. On success it closes the embedder again (this call provisions; the engine loads on use) and returns the `ModelInfo`.

- [ ] **Step 1: Write the failing tests**

```go
// internal/embed
func TestLoadDownloadsIntoCacheDir(t *testing.T)        // an empty CacheDir, AllowDownload true, a test hub: the files land under <CacheDir>/<org--name> and the model is loaded from there
func TestLoadNeverCallsTheHubForm(t *testing.T)         // the seam records every ref passed to rembed.Load: each is a directory

// engine
func TestEnsureModelRefusesWithoutAllowDownload(t *testing.T) // ProfileUnsupported
func TestEnsureModelDownloadsWhenAllowed(t *testing.T)        // a test hub through a package-variable base URL; progress callback saw FilesTotal 6
func TestEnsureModelSkipsACompleteModel(t *testing.T)
func TestSearchNeverDownloads(t *testing.T)                   // engine opened with AllowDownload true; a knowledge base whose recorded model is absent: ModelUnavailable; the hub saw no request
func TestAskNeverDownloads(t *testing.T)
func TestIndexDownloadsWhenAllowed(t *testing.T)
func TestIndexDoesNotDownloadWhenRefused(t *testing.T)        // ProfileUnsupported
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/embed/ ./engine/ -run 'TestLoadDownloadsIntoCacheDir|TestLoadNeverCallsTheHubForm|TestEnsureModel|TestSearchNeverDownloads|TestAskNeverDownloads|TestIndexDownloads|TestIndexDoesNotDownload'`
Expected: FAIL, `undefined: EnsureModel` (and `Load` has the wrong signature).

- [ ] **Step 3: Implement; port the callers of `embed.Load`**

- [ ] **Step 4: Run to verify they pass, then regenerate the golden**

Run: `go test -race ./internal/embed/ ./engine/... && go test ./engine/ -run TestAPIGoldenMatches -update`
Expected: PASS; `git diff engine/testdata/api.txt` shows `ModelProgress` and `EnsureModel` added and nothing else.

- [ ] **Step 5: Commit**

```sh
git add internal/embed engine
git commit -m "feat: provision models on request and never on a question"
```

### Task 3b.3: The hosts use `~/.kbcli/model/`; commands stop downloading on demand; the TUI provisions on boot

Spec §19 ruling 5: "A question never triggers a download: the user picks a profile, kbcli is blocked until the model is there." Ruling 12: "Commands that need a model that is missing stop with a hint instead of downloading."

**Files:**
- Modify: `internal/app/host.go`, `internal/app/app.go`, `internal/cli/index.go`, `internal/cli/search.go`, `internal/cli/ask.go`, `internal/cli/errors.go`
- No change needed to `internal/embed/rembed.go` or the executable-directory lookup: that pre-split path is stale. Phase 3 already moved the lookup to `internal/app/bundledCacheDir()` and deleted it from `engine/embed`. The `internal/embed/load_test.go` name is stale too (post-split: `engine/embed/load_test.go`).
- Test: `internal/app/models_test.go`, `internal/cli/missing_model_test.go` (new files)

**Interfaces:**
- Produces:

```go
// internal/app
func ModelRoot() string            // <config dir>/model, i.e. ~/.kbcli/model
func EmbedCacheDir() string        // the bundled rembed cache beside the executable when it is complete (today's rule), else ModelRoot() + "/rembed"
func (a *App) engineOptions() engine.Options // CacheDir: EmbedCacheDir(), AllowDownload: true, Workers 0
func (a *App) NeedsEmbedModel() bool
func (a *App) EnsureEmbedModel(ctx context.Context, onProgress func(tui.ModelProgress)) (bool, error)

// internal/cli
const errModelMissingHint = "run 'kbcli model download'"
```

- `App.TUI()`: `ensureModel` provisions the embedder first and then the cross-encoder, on the existing boot screen.
- `kbcli index`, `reindex`, `update`, `search`, `ask`: when the engine reports `PROFILE_UNSUPPORTED` or `MODEL_UNAVAILABLE`, the command fails with `model <ref> is not downloaded; run 'kbcli model download'` and exit code 2 (`ExitError`), before any work is done. The spinner line `first use may download weights` is removed.

- [ ] **Step 1: Write the failing tests**

```go
// internal/app
func TestEngineOptionsUseTheModelDir(t *testing.T)       // CacheDir == ModelRoot() + "/rembed" when nothing is bundled
func TestBundledCacheDirBesideTheExecutable(t *testing.T) // the cases the embed tests had: complete bundle -> used; partial -> not used
func TestNeedsEmbedModel(t *testing.T)                   // lite: false; pro with no model: true; pro with a complete fake model dir: false
func TestEnsureEmbedModelDownloads(t *testing.T)         // a test hub: the files land under ~/.kbcli/model/rembed (HOME in a temp dir)
func TestTUIBootProvisionsBothModels(t *testing.T)       // the embedder, then the cross-encoder, each once

// internal/cli
func TestIndexWithoutTheModelExitsTwo(t *testing.T)      // output names the model and the hint; the hub saw no request
func TestSearchAndAskWithoutTheModelExitTwo(t *testing.T)
func TestUpdateWithoutTheModelExitsTwo(t *testing.T)
func TestNoCommandSaysItMayDownload(t *testing.T)        // the string "first use may download weights" is gone from every command's output
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/app/ ./internal/cli/ -run 'TestEngineOptionsUse|TestBundledCacheDir|TestNeedsEmbedModel|TestEnsureEmbedModel|TestTUIBootProvisions|TestIndexWithoutTheModel|TestSearchAndAskWithout|TestUpdateWithoutTheModel|TestNoCommandSays'`
Expected: FAIL, `undefined: ModelRoot`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `make fmt vet race test && git diff --stat v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go'`
Expected: green; only `internal/cli/missing_model_test.go` appears as added. The two golden *fixtures* `internal/cli/testdata/golden/index.golden` and `reindex.golden` lose the stale spinner suffix; no `*_test.go` file changes. If an existing test under `internal/cli` or `internal/tui` asserts the old lazy download, stop and report which one.

- [ ] **Step 5: Commit**

```sh
git add internal/app internal/cli internal/embed
git commit -m "feat: keep models under ~/.kbcli/model and stop downloading on demand"
```

### Task 3b.4: `kbcli status` and `kbcli model download`

Spec §19 ruling 12.

**Files:**
- Create: `internal/cli/status.go`, `internal/cli/status_test.go`, `internal/cli/model.go`, `internal/cli/model_test.go`
- Modify: `internal/cli/root.go`
- Modify: `internal/app/host.go`: `func (a *App) ModelStatus(cfg *config.Config) ([]ModelStatus, error)`, `func (a *App) DownloadModel(ctx context.Context, cfg *config.Config, kind, ref string, onProgress func(ModelProgress)) error`

**Interfaces:**
- Produces:

```go
// internal/app
type ModelStatus struct {
	Kind        string // "embedder" | "reranker"
	Model       string
	Dir         string
	State       string // "installed" | "missing" | "downloading" | "incomplete"
	Downloaded  int64  // while downloading
	Total       int64
	File        string
	Percent     int    // while downloading; 0..100
}
```

`kbcli status` (no `--dir` needed; honours `--dir` for the knowledge-base block):

```
config:   /Users/me/.kbcli/config.yaml
profile:  pro
chat:     openai gpt-4o-mini at https://api.openai.com/v1 (api key: set)
embedder: intfloat/multilingual-e5-small  installed       ~/.kbcli/model/rembed/intfloat--multilingual-e5-small
reranker: local_maxsim (shares the embedder)
knowledge base: /abs/dir  ready
```

A model that is missing shows `missing`; one being downloaded by another process shows `downloading 42% (190.4 MB / 450.0 MB) model.safetensors`, read from `~/.kbcli/model/download-state.json`; an interrupted one shows `incomplete`.

`kbcli status --json` prints one object:

```json
{
  "config": "/Users/me/.kbcli/config.yaml",
  "profile": "pro",
  "chat": { "provider": "openai", "base_url": "https://api.openai.com/v1", "model": "gpt-4o-mini", "api_key": "set" },
  "models": [
    { "kind": "embedder", "model": "intfloat/multilingual-e5-small",
      "dir": "/Users/me/.kbcli/model/rembed/intfloat--multilingual-e5-small",
      "state": "downloading", "downloaded": 199229440, "total": 471000000,
      "file": "model.safetensors", "percent": 42 }
  ],
  "knowledge_base": { "dir": "/abs/dir", "state": "ready", "stale_fields": [] }
}
```

`api_key` is `set` or `empty`; the key itself is never printed.

`kbcli model download [--embed-model <ref>] [--rerank-model <name>] [--json]`: with no flag it downloads every model the current profile needs that is missing. It writes the state file on every progress update (throttled to one write per 200 ms), prints one progress line per update to stderr (`model.safetensors  190.4 MB / 450.0 MB  42%`), removes the state file on success, marks it `incomplete` on failure, and exits 0 on success. `--json` prints the final `ModelStatus` list to stdout.

- [ ] **Step 1: Write the failing tests**

```go
func TestStatusText(t *testing.T)                       // lite, nothing downloaded, HOME in a temp dir
func TestStatusJSON(t *testing.T)                       // decodes into one object with config, profile, chat, models, knowledge_base
func TestStatusShowsDownloadProgress(t *testing.T)      // a state file written as another process would: "downloading 42%" in text, percent 42 in JSON
func TestStatusNeverPrintsTheAPIKey(t *testing.T)
func TestModelDownloadFetchesTheMissingModel(t *testing.T) // a test hub; afterwards Complete(dir); exit 0
func TestModelDownloadNothingToDo(t *testing.T)         // "already installed"; exit 0; no request
func TestModelDownloadWritesTheStateFile(t *testing.T)  // during the download the file exists with state "downloading"; after success it is gone
func TestModelDownloadFailureMarksIncomplete(t *testing.T) // the hub fails: non-zero exit; state file says "incomplete"; no partial final file
func TestModelDownloadProgressLines(t *testing.T)       // at least one stderr line per file
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/cli/ -run 'TestStatus|TestModelDownload'`
Expected: FAIL, `unknown command "status"`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/cli/ ./internal/app/ && git diff --stat v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go'`
Expected: PASS; only new test files appear.

- [ ] **Step 5: Commit**

```sh
git add internal/cli internal/app
git commit -m "feat: add kbcli status and kbcli model download"
```

### Task 3b.5: The READMEs describe model management

**Files:**
- Modify: `README.md`, `README.zh-CN.md`
- Test: `internal/app/readme_models_test.go` (new file)

Both READMEs get a "Models" section in the first half of the document, after the quick start: where models live (`~/.kbcli/model/`), what `kbcli status` shows (with the four states and `--json`), how `kbcli model download` works, and that no command downloads a model because a question was asked. Every sentence that says a model is downloaded on first use is rewritten to name `kbcli model download`. So is the sentence at `README.md:117` and `README.zh-CN.md:117` that says kbcli auto-detects a bundled rembed cache and "points `REMBED_CACHE` at it": kbcli no longer writes that variable; it passes the bundled directory to the loader explicitly (Task 1.3). In "The tree cross-compiles" keep the README's own three targets; do not rewrite the rest. Add one sentence to the dependencies notes: the model downloader follows the file layout of rembed's hub package (Apache-2.0).

- [ ] **Step 1: Write the failing test**

```go
func TestReadmeDescribesModelManagement(t *testing.T)
// both READMEs contain "kbcli model download" and "kbcli status";
// neither contains "downloads the multilingual embedding model once" nor "first use may download weights"
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/app/ -run TestReadmeDescribesModelManagement`
Expected: FAIL, the commands are not mentioned.

- [ ] **Step 3: Edit both READMEs**

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/app/ -run TestReadme`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add README.md README.zh-CN.md internal/app/readme_models_test.go
git commit -m "docs: describe kbcli status and kbcli model download"
```

### Phase 3b gate

Run the phase gate in `README.md`. Record in `docs/perf/baselines.md`: `Model load` for the neural embedder from `~/.kbcli/model/rembed/` (cold and warm), and the `pro` rows re-run from that directory. Commit as `docs: record phase 3b gate`.
