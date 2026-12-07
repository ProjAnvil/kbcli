# Unified model provisioning component

Status: proposed. Supersedes the host-side rulings in
`2026-11-25-engine-api-spec.md` (§ "host work" lines) and the `ModelFetch`
contract in `2026-11-27-engine-api/contract.md`.

## Problem

Two independent downloaders exist:

- `internal/modelstore` downloads sentence-transformer embedders. It reads
  `model_type` from `config.json`, builds a dynamic file list, verifies pinned
  SHA-256 digests, and reports progress per file.
- `internal/rerankmodel` downloads the aikit cross-encoder. It uses a fixed
  five-file list, verifies exact byte sizes, prefers an offline bundle beside
  the executable, and reports progress with a phase string.

Only the embedder downloader crosses into the engine module, as an injected
`Options.ModelFetch`. The reranker downloader stays in the root product. A
backend host that imports only `github.com/ProjAnvil/kbcli/engine` therefore
cannot provision the cross-encoder at all. The two APIs also disagree on
progress shape, completeness checks and integrity checks.

## Decision

Move both downloaders into one component inside the engine module. Keep the
question-time download ban. Expose one kind-aware API for specification,
provisioning and progress query. The root product keeps thin adapters so the
CLI and TUI behaviour does not change.

This is a breaking change to the engine API. Target release: `v0.6.0`.

`model.Spec` is a pure download specification. It deliberately carries no
runtime capability: dimension, endpoint and credentials belong to
`embed.Descriptor` (see `2026-12-07-remote-model-descriptor-spec.md`).
Invariants 1 and 5 below stay in force.

### Invariants (not negotiable)

1. A question never downloads. `Search`, `Ask`, `Update` and `Status` pass
   `AllowDownload = false` whatever the engine was opened with. This keeps
   spec §19 ruling 4.
2. The engine module must not require the root product module. All download
   code, pin data and integrity checks live under `engine/`.
3. Downloads are atomic. An interrupted fetch never leaves a file under its
   final name. A pinned file is verified before rename.
4. No process environment is written. Bundle roots and cache roots are passed
   as values.
5. Checksums and file layouts stay identical to today's. No `.kbcli` index is
   invalidated by this change.

## New package: `engine/model`

Import path: `github.com/ProjAnvil/kbcli/engine/model`. Standard library only.

```go
type Kind string
const (
    Embedder Kind = "embedder"
    Reranker Kind = "reranker"
)

// Spec names one model and where it lands.
type Spec struct {
    Kind       Kind
    Ref        string // "hf:org/name" or a cross-encoder name
    Dir        string // destination directory
    BundleRoot string // optional offline source root; "" = none
}

// Progress is one checkpoint. Phase is checking, downloading, copying or done.
// Downloaded and Total are cumulative across files for the reranker layout
// and per file for the embedder layout; FilesDone/FilesTotal are always set.
type Progress struct {
    Kind                  Kind
    Phase                 string
    File                  string
    Downloaded, Total     int64
    FilesDone, FilesTotal int
}

type FetchFunc func(ctx context.Context, spec Spec, progress func(Progress)) error

// Fetch provisions one model. It skips complete directories, copies from a
// bundle when one is complete, then falls back to the Hub.
func Fetch(ctx context.Context, spec Spec, progress func(Progress), opts ...Option) error

// Complete reports whether dir holds every file the spec's kind needs.
func Complete(spec Spec) bool

// DefaultRef returns the built-in reference of a kind.
func DefaultRef(kind Kind) string
```

Options: `WithBaseURL(string)` and `WithClient(*http.Client)` for tests.

### Layouts

`Fetch` dispatches on `spec.Kind`:

- `Embedder`: the current `modelstore` file list. Read `config.json`, accept
  only the nine supported `model_type` values, read `tokenizer_config.json`,
  select the tokenizer files, then `1_Pooling/config.json`, `modules.json`,
  optional Dense modules, and `model.safetensors` or its shards.
- `Reranker`: the current fixed five files at their exact sizes.

Both layouts call progress on the caller's goroutine, at least once per file
and at least every 256 KiB. Both commit through a temp file and rename.

### Integrity

Pins move to `engine/model/pins/model.sha256`, a byte-for-byte copy of
`assets/model.sha256`. The file is embedded. Key forms stay as today:
`<org>/<name>/<file>` for cross-encoders and
`rembed/<org>--<name>/<file>` for embedders. Unpinned files use the
`X-Linked-Etag` digest when the host sends one. The reranker layout keeps its
exact-size check in addition to the pin check.

`assets/model.sha256` stays as the release artifact. A root-side test compares
it with the engine copy so the two cannot drift.

### Progress query

```go
type State struct {
    Kind       Kind      `json:"kind"`
    Model      string    `json:"model"`
    State      string    `json:"state"` // "downloading" | "incomplete"
    Downloaded int64     `json:"downloaded"`
    Total      int64     `json:"total"`
    File       string    `json:"file"`
    UpdatedAt  time.Time `json:"updated_at"`
}

func WriteState(path string, s State) error // atomic
func ReadState(path string) (State, error)  // os.ErrNotExist when absent

type Status struct {
    Kind       Kind   `json:"kind"`
    Model      string `json:"model"`
    Dir        string `json:"dir"`
    State      string `json:"state"` // installed | missing | downloading | incomplete
    Downloaded int64  `json:"downloaded"`
    Total      int64  `json:"total"`
    File       string `json:"file"`
    Percent    int    `json:"percent"`
}

// Report computes the state of each spec, overlaying a state file written by
// another process. It never touches the network.
func Report(specs []Spec, stateFile string) ([]Status, error)
```

The host owns the state file path. The engine does not resolve `~/.kbcli`.

## Engine API changes

`engine/model.go` keeps `ModelProgress` as a type alias to `model.Progress` so
existing callers keep compiling where possible.

`Options` changes:

```go
type Options struct {
    CacheDir      string
    Workers       int
    MaxOpenKBs    int
    IndexSlots    int
    AllowDownload bool

    // ModelFetch overrides the built-in downloader for both kinds.
    // nil means engine/model.Fetch is used when AllowDownload is true.
    ModelFetch func(ctx context.Context, spec model.Spec, progress func(model.Progress)) error

    // ModelStateFile is the progress file ReadState/Report read. "" disables
    // cross-process progress query.
    ModelStateFile string

    // ModelBundleRoot is the root of bundled offline models. "" = none.
    ModelBundleRoot string
}
```

This replaces the old `ModelFetch` signature. Hosts must migrate. The old
root-side `FetchEmbedModel` and `ensureRerankModel` remain as test hooks. Both
delegate to `engine/model`; no download logic stays in those hooks.

New engine functions:

```go
// ModelSpecs resolves every model a set of stages needs. The embedder spec
// comes from the profile and index options; the reranker spec is present only
// when aikit reranking is selected without an explicit model directory.
func (o Options) ModelSpecs(index IndexOptions, query QueryOptions) []model.Spec

// EnsureModels provisions the given specs without loading them into memory.
// A spec is skipped when its directory is complete. A missing spec with
// AllowDownload false is CodeProfileUnsupported.
func EnsureModels(ctx context.Context, opts Options, specs []model.Spec, progress func(model.Progress)) ([]model.Status, error)

// ModelStatus reports the state of the engine's current specs without
// downloading anything.
func (e *Engine) ModelStatus(specs []model.Spec) []model.Status
```

`EnsureModel` is removed. `EnsureModels` replaces it.

Reranker specs always resolve to `Dir = ModelBundleRoot`-relative or a host
directory passed in `Spec.Dir`. The engine never resolves `config.ModelDir`.

### Stage rules

- `Index` and `Update`: may fetch the embedder when `AllowDownload` is true.
- `Search`, `Ask` and `Status`: never fetch either kind. The aikit cross-encoder
  is loaded from `RerankModelDir` only; a missing directory makes rerank fail
  open, as today.
- `EnsureModels`: the only entry point that provisions both kinds. Hosts call
  it on a question or on explicit request, never during startup.

The root host passes the executable directory as `ModelBundleRoot`. A full
offline archive bundles both model trees there. The host resolves a complete
bundled tree directly, for either kind, without a copy, a user selection, or
regard for the active profile. The profile still decides whether a model is
needed at all. The `pro` profile rules stay unchanged.
- The TUI checks models after a settings save. The focused model field shows
  the known download size first. `Save and download` starts provisioning.
  Progress stays visible in settings and chat, and question submission stays
  blocked until the download ends. Startup never downloads, so the user can
  change settings to avoid a download. A question with a model still missing
  retries provisioning as a fallback. A failure drops the held question and
  reports the error without a degraded answer. `esc` opens settings.

Add `CodeDownloadFailed = "DOWNLOAD_FAILED"` for a fetch that starts but fails.
A missing model with downloads refused keeps `CodeProfileUnsupported`.

## Root product migration

- `internal/modelstore` and `internal/rerankmodel` become thin compatibility
  wrappers over `engine/model`, or are deleted once their tests move. Their
  public types alias `model.Progress`, `model.State` and `model.FetchFunc`.
- `app.FetchModel` is the unified downloader seam. `FetchEmbedModel` and
  `ensureRerankModel` stay as internal test hooks and delegate to `engine/model`.
- `app.DownloadModel` delegates to `engine.EnsureModels`.
- `app.ModelStatus` delegates to `model.Report`.
- `app.EmbedCacheDir`, `rerankModelDir` and `managedRerankModelFor` keep their
  paths unchanged. Model directories do not move.
- `kbcli status` and `kbcli model download` keep their flags and output shape.
- README and `README.zh-CN.md` need no model-path changes; add one sentence on
  the engine-level API for hosts.

## Spec amendments

Update `docs/specs/2026-11-25-engine-api-spec.md`:

- Line ~705: replace "the rerank-model download stays host-side" with the
  unified engine component.
- Line ~1181: replace "internal/rerankmodel stays in the root product" with
  "the root keeps a thin compatibility wrapper over engine/model".

Update `docs/plans/2026-11-27-engine-api/contract.md`: replace the `Options`
and model provisioning block with the signatures above. Keep the historical phase
plans unchanged; add a note pointing to this document.

## Test plan

RED first for every task.

1. `engine/model`: both layouts, pins match assets, complete checks, checksum
   failure, exact-size failure, unsafe names, cancellation, bundle copy,
   state round trip, Report overlay.
2. `engine`: `ModelSpecs` for each stage, `EnsureModels` for both kinds,
   `AllowDownload` false, `ModelFetch` override, `CodeDownloadFailed`,
   `Search`/`Ask` never download, `ModelStatus`.
3. Root: adapters delegate, CLI status JSON unchanged, TUI boot provisions
   both kinds, README tests pass.
4. Gate: `go build ./...`, `go vet ./...`, `go test -race -count=1 ./...` in
   both modules. English commit. Tag after owner approval.
