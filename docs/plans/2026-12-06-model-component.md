# Plan: unified model provisioning component

Spec: `docs/specs/2026-12-06-model-component-spec.md`.
Approved decisions: breaking API change, delete the two root packages.

Execution: one git worktree per phase is optional; every task is RED → GREEN →
commit. Commit messages, comments and changelog in English. No tag or push
without owner action.

Conventions for every task below:

- RED: write the named tests first; run the exact command; confirm they fail
  for the expected reason (undefined symbol or wrong behaviour).
- GREEN: write the minimum code to pass; run the same command; confirm PASS.
- Gate after each phase: `go build ./... && go vet ./...`.
- Final gate: `go test -race -count=1 ./...` in the engine module and in the
  root module.

## Phase 1 — `engine/model` package (no engine API change yet)

Working dir: `engine/`. Module: `github.com/ProjAnvil/kbcli/engine`.

### 1.1 Types and options

Files: create `engine/model/model.go`, `engine/model/model_test.go`.

Interfaces:

```go
type Kind string
const (
    Embedder Kind = "embedder"
    Reranker Kind = "reranker"
)
type Spec struct {
    Kind, Ref, Dir, BundleRoot string
}
type Progress struct {
    Kind, Phase, File       string
    Downloaded, Total       int64
    FilesDone, FilesTotal   int
}
type FetchFunc func(ctx context.Context, spec Spec, progress func(Progress)) error
type Option func(*fetchOptions)
func WithBaseURL(url string) Option
func WithClient(c *http.Client) Option
func DefaultRef(kind Kind) string
```

`DefaultRef(Embedder)` returns `intfloat/multilingual-e5-small`;
`DefaultRef(Reranker)` returns `ms-marco-MiniLM-L-6-v2`; an unknown kind
returns `""`.

RED tests: `TestDefaultRef`, `TestWithBaseURL`, `TestWithClient`.
Verify: `go test ./model/ -run 'TestDefaultRef|TestWithBaseURL|TestWithClient'`.

Commit: `feat: add model kinds and fetch options`.

### 1.2 Embedder layout

Files: create `engine/model/embedder.go`, `engine/model/embedder_test.go`,
`engine/model/pins/model.sha256`, `engine/model/pins.go`,
`engine/model/testdata/` (small model tree).

Copy the file list, `supportedModel`, `tokenizerPlan`, `shardNames`, pin
lookup, temp-file commit and progress throttling from `internal/modelstore`.
No rembed source is copied verbatim; keep the Apache-2.0 attribution comment.

Pin file: byte-for-byte copy of `assets/model.sha256` at
`engine/model/pins/model.sha256`; embed it.

RED tests (adapted from `internal/modelstore/modelstore_test.go`):

```
TestFetchEmbedderDownloadsEveryFile
TestFetchEmbedderSkipsCompleteFiles
TestFetchEmbedderResumeAfterInterruption
TestFetchEmbedderVerifiesPinnedChecksum
TestFetchEmbedderRejectsUnsupportedArchitecture
TestFetchEmbedderRejectsEscapingShardName
TestFetchEmbedderReportsProgress
TestFetchEmbedderCancelled
TestPinsMatchAssets
```

`TestPinsMatchAssets` reads `../../assets/model.sha256` from the engine
module — same checkout, no module dependency.

Verify: `go test ./model/ -run 'TestFetchEmbedder|TestPinsMatchAssets'`.

Commit: `feat: move the embedder downloader into engine/model`.

### 1.3 Reranker layout

Files: create `engine/model/rerank.go`, `engine/model/rerank_test.go`.

Copy the fixed five-file list, exact-size check, local bundle lookup from
`spec.BundleRoot/model/<leaf>`, download with `X-Linked-Size`, and phase
progress. Keep `HF_TOKEN` support.

RED tests (adapted from `internal/rerankmodel/rerankmodel_test.go`):

```
TestFetchRerankerDownloadsFiveFiles
TestFetchRerankerUsesBundle
TestFetchRerankerSkipsCompleteDirectory
TestFetchRerankerRejectsWrongSize
TestFetchRerankerRejectsUnsafeName
TestFetchRerankerReportsPhase
TestFetchRerankerCancelled
TestFetchRerankerVerifiesPinnedChecksum
```

Verify: `go test ./model/ -run 'TestFetchReranker'`.

Commit: `feat: move the reranker downloader into engine/model`.

### 1.4 Completeness check

Files: `engine/model/complete.go`, `engine/model/complete_test.go`.

```go
func Complete(spec Spec) bool
```

Dispatch by `spec.Kind`: embedder layout reads `config.json` and the tokenizer
plan; reranker layout checks five exact sizes. A spec whose `Dir` is empty is
never complete.

RED tests: `TestCompleteEmbedder`, `TestCompleteReranker`,
`TestCompleteRejectsEmptyDir`, `TestCompleteRejectsMixedKind`.

Verify: `go test ./model/ -run TestComplete`.

Commit: `feat: add unified model completeness check`.

### 1.5 Progress state and query

Files: `engine/model/state.go`, `engine/model/state_test.go`.

`State`, `WriteState`, `ReadState`, `Status`, `Report` exactly as in the spec.
`Report` overlays a state file only when `State.Model` equals `Status.Model`
and `State.Kind` equals `Status.Kind`. Percent clamps to 0..100.

RED tests: `TestStateRoundTrip`, `TestStateMissing`, `TestStateAtomic`,
`TestReportOverlay`, `TestReportIgnoresOtherModel`, `TestReportClampsPercent`.

Verify: `go test ./model/ -run 'TestState|TestReport'`.

Commit: `feat: add cross-process model progress query`.

Phase 1 gate: `go test -race ./model/ && go build ./... && go vet ./...`.

## Phase 2 — engine API migration (breaking)

### 2.1 `Options.ModelFetch` signature

Files: `engine/engine.go`, `engine/model.go`, `engine/engine_test.go`.

- Change `Options.ModelFetch` to the kind-aware signature from the spec.
- Add `ModelStateFile` and `ModelBundleRoot`.
- Make `ModelProgress` a type alias to `model.Progress`.
- Add `CodeDownloadFailed = "DOWNLOAD_FAILED"` in `engine/report.go` and its
  description in `engine/i18n/strings_en.go`.
- Update `Options.fetchFor()` and every `embed.LoadOptions.Fetch` adapter:
  build a `model.Spec{Kind: Embedder, ...}` and convert progress back.

RED tests: `TestEngineOptionsModelFetchKindAware`, `TestFetchForAdaptsEmbedder`.

Verify: `go test ./ -run 'TestEngineOptionsModelFetchKindAware|TestFetchForAdaptsEmbedder'`.

Commit: `feat: make the engine fetch seam kind aware`.

### 2.2 `embed.FetchFunc` compatibility

Files: `engine/embed/load.go`, `engine/embed/load_test.go`.

Keep `embed.FetchFunc` as is. The engine adapter in 2.1 is the only bridge.
No test change unless a golden exists.

Verify: `go test ./embed/`.

### 2.3 `ModelSpecs`

Files: `engine/model.go`, `engine/model_test.go`.

```go
func (o Options) ModelSpecs(index IndexOptions, query QueryOptions) []model.Spec
```

- Embedder spec: resolve profile and index options; only when the provider is
  `rembed`. `Ref` = `index.EmbedModel` or `embed.DefaultRembedRef`. `Dir` =
  `o.CacheDir` joined with the cache leaf.
- Reranker spec: only when `query.RerankEnabled`, `query.RerankType ==
  "aikit"` and `query.RerankModelDir == ""`. `Ref` = `query.RerankModel` or
  `model.DefaultRef(Reranker)`. `Dir` = `o.ModelBundleRoot`-independent host
  dir passed in `Spec.Dir`; when the host leaves it empty, `EnsureModels`
  reports `CodeInvalidArgument`.
- Order: embedder first, reranker second. Deterministic.

RED tests: `TestModelSpecsLite`, `TestModelSpecsPro`, `TestModelSpecsAikitReranker`,
`TestModelSpecsExplicitRerankDirExcluded`, `TestModelSpecsOrder`.

Verify: `go test ./ -run TestModelSpecs`.

Commit: `feat: resolve model specs for every stage`.

### 2.4 `EnsureModels`

Files: `engine/model.go`, `engine/model_test.go`.

Replace `EnsureModel` with `EnsureModels`. For each spec: `Complete` skip;
otherwise `AllowDownload` false → `CodeProfileUnsupported`; nil `ModelFetch`
→ built-in `model.Fetch` with `WithClient`; fetch failure → `CodeDownloadFailed`.
Return `[]model.Status` from `model.Report(specs, o.ModelStateFile)`.

RED tests: rewrite `TestEnsureModel*` into:

```
TestEnsureModelsRefusesWithoutAllowDownload
TestEnsureModelsDownloadsBothKinds
TestEnsureModelsUsesBuiltInFetch
TestEnsureModelsSkipsComplete
TestEnsureModelsDownloadFailureCode
TestEnsureModelsNilSpecDir
```

Verify: `go test ./ -run TestEnsureModels`.

Commit: `feat: provision both model kinds in one call`.

### 2.5 `Engine.ModelStatus`

Files: `engine/model.go`, `engine/model_test.go`.

```go
func (e *Engine) ModelStatus(specs []model.Spec) []model.Status
```

No download, no network, no state file write. Reads `e.opts.ModelStateFile`.

RED tests: `TestEngineModelStatusNoDownload`, `TestEngineModelStatusOverlay`,
`TestEngineModelStatusAfterClose`.

Verify: `go test ./ -run TestEngineModelStatus`.

Commit: `feat: expose model status on the engine`.

### 2.6 Stage rules survive

Files: `engine/model_test.go`, `engine/search_test.go`, `engine/query_test.go`.

Existing `TestSearchNeverDownloads`, `TestAskNeverDownloads` must pass with
the new fetch signature. Add `TestRerankerNeverDownloadsOnSearch`.

Verify: `go test ./ -run 'NeverDownloads'`.

Commit: `test: keep the no-download-on-question invariant`.

Phase 2 gate: `go test -race ./...` in the engine module.

## Phase 3 — root product migration (delete old packages)

Working dir: repository root.

### 3.1 Delete `internal/modelstore` and `internal/rerankmodel`

Files: delete both directories, including their tests. Tests already have
equivalents in `engine/model` from Phase 1.

Verify before delete: `go test ./internal/modelstore/ ./internal/rerankmodel/`
in engine-backed root — both should be green, proving parity.

Verify after: `go build ./...`.

Commit: `refactor: remove the root model downloader packages`.

### 3.2 App layer

Files: `internal/app/host.go`, `internal/app/app.go`, `internal/app/model.go`,
`internal/app/download_state_test.go`, `internal/app/models_test.go`.

- `FetchEmbedModel` → `FetchModel` with the unified signature; delegate to
  `engine/model.Fetch` or keep an override hook.
- `ensureRerankModel` removed; `EnsureRerankModel` delegates to
  `engine.EnsureModels` with a reranker spec.
- `DownloadModel` delegates to `engine.EnsureModels`.
- `ModelStatus` delegates to `model.Report`.
- Keep `ModelRoot`, `EmbedCacheDir`, `rerankModelDir`,
  `managedRerankModelFor` paths unchanged.

RED tests: adapt existing app tests to the new seams; keep the boot screen
test provisioning both kinds.

Verify: `go test ./internal/app/`.

Commit: `refactor: route app model provisioning through engine`.

### 3.3 CLI and TUI

Files: `internal/cli/model.go`, `internal/cli/status.go`, `internal/tui/boot.go`
and their tests.

No output shape change. Flags `--embed-model`, `--rerank-model`, `--json`
stay. Adapt types to `model.Status`.

Verify: `go test ./internal/cli/ ./internal/tui/`.

Commit: `refactor: adapt CLI and TUI to the unified model API`.

### 3.4 Spec and docs

Files: `docs/specs/2026-11-25-engine-api-spec.md` (lines ~705, ~1181),
`docs/plans/2026-11-27-engine-api/contract.md`, `CHANGELOG.md`, `README.md`,
`README.zh-CN.md`.

Apply the amendments in the spec. Add an `[Unreleased]` entry for the model
component. English for changelog and contract. Chinese allowed in
`README.zh-CN.md`.

Verify: `go test ./internal/app/ -run TestReadme`.

Commit: `docs: amend the spec for the unified model component`.

Phase 3 gate: `go build ./... && go vet ./... && go test -race -count=1 ./...`
in both modules.

## Final gate

1. `engine/`: `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...`
2. root: `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...`
3. `git status` clean.
4. English commit last if any fixup. No tag, no push.

Report to owner: changed files, new API signatures, migration note for hosts.
