# Remote embedding and rerank models: one model descriptor

Status: implemented on `feat/remote-model-descriptor` (not yet released).
Revised 2026-12-07 after two read-only audits. Supersedes
the vector-width and network clauses of `2026-11-25-engine-api-spec.md`
(§3 G9, §9 network boundary, §19 rulings 3 and 4, §18 deferred item, §16
call 13) and the `Embedder` / `Options` / `ModelInfo` blocks in
`2026-11-27-engine-api/contract.md`. The original text stays as written.
Where the two disagree, this document wins.

Target release: `v0.7.0`, a minor version. This is a breaking engine API
change. It does not delete or overwrite any existing `.kbvec`.

## Problem

`kbcli` supports two in-process embedders, `local` and `rembed`. Both emit
384-dimensional vectors, so `embed.Dim` is a package constant. Remote
embedding models have their own width. Four readers reject a file before any
model is loaded:

- `engine/index/header.go:54` `ReadPayload`
- `engine/status.go:130` `statusOf`
- `engine/search.go:316` `peekIndex`
- `engine/index.go:495` `Update`

`engine/index/store.go:84` `loadStore` instead compares `h.Dim` with
`emb.Dim()`. The two rules disagree. `peekIndex` runs first, so a correctly
written 1024-dimensional index is refused as `INDEX_INCOMPATIBLE` and
`loadStore` never executes.

The read path has more comparisons than the four above. `loadStore` also
compares `h.EmbedderVersion != emb.Version()` at `store.go:87`. `loadHeader`
(`engine/search.go:354`) and `Update` (`engine/index.go:564`) each repeat
that comparison. All three use the **currently loaded** embedder, not the
model the file records. Under a remote provider that is fatal: `Load` builds
its embedder from the host's current descriptor, so after the host changes
`Dim` or `Domain` the new `emb.Version()` no longer matches the old header
and every old index becomes unsearchable.

The build side is already width-agnostic: `store.go:233` writes `uint32(dim)`
from `emb.Dim()` (computed at `store.go:219`), `revision.go:310` validates
each vector against `st.emb.Dim()` (computed at `revision.go:295`), and
`writeRevision:247-258` renames a temp file without a read-back check.
`Index` never touches `embed.Dim`.

Further gaps block remote models:

- `recordedEmbedderIn` (`engine/index.go:160-185`) parses only `local-v1`
  and `rembed:<ref>#v2`, then re-derives the key through
  `embed.DomainVersion`. `embed.DomainVersion`
  (`engine/embed/load.go:74-82`) has no `Dim` or `Domain` argument, so it
  cannot produce a remote key at its current signature.
- `embed.Load` (`load.go:50-68`) has cases for `local` and `rembed` only.
  `LoadOptions` (`load.go:27-32`) carries `CacheDir`, `Workers`,
  `AllowDownload` and `Fetch`; it has no base URL, no API key, no dimension
  and no timeout. Under §19 ruling 2 the host does not pass an embedder to
  `Search` or `Ask`, so the engine must resolve one from the file header.
- `indexOptionsFor` (`engine/index.go:67-71`) propagates `EmbedModel` into
  `choice.Model` only for `rembed`. A `remote` index would call
  `embedder("remote", "")` (`index.go:262`) and fail the registry lookup.
- `staleFields` (`engine/status.go:189-199`) is a pure function. Its `want`
  is a `resolvedIndex` built by `staleAgainst`
  (`engine/search.go:385-394`) from `IndexOptions{Profile: profile}` alone.
  It has no `Dim`, no `Domain`, no prefix and no access to a descriptor.
- `internal/app/rootstore.go:20-38` rebuilds the TUI's read-only view with
  a fixed 384-wide local embedder and re-embeds every chunk through
  `mem.Add`. A 1024-wide remote file fails that path.
- `Options` (`engine/engine.go:21-37`) has no remote registry. The engine
  may not read `~/.kbcli` (§3 G2 at `:90`; §9 at `:677`). No test forbids
  reading a host path today: `engine/hygiene_external_test.go:50-59` checks
  only that HOME stays empty, and `engine/hygiene_test.go:147-205` scans the
  engine package root non-recursively.

Remote rerank has a working path but four defects:
`engine/retrieval/rerank.go:285` speaks one Cohere v1 dialect;
`rerank.go:96` clamps raw logits into `[0,1]` and loses order (`clamp01` is
at `:124-132`); `rerank.go:307` sends `top_n` and
`rerankHitsWithEmbedder:107` truncates again; and `rerank.go:327` reuses
`cfg.Timeout` (local fallback `30s` at `:329`, config default `120s`) with
no independent limit.

## Decision

Introduce one runtime `embed.Descriptor`. It is the single source of truth
for a model's width, retrieval domain, prefixes, token limit, precision and
provisioning mode. `model.Spec` stays a pure download specification.

Make **the header's domain key the authority for which model a file was
built with**. Transport credentials come from `Options`. The current model
choice comes from `Options` too, but only for `Index` and for stale
comparison. `Search` and `Ask` never receive an embedder from the host.

Add a `remote` provider, a user-filled dimension, a `test` command that
probes an endpoint with the same validation the index reader uses, and four
rerank dialects. Keep `reindex` writing beside the old file.

`embed.Dim` stays as the **built-in model width**. It is no longer a
compatibility predicate for index files.

### Invariants (not negotiable)

1. The `.kbvec` format does not change. `Header.Dim` and
   `Header.EmbedderVersion` (`engine/index/format.go:80-87`) and
   `Chunk.Vector` (`engine/index/types.go:40`) already hold arbitrary
   widths and strings. No file is deleted or overwritten by this document.
2. A file is validated against the model its own header records, never
   against the current configuration. `loadStore`, `loadHeader` and `Update`
   all use the descriptor reconstructed from `Header.EmbedderVersion`.
3. Credentials never enter a `.kbvec`, never appear in `KBStatus`,
   `ModelInfo`, `IndexInfo.Effective`, `ProbeResult`, `StageReport`,
   `Progress` or a log line. They never appear in an error's `Cause`. No
   dedicated assertion enforces this today; Test plan step 7 adds one. The
   pre-existing `HF_TOKEN` download token
   (`engine/model/rerank.go:231-234`) is out of scope.
4. `model.Spec` keeps the v0.6.0 shape: `Kind`, `Ref`, `Dir`, `BundleRoot`.
   Checksums and file layouts stay identical. `EnsureModels` never downloads
   for a remote model.
5. The engine never reads `~/.kbcli` and never takes a remote-inference
   credential from the environment. Every remote-inference value arrives
   through `Options` or `QueryOptions`. This invariant is scoped to remote
   inference: the pre-existing `HF_TOKEN` download token
   (`engine/model/rerank.go:231-234`) and the `REMBED_CACHE` /
   `os.UserCacheDir()` cache lookup (`engine/embed/load.go:136-145`, stat'd
   by `rembedLoadRef` at `:112-115` through
   `engine/embed/rembed.go:66-74`) are carved out. That cache is a
   host-derived directory, not `~/.kbcli`, so §9:677 is not literally
   violated, but it proves HOME-derived reads are live and unbanned
   (`engine/hygiene_test.go:123-124` bans only `Setenv`/`Unsetenv`/
   `Exit`/`Executable`). A new host-path read in `engine/embed` would be
   indistinguishable. Step 7 adds the recursive scan and a
   pre-populated-`~/.kbcli` read test.
6. No silent degradation. A missing credential, a wrong dimension, or an
   unsupported capability returns an error code. It does not fall back to a
   local model.
7. A question still never downloads. Remote inference is not a download.
   `AllowDownload` never gates remote inference. Authorization is a
   descriptor with a non-empty `BaseURL` present in `Options`.
8. `ParseDomain` accepts `local-v1` and `rembed:<ref>#v2` byte for byte.
   Every shipped domain version and fixture round-trips.

## New type: `embed.Descriptor`

File `engine/embed/descriptor.go`. Standard library only. `engine/embed` must
not import `engine/index` (that package already imports `embed`).

```go
type Provision string
const (
    ProvisionDownload Provision = "download" // local file tree, model.Spec
    ProvisionRemote   Provision = "remote"   // HTTP endpoint
    ProvisionInjected Provision = "injected" // host-built Embedder
)

type Descriptor struct {
    Provider                string // "local" | "rembed" | "remote" | ""
    Ref                     string // model ref; "" for local
    Dim                     int
    Domain                  string // retrieval-domain tag, e.g. "v1"
    QueryPrefix             string
    DocumentPrefix          string
    MaxTokens               int
    Precision               string // "fp32" | "int8" | ""
    Provision               Provision

    // Host-supplied transport values. Never persisted, never reported.
    BaseURL   string
    APIKey    string
    Timeout   time.Duration
    Client    *http.Client
    Dialect   string

    rawVersion string // unexported; set only by DescriptorOf
}

// Version returns the retrieval-domain key written into Header.EmbedderVersion.
// It contains no URL, no key and no host-specific path. When rawVersion is
// set, Version returns it verbatim.
func (d Descriptor) Version() string

// ValidateDim checks one vector width. ValidateDomain checks one domain key.
// Validate runs both. Every full reader calls Validate.
func (d Descriptor) ValidateDim(dim uint32) error
func (d Descriptor) ValidateDomain(domain string) error
func (d Descriptor) Validate(dim uint32, domain string) error

// ErrDescriptorMismatch is a typed sentinel. index.Load maps it to
// CodeIndexIncompatible; a 256-wide file must not degrade to CodeIndexFailed.
var ErrDescriptorMismatch = errors.New("embed: header does not match the descriptor")
```

`Version()` forms:

- `local` → `local-v1`
- `rembed` → `rembed:<ref>#<Domain>` (today `#v2`)
- `remote` → `remote:<ref>#d<Dim>#<Domain>`
- `rawVersion` set → that string verbatim

`ValidateDim` rules: `dim > 0`; `d.Dim > 0`; `int(dim) == d.Dim`.
`ValidateDomain` rules: `domain == d.Version()`; `domain != ""`.
`Validate` runs both and wraps `ErrDescriptorMismatch`. `Domain` is a
stable tag that the host bumps whenever the query prefix, document prefix,
precision or pooling of a remote model changes. Dimension is already
inside the key.

`Ref` is validated before any write or domain key is built. It must be
non-empty for `remote`, must not contain `://`, `@` or whitespace, and must
not contain a secret-like value. This stops a host from persisting a URL with
an embedded token into `Header.EmbedderVersion` or `BuildSignature`.

```go
// ParseDomain is the inverse of Version for the static part. It returns a
// Descriptor with no credentials. Every domain this kbcli writes must
// round-trip.
func ParseDomain(domain string) (Descriptor, error)

// Described is an optional capability. local, rembed and remote implement it.
type Described interface { Descriptor() Descriptor }

// DescriptorOf never breaks an existing Embedder: a provider without
// Described gets an injected descriptor with Dim: e.Dim(), Domain:
// e.Version() and rawVersion: e.Version(). Test fakes with arbitrary
// versions ("test-v1", "acme:v9") therefore still pass ValidateDomain.
func DescriptorOf(e Embedder) Descriptor

// LoadDescriptor builds a remote embedder from one complete descriptor.
// Load stays unchanged and serves local and rembed only.
func LoadDescriptor(ctx context.Context, d Descriptor) (Embedder, error)
```

`LoadDescriptor` requires `ProvisionRemote`, `Dim > 0`, a non-empty
`BaseURL`, and either a non-empty `APIKey` or a `Dialect` the engine lists as
credential-optional (`tei`, `infinity`, `ollama`). The returned embedder
satisfies `Version() == Descriptor().Version()`.

`embed.DomainVersion` keeps its two cases and its signature. It is not
extended to `remote`. `ParseDomain` is the only parser and generator of
remote keys. `recordedEmbedderIn` uses `ParseDomain` and drops its
`embed.DomainVersion` re-derivation.

## Domain resolution: header first, credentials second

This is the fix for the three raw `Version()` comparisons. Add to `Options`:

```go
type Options struct {
    // ... existing fields ...

    // RemoteEmbedders supplies transport credentials, keyed by model ref.
    // A host may also key an entry by a full domain string to register a
    // historical descriptor explicitly.
    RemoteEmbedders map[string]embed.Descriptor

    // CurrentEmbedder describes what the host would index with now. It is
    // used by Index as the default and by Status/Search as the stale
    // comparison target. It never chooses the embedder for a loaded file.
    CurrentEmbedder embed.Descriptor
}
```

Engine-internal resolution:

```go
func (e *Engine) descriptorFor(domain string) (embed.Descriptor, error)
```

1. `static, err := embed.ParseDomain(domain)`. A failure is
   `CodeIndexIncompatible`.
2. If `static.Provision != ProvisionRemote`, return `static`. Local and
   rembed need no credential.
3. If `e.opts.RemoteEmbedders[domain]` exists, merge it over `static`.
4. Else look up `e.opts.RemoteEmbedders[static.Ref]`. A miss is
   `CodeModelUnavailable` with `KB` set and a message naming `reindex`.
   This is §19 ruling 4's "model deleted" case, not a download attempt.
5. **Merge rule:** the result takes `Provider`, `Ref`, `Dim`, `Domain`,
   `QueryPrefix`, `DocumentPrefix`, `Precision` and `Provision` from
   `static` (the header), and `BaseURL`, `APIKey`, `Timeout`, `Client`,
   `Dialect` and `MaxTokens` from the registry entry (the host). The
   resulting `Version()` equals `domain` by construction.
6. `LoadDescriptor` builds the embedder from the merged descriptor.

Consequences:

- Host changes `Dim` without reindexing: `static.Dim` stays the old value,
  so the old file still loads and searches with its recorded width.
  `staleFields` reports `embed_dim`. The old index stays usable.
- Host removes the ref from `RemoteEmbedders`: `CodeModelUnavailable`, not a
  silent fallback and not a download. `Status` still reports stale.
- `Index` uses `CurrentEmbedder` (or `IndexOptions`) and writes its
  `Version()` into the new header.
- Two descriptors with the same `Ref` but a different `Dim` or `Domain` never
  share one loaded embedder: `Engine.embedders` is keyed by the full domain
  string, not `embedKey{Provider, Model}`.

`SearchRequest` and `AskRequest` still carry no embedder. §19 ruling 2 is
amended with one sentence: the header names the model; descriptors and
credentials arrive only through `Options`; no per-call embedder is passed.

## Single validation path

`Validate` is the only width-and-domain check at every **full reader**. A
peek is a cheap pre-flight, not a full reader; it can only parse the header.

| Site | New behaviour |
| --- | --- |
| `engine/index/header.go:54` `ReadPayload` | drop the width check |
| `engine/status.go:130` `statusOf` | `ParseDomain`; `h.Dim == 0` is `KBIncompatible` |
| `engine/search.go:316` `peekIndex` | `ParseDomain`; `h.Dim == 0` is `CodeIndexIncompatible` |
| `engine/index.go:495` `Update` peek | same as `peekIndex` |
| `engine/index/store.go:84-89` `loadStore` | `DescriptorOf(emb).Validate(h.Dim, h.EmbedderVersion)` replaces both raw comparisons; `ErrDescriptorMismatch` maps to `CodeIndexIncompatible` |
| `engine/search.go:354` `loadHeader` | `DescriptorOf(emb).ValidateDomain(h.EmbedderVersion)` replaces the raw comparison |
| `engine/index.go:564` `Update` | same as `loadHeader` |
| `engine/index.go:580` `index.Load` | maps the typed sentinel to `CodeIndexIncompatible` |

`statusOf` never loads a model and never opens a connection. `Status` is a
header-and-payload read only.

`engine/index/v3_test.go:443`
`TestReadPayloadRejectsOtherVectorWidths` (its `embed.Dim` assertion is at
`:449`) and `engine/status_test.go:62-68` (the `KBIncompatible` width case
at `:67`) must be rewritten. `engine/status_test.go:71-75` is a different
case, an unknown embedder domain. It stays a `KBIncompatible` test and
becomes the positive `ParseDomain` rejection case; add an assertion that
`ParseDomain("acme:v9")` fails.

## Stale detection

`staleFields` takes a `Descriptor` as `want` instead of a `resolvedIndex`.
It compares `Provider`, `Model`/`Ref`, `Dim` and `Domain`, and reports
`embedder`, `embed_model`, `embed_dim` or `embed_domain`.

Wiring:

- `Options.CurrentEmbedder` is the default `want` for `Search` and `Status`.
- `StatusRequest` may override it with `Embedder` and `EmbedModel`; the
  engine looks that ref up in `RemoteEmbedders` to build `want`.
- `staleAgainst` (`engine/search.go:385-394`) takes a `Descriptor` instead
  of building `want` from `IndexOptions{Profile: profile}` alone.
- `engine/policy.go:87` `staleIngestFields` adds `embed_dim` to its
  whitelist. Otherwise every remote index fails under `PolicyStrict`.
- `internal/app/host.go:222` `indexOptions()` and `:238` `statusRequest()`
  populate the new fields. `internal/cli/settings.go:85` uses
  `config.IndexAffectingChanges` for the same reason.

`index.Signature` does not change. Switching to `remote` already changes its
`embedder=` key. Remote-internal changes (`Dim`, `Domain`, prefixes) are
covered by `staleFields` through the domain key. `IndexSignature()` and
`IndexAffectingChanges` gain `embed_dim`, both prefixes and `embed_dialect`
at the config layer, so `SaveSettings` (`internal/app/app.go:641-642`) sets
`ReindexRequired` on the same drift. Both paths consume
`CurrentEmbedder`. A direct `config.yaml` edit therefore reports stale and
leaves the old file searchable.

## Context and the remote embedder

`embed.Embedder` (`engine/embed/embedder.go:26-38`) does not change. Add
optional capabilities:

```go
type ContextEmbedder interface {
    EmbedContext(ctx context.Context, text string) ([]float32, error)
    EmbedBatchContext(ctx context.Context, texts []string) ([][]float32, error)
}

func EmbedQueryCtx(ctx context.Context, e Embedder, text string) ([]float32, error)
func EmbedDocumentsCtx(ctx context.Context, e Embedder, texts []string) ([][]float32, error)
```

Both apply the same `QueryPrefix` / `DocumentPrefix` as
`EmbedQuery` / `EmbedDocuments` (`engine/embed/prefix.go:15-31`), then call
the context variant when the provider implements `ContextEmbedder`, and the
existing `Embed` / `EmbedBatch` otherwise. `revision.go:101` and
`revision.go:302` switch to the `Ctx` forms. `local`, `rembed` and every
existing test fake keep compiling unchanged.

`engine/embed/remote.go` implements `Embedder`, `Described`,
`QueryPrefixer` (`prefix.go:8-13`), `ContextEmbedder` and `TokenCounter`
(`embedder.go:62-68`, when `MaxTokens > 0`). It does **not** implement
`TokenEmbedder` (`embedder.go:48-50`). It posts to
`<BaseURL>/v1/embeddings`, sends `Authorization: Bearer <APIKey>`, and uses
`Client` with `Timeout`. A batch is one request, in input order. `429` and
`5xx` return an error; the engine does not retry, to avoid multiplying
cost. Retries are a later, opt-in addition.

`engine/embed/load.go` `Load` stays with two cases. Remote construction is
`LoadDescriptor` only. `LoadOptions` does not gain a registry field.

## Engine API changes

```go
type Options struct {
    CacheDir, ModelStateFile, ModelBundleRoot string
    Workers, MaxOpenKBs, IndexSlots           int
    AllowDownload                             bool
    ModelFetch                                func(context.Context, model.Spec, func(model.Progress)) error
    RemoteEmbedders                           map[string]embed.Descriptor
    CurrentEmbedder                           embed.Descriptor
}
```

`IndexOptions` (`engine/kb.go:144-150`) accepts `Embedder = "remote"` and
uses `EmbedModel` as the registry key. It does **not** gain a separate
`EmbedDim`: dimension lives in the descriptor alone, so no second source of
truth exists. `indexOptionsFor` (`engine/index.go:67-71`) is extended to
propagate `EmbedModel` for `remote`; `embedChoiceFor`
(`engine/query.go:473-498`, whitelist at `:479`) accepts `remote` and sets
its model ref. `StatusRequest` accepts `"remote"` and gains `EmbedModel`.

`QueryOptions` (`engine/query.go:80-111`) gains:

```go
RerankDialect   string        // "cohere_v1" | "cohere_v2" | "tei" | "infinity"
RerankTimeout   time.Duration // 0 = 15s; independent of Timeout
```

`ModelInfo` (`docs/plans/2026-11-27-engine-api/contract.md:32-38`,
`engine/engine.go:39-45`) gains `Dim int`, `Domain string` and
`Provision string`. It never gains `BaseURL` or `APIKey`.
`settingCatalog` (`engine/settings.go:61`) adds `"remote"` to its enum.

`embedderWith` becomes `embedderFor(domain, allowDownload)`, keyed by the
full domain string. For `remote` it calls `descriptorFor` then
`LoadDescriptor`. A registry miss returns `CodeModelUnavailable` with the
knowledge base named, at `StageIndex`, with no download and no fallback.

`ModelSpecs` (`engine/model.go:41-64`) returns no `Embedder` spec when the
resolved provider is `remote`. `EnsureModels` (`model.go:69-94`) and
`ModelStatus` therefore never see a remote model.
`internal/app/host.go:156` `needsEmbedder`, the free `NeedsEmbedModel`
(`host.go:177`) and its method wrapper (`host.go:186`) return false for
`remote`, so `reindexOne:224` does not report `modelMissing`.

### Query-vector caching

Query vectors are embedded per lane inside `Revision.Vector`
(`engine/index/revision.go:96-107`), reached from `rawLane`
(`engine/retrieval/retriever.go:76-101`). Grouping KBs in `searchMany`
cannot reuse them. Add a request-scoped, domain-keyed cache in
`engine/index/revision.go`:

```go
func QueryVector(ctx context.Context, emb Embedder, cache *QueryCache, query string) ([]float32, error)
```

`QueryCache` is keyed by `emb.Version()`. One search creates one cache and
passes it to every lane. A domain with several KBs embeds the query once.
Existing `Revision.Vector` callers keep their signature through a thin
wrapper.

`retrieval.Options.Embedder`
(`engine/retrieval/types.go:64-67`) is a single embedder used only by
`local_maxsim` (`engine/retrieval/rerank.go:194-199`). In a multi-KB search
`search_multi.go:98-105` binds the first KB's embedder by KB order. The new
rule: `searchMany` refuses `RerankType == "local_maxsim"` with
`CodeInvalidArgument` when **any** loaded KB descriptor is `remote`. A remote
model never supplies token vectors. A non-remote embedder without
`TokenEmbedder` keeps the existing fail-open behaviour, so the `pro` rule
(`rembed` + `local_maxsim`, below) does not change. `openIndex`
(`engine/search.go`) applies the same check for a single KB, and both
`searchMany` and `askMany` apply it to every loaded descriptor.

### Profile rules

`custom` is the only profile that can select `remote`. `lite` forces
`embedder=local` with rerank off; `pro` forces `rembed` with
`local_maxsim` (`engine/query.go:198-206`, `:231-239`, `:260-285`). Those
rules do not change.

`custom` + `remote` + `RerankType == "local_maxsim"` is
`CodeInvalidArgument`. Two enforcement points, because `resolveQuery`
(`engine/query.go:302-313`) passes `IndexOptions{Profile: profile}` with no
embedder and `QueryOptions` has no embedder field:

1. `internal/config/config.go` `Validate` (`:617-647`) rejects the
   combination for the CLI and the TUI. Add a `ForcedReason` / notes entry
   alongside `forcedFields` (`:324-343`) and `policyReasons` (`:757-830`).
2. The engine refuses at `searchMany` / `newSearchRetriever` using the
   loaded descriptors, as above. A Go host importing only `engine` gets the
   same code.

The engine does not silently switch to `cross_encoder`.

## Remote rerank dialects

`crossEncoderRerank` (`engine/retrieval/rerank.go:285-371`) selects a
request and response shape from `RerankDialect`:

| Dialect | Endpoint | `documents` / texts | Response |
| --- | --- | --- | --- |
| `cohere_v1` (default) | `<base>/rerank` | `[]{"text": ...}` | `results[].index`, `relevance_score` |
| `cohere_v2` | `<base>/v2/rerank` | `[]string` | `results[].index`, `relevance_score` |
| `tei` | `<base>/rerank` | `texts: []string` | `[].index`, `score` |
| `infinity` | `<base>/rerank` | `[]{"text": ...}` | `results[].index`, `relevance_score` |

`rerank.go:96` no longer clamps unconditionally. `cohere_v1` and
`cohere_v2` already return `[0,1]` and stay as they are. `tei` scores are
logits: normalize with the existing sigmoid (`rerank.go:116-122`) before
ranking. An unknown score range keeps the raw values and ranks by relative
order.

Remove `top_n` from the payload at `rerank.go:307`. The local
`RerankTopN` truncation in `rerankHitsWithEmbedder:107-109` is the single
truncation point. `RerankTimeout` replaces `cfg.Timeout` at
`rerank.go:327`; default 15s.

`StageRerank.Err` reporting stays. Fail-open under `lenient` stays.
`strict` still returns `STAGE_FAILED`.

## Probe (`test`)

```go
type ProbeKind string
const (ProbeEmbed ProbeKind = "embed"; ProbeRerank ProbeKind = "rerank")

type ProbeResult struct {
    Kind      ProbeKind
    Dim       int
    Latency   time.Duration
    Samples   int
}

func Probe(ctx context.Context, opts Options, d embed.Descriptor, kind ProbeKind, q QueryOptions) (ProbeResult, error)
```

`opts` is the **authorization source**. `Probe` refuses a descriptor whose
`Ref` is not a key of `opts.RemoteEmbedders`. `Status` never calls `Probe`
and never calls `Load`.

`Probe` posts one short string to `<BaseURL>/v1/embeddings` for
`ProbeEmbed`, then calls `d.ValidateDim(uint32(len(data[0].embedding)))`.
It does not call `ValidateDomain`, because no header exists yet. A model
that returns 1024 when the user filled 384 fails here, before any index is
written. For `openai` dialect it sends `dimensions: d.Dim` when the model
supports it. `ProbeRerank` posts one query and two documents through the
selected dialect and checks that `results[].index` are in range and that
scores are present.

`Probe` writes no index, changes no setting, downloads nothing, and does not
enter `ModelStatus`. Its timeout is `d.Timeout` for embed and
`RerankTimeout` for rerank. Error messages contain no `BaseURL` or key.

CLI: `newConfigCmd` (`internal/cli/config.go:67`, `AddCommand` at `:147`)
gains `kbcli config test embed|rerank`. TUI settings gains a `t` key;
update the help line at `internal/tui/settings.go:19`.

## TUI remote combination rules

A draft with `embedder: remote` shows `profile: custom`. Selecting `remote`
while a managed tier is active moves the draft to `custom` and replaces
`local_maxsim` with `aikit`. Both forced fields are marked as workspace
overrides, so a save cannot inherit the old values back. `rerank_type:
local_maxsim` is greyed out and refused by inline edits, because no profile
rule replaces a rerank backend on its own.

The managed profiles are not disabled. They are the way out of the remote
combination: `Config.SetField("profile", "lite"|"pro")` calls `ApplyProfile`,
which replaces the remote embedder with `local` or `rembed`. The remote rules
then stop applying, and the status line names the forced embedder change.
Greying the managed tiers out strands a user on `custom`.

After a save, `App.SaveSettings` compares `config.EffectiveProfile(before)`
with `config.EffectiveProfile(draft)`. A change appends `profile` to
`ChangedFields`, so `ReindexRequired` becomes true and the TUI shows the stale
banner with `run :reindex`. `EffectiveProfile` is the single normalizer: it
canonicalizes legacy names and reads a remote embedder's managed tier as
`custom`. `kbcli config set profile` and `kbcli settings set profile` print the
same hint on stdout. `IndexSignature()` stays unchanged, so the banner is
one-shot and a rebuild clears it.

`ApplyProfile` clears the remote-only settings when `lite` or `pro` takes
over: `embed_base_url`, `embed_api_key`, `embed_model`, `embed_dim`,
`embed_prefix_query`, `embed_prefix_document`, `embed_dialect`,
`rerank_base_url`, `rerank_api_key`, `rerank_dialect` and
`rerank_timeout_seconds`. `custom` keeps them. The three fields with an
unconditional `Validate` rule go back to their defaults, not to zero:
`embed_dialect=openai`, `rerank_dialect=cohere_v1`,
`rerank_timeout_seconds=15`. An empty `embed_model` is safe because
`embedModelRef` falls back to `embed.DefaultRembedRef`.
`config.RemoteTransportField` / `UnavailableField` are the single source for
the settings screen and both CLIs: managed tiers show these fields as
`unavailable`, refuse edits, and point to `profile=custom`.

## Settings draft and effective snapshot

`onSettingsLoaded` stores `settingsSnapshot`, a clone of the effective config
`LoadSettings` returned. Every edit, including a profile switch and the
`clearRemoteTransport` it triggers, touches only `m.draft`. The snapshot,
`Options.Config` and the config on disk stay unchanged until `s` runs. A save
refreshes the snapshot from the saved draft.

`openSettings` reuses `m.draft` while `m.dirty` is true, so leaving the screen
with `esc` and re-entering it keeps unsaved edits. `ctrl+c` quits the process:
the unsaved draft is not persisted, and a fresh process reads the unchanged
effective config from disk.

## Remote rerank failure taxonomy

`crossEncoderRerank` returns `*retrieval.RerankError` for every failure.
`RerankFailure` is a stable `errors.As` target, so a host never parses a
message to decide what went wrong. `Codes()` stays frozen at 17; finer detail
lives in `Stage`, the typed cause and the message.

| Failure | Trigger | `engine.Probe` Code | Message hint |
| --- | --- | --- | --- |
| `config` | empty `RerankBaseURL`, unknown dialect, invalid endpoint | `INVALID_ARGUMENT` | name the setting |
| `canceled` | parent context cancelled | `CANCELED` | — |
| `timeout` | `RerankTimeout` (default 15s) elapsed | `RETRIEVAL_FAILED` | `increase rerank_timeout_seconds` |
| `transport` | DNS, refused connection, unreadable body | `RETRIEVAL_FAILED` | `endpoint is unreachable` |
| `http` 4xx (not 429) | bad key, path, dialect or model | `INVALID_ARGUMENT` | `check rerank_api_key` / `check rerank_base_url` / `check rerank_dialect` |
| `http` 429 / 5xx | rate limit or service error | `RETRIEVAL_FAILED` | `retry later` |
| `response` | bad JSON, missing score, empty results, out-of-range index | `MODEL_UNSUPPORTED` | `invalid response` |

Every probe error sets `Stage: StageRerank`. A non-2xx body is kept as a
bounded, printable excerpt with all URLs, the configured `RerankBaseURL`, the
`RerankAPIKey` and any `http(s)://...` token replaced by `[redacted]`. Raw
`*url.Error` values are never wrapped, because they contain the endpoint.

CLI: `ExitCode` honors the documented `5 = retrieval` for every remote probe
failure; `kbcli config test <kind>` prefixes the error with the command name.
TUI: the `t` key keeps the statuses of kinds that already succeeded, localizes
the probing / no-endpoint / failure strings and shows a localized summary in
front of the classified engine error. `lenient` fail-open and `strict`
`STAGE_FAILED` reporting are unchanged.

## Network authorization and credential handling

- §9 (`:680-681`) is the operative prohibition. §3 G9 (`:104-105`) is a
  goal. **Rewrite** `:680-681` to enumerate all three implementation paths:
  a model download under `Options.AllowDownload`; a `cross_encoder` rerank
  against a host `RerankBaseURL`; and remote embedding against a descriptor
  in `Options.RemoteEmbedders`. §9 already disagrees with the code:
  `engine/retrieval/rerank.go:332` calls `client.Do(req)` with no
  `AllowDownload` gate, and `engine/retrieval/settings.go:46-73` has no such
  field. §9:671 claims test enforcement, but the only runtime no-socket
  assertion is `engine/hygiene_test.go:207-226` and it covers `Index` alone.
- `docs/plans/2026-11-27-engine-api/README.md:37` lists two cases; add the
  third. Amend §19 ruling 4 (`:1118`) with the same three-path wording.
- The engine still initiates no request the host did not inject. Add a
  runtime assertion on the query path, not only on `Index`.
- `AllowDownload` is meaningless for remote inference and never gates it.
  It remains meaningful for local and rembed provisioning.
- `engine/hygiene_test.go:64` `TestClosureHasNoForbiddenCall` scans the
  whole engine closure (`go list -deps`, `:22`). Its `net/http` allowlist
  (`:86-95`) and its `http.NewRequestWithContext` allowlist (`:106-113`)
  cover only `engine/retrieval` and `engine/model` today. Both
  `engine/embed/descriptor.go` and `engine/embed/remote.go` trip `:93` and
  `:112`, so Test plan step 7 cannot pass until both allowlists include
  `engine/embed`. Add a positive test that a remote request occurs only
  with an injected descriptor and credential.
- Add a query-path mirror of
  `TestAbsentModelWithoutDownloadIsProfileUnsupported`
  (`engine/hygiene_test.go:207-226`): a `Search` or `Ask` with a remote
  descriptor is refused unless the descriptor and credential were injected,
  and never downloads a model.
- `engine/hygiene_external_test.go:18-59` `TestHomeIsUntouched` gains a
  remote-descriptor case. It checks that HOME stays empty; it does not
  detect a read of a pre-existing host path, so no-secret and no-host-read
  assertions are added separately (invariants 3 and 5).
- `IndexInfo.Effective` (`engine/search.go:400-411`) currently copies the
  full `QueryOptions`, which carries `RerankAPIKey` and `RerankBaseURL`
  (`engine/query.go:98-99`). Scrub those fields before assigning
  `Effective`. Add no-secret assertions over `SearchOutcome.KBs`,
  `ModelInfo`, `KBStatus`, `ProbeResult`, `StageReport.Err`,
  `Error.Cause`, `Progress` and the JSON output.
- `Ref` validation (above) stops a credential-bearing model name reaching
  `Header.EmbedderVersion`, `BuildSignature`, `ModelInfo.Model` or
  `KBStatus.Index.Signature`.

## Root product migration

New config fields, all in the `Profile & Models` group:

| Key | Kind | Notes |
| --- | --- | --- |
| `embed_base_url` | string | `/v1/embeddings` base |
| `embed_api_key` | string, Secret | never printed |
| `embed_dim` | int, min 1, max 8192 | user-filled |
| `embed_prefix_query` | string | default `""` |
| `embed_prefix_document` | string | default `""` |
| `embed_dialect` | enum `openai`, `cohere`, `tei` | default `openai` |
| `rerank_dialect` | enum as above | default `cohere_v1` |
| `rerank_timeout_seconds` | int, min 1, max 600 | default 15 |

Sync: `internal/config/fields.go` `catalogOrder` (`:63-82`), `hostFields`
(`:88-112`), `buildFieldCatalog` (`:176-215`), `SetField` (`:388`) /
`GetField` (`:272`); `internal/config/config.go` `Validate` (`:617`,
embedder switch `:623-627`), `IndexAffectingChanges` (`:459-483`),
`IndexSignature()` (`:443`), `Normalize` / `ApplyProfile` / `forcedFields`
(`:305-357`); `internal/config/catalog_golden_test.go:16` `52` → `60`,
`:18` `catalogGroupCount = 8` unchanged, plus
`testdata/catalog.golden.json`; `README.md:16`, `:58`, `:236` and
`README.zh-CN.md`. Group count stays 8.

The host builds `embed.Descriptor` values from those fields, puts the
transport values in `Options.RemoteEmbedders` and the current model in
`Options.CurrentEmbedder`. `internal/app/host.go:222-245` fills
`IndexOptions` / `StatusRequest`; `:268-269` maps `rerank_base_url` /
`rerank_api_key` into `QueryOptions` and adds the two new rerank fields.

`internal/app/rootstore.go:20-38` must stop re-embedding. Build the
read-only view from `Header.Dim` and `Header.EmbedderVersion` with a
width-only holder, or add a `index.Store` constructor that accepts chunks
with vectors already present. `mem.Add(chunks)` re-embeds today.

Compatibility aliases: `internal/embed/compat.go:13,23` and
`internal/index/compat.go:28-33` re-export `ParseDomain`, `Descriptor`,
`ContextEmbedder`, `ProviderRemote`, `LoadDescriptor` and the `Ctx`
helpers.

`full` offline archives keep bundling the pinned local model trees. A
`remote` profile is never bundled and never auto-detected.

## Spec amendments

Edit `docs/specs/2026-11-25-engine-api-spec.md`:

- §3 G9 (`:104-105`) and §9 (`:680-681`): rewrite `:680-681` to enumerate
  the three authorized network paths. State that §3 G9 is a goal and §9 is
  the operative rule. Keep §9:677 unchanged.
- `docs/plans/2026-11-27-engine-api/README.md:37`: extend its two-case
  boundary to three cases.
- §19 ruling 2 (`:1103-1107`): add that the header names the model, while
  descriptors and credentials arrive only through `Options`; no per-call
  embedder is passed.
- §19 ruling 3 (`:1108-1117`, phrase at `:1112`): replace "a vector width
  other than 384" with "a header whose `Dim` disagrees with the descriptor
  its domain names, or a domain this kbcli cannot read".
- §19 ruling 4 (`:1118`): keep "Nothing is downloaded to satisfy a search
  or an ask"; add that remote inference is not a download, that
  `AllowDownload` does not gate it, and that a missing registry entry is
  `MODEL_UNAVAILABLE` with a reindex hint.
- §18 (`:1050`): remove "One embedding model shared with the host" from the
  deferred list; it is resolved by `Descriptor`.
- §16 call 13 (`:1004`): replace "The engine owns its embedders this
  release" with the descriptor registry.
- §5 (`:225`) declares `Models() []ModelInfo`; it is not a struct. Add
  `Dim`, `Domain` and `Provision` to the `ModelInfo` struct at
  `docs/plans/2026-11-27-engine-api/contract.md:32-38` and
  `engine/engine.go:39-45`.

Edit `docs/plans/2026-11-27-engine-api/contract.md`: update `Options`,
`IndexOptions`, `QueryOptions`, `ModelInfo` (`:32-38`) and the
`Embedder string // "local" | "rembed"` line at `:76`. Add a pointer to
this document. Keep the historical phase plans unchanged.

Edit `docs/specs/2026-12-06-model-component-spec.md`: add one sentence that
`model.Spec` deliberately has no runtime capability. Its invariants 1
(`:35-37`) and 5 (`:44-45`) stay in force.

## Test plan

RED first for every task.

1. `engine/embed`: `Version`/`ParseDomain` round trip for all three
   providers, both legacy forms and every shipped fixture; the
   `rawVersion` fallback over all existing fake versions; `ValidateDim`,
   `ValidateDomain`, `Validate` and the typed sentinel; `Ref` rejects
   `://`, `@` and secret-like values; `ContextEmbedder` prefix application;
   `LoadDescriptor` credential rules; remote HTTP success, 401, 429,
   timeout, batch order, missing descriptor; `Version() ==
   Descriptor().Version()`.
2. `engine/index`: write and read a 1024-dimensional file; `loadStore`
   rejects a descriptor whose width disagrees with
   `CodeIndexIncompatible`; `ReadPayload` no longer rejects a width.
   Rewrite every 384 assertion in `engine/index/v3_test.go`
   (`:41-42`, `:235-236`, `:422-431`, `:441-453`) and the width case in
   `engine/status_test.go:62-68`; keep `:71-75` as the positive
   `ParseDomain` rejection case.
   Rewrite every `setWidth(...,256)` assertion in `engine/search_test.go`
   (`:348`, `:374`), `engine/index_test.go:1364`,
   `engine/policy_test.go:126`, `engine/search_multi_test.go:148` and
   `engine/enginetest/matrix.go:196-217`.
3. `engine`: `peekIndex` and `statusOf` accept a non-384 width; mixed-width
   `searchMany`; query-vector cache hits once per domain; same `Ref` with
   two `Dim` values does not share a cached embedder; historical header
   loads after `Dim` changes and still searches; a removed registry entry
   is `MODEL_UNAVAILABLE`; stale after a dim change; stale after a domain
   change;    `embed_dim` does not fail a strict search; a remote descriptor
   with `local_maxsim` is refused by both `searchMany` and the
   single-KB path; `ModelSpecs` omits remote; `Search`/`Ask` never
   download; `Status` performs no `Load` and no HTTP; no secret appears in
   `SearchOutcome.KBs[].Effective`, `ModelInfo`, `KBStatus`, `ProbeResult`,
   `StageReport.Err`, `Error.Cause`, `Progress` or `--json`.
4. `engine/retrieval`: four rerank dialects; logit normalization; one
   truncation point; independent timeout; every `RerankFailure` classified
   with a scrubbed, actionable message; no URL or key in any error.
5. `Probe`: wrong dimension fails before any write; a descriptor absent
   from `Options.RemoteEmbedders` is refused; rerank shape check; every
   rerank probe error names `StageRerank`; CLI exit code 5 and TUI
   localized summary; no file and no config mutation.
6. Root: catalog golden 60/8; `SetField`/`GetField` round trip;
   `IndexAffectingChanges`; CLI `config test`; TUI `t` key; reindex with
   `--out` across an embedder change; `SaveSettings` flags a dim drift and
   the old index stays searchable; `openRootStore` holds 1024-wide vectors
   without re-embedding; README counts. Rewrite every hardcoded
   two-provider assertion: `internal/config/engine_settings_test.go:43`,
   `engine_test.go:95,306-312`, `index_signature_test.go:24-30`,
   `engine/embed/load_test.go:252-301`, `provider_test.go:83-96`, and the
   ~10 fakes calling `embed.DomainVersion` in `model_test.go`,
   `search_test.go:605`, `models_test.go:33`, `index_test.go`, `ask_test.go`,
   `search_multi_test.go:173`, `status_test.go:27`.
7. Hygiene: update `engine/hygiene_test.go:86-95` and `:106-113` to
   allowlist `engine/embed`. Keep
   `TestAbsentModelWithoutDownloadIsProfileUnsupported` (`:207-226`) and
   `engine/hygiene_external_test.go:50-87` green. Add a RED query-path
   mirror of `:207-226`; a test that pre-populates `<HOME>/.kbcli` and
   asserts the engine never opens it, because `TestHomeIsUntouched`
   enforces only the write half of §9:677; and a subpackage-recursive
   replacement for `TestExportedTypesCarryNoHostState` (`:147-205`), which
   scans only the engine package root non-recursively. That scan forbids
   host-path resolution and credential env reads under `engine/*`. Add RED
   no-secret assertions over every returned struct
   (`SearchOutcome.KBs[].Effective`, `ModelInfo`, `KBStatus`,
   `ProbeResult`, `StageReport.Err`, `Error.Cause`, `Progress`, `--json`).
8. Gate: `go build ./...`, `go vet ./...`,
   `go test -race -count=1 ./...` in both modules. English commit. Tag
   `engine/v0.7.0` before `v0.7.0`.

## Known limitations

- No retry or rate limit on remote calls in this release. A `429` fails the
  stage.
- `TokenEmbedder` is unavailable for remote models, so `local_maxsim` is
  refused under `remote`.
- `embed.Dim` stays 384 for built-in providers. `newRembed`
  (`engine/embed/rembed.go:102`) keeps rejecting a model tree of another
  width; that is the built-in "fixed dimension" match.
- An old remote index stays searchable **only while its ref remains in
  `Options.RemoteEmbedders`**. The file itself is never deleted or
  overwritten, but a host that removes the endpoint loses query access
  until it reindexes or restores the entry. Local and rembed indexes do not
  have this constraint.
- A host that changes `Ref`, `Dim`, `Domain` or a prefix must reindex. The
  old file stays searchable with its recorded model until then, provided
  the endpoint still serves that width.
- A remote descriptor with `MaxTokens == 0` declares no known token limit,
  so ingest keeps rune-based chunking. `LoadDescriptor` exposes
  `TokenCounter` only when the host declares a positive limit; zero never
  becomes a one-token budget.

## Audit resolution

Two read-only audits produced 20 citation defects and 31 design findings.
The three blockers changed the design:

1. **Old index unsearchable after a descriptor change.** Fixed by
   `descriptorFor(domain)`: static attributes come from `ParseDomain` on
   the header, credentials come from `Options.RemoteEmbedders`. The three
   raw `emb.Version()` comparisons are removed.
2. **Three competing validation mechanisms.** Fixed by one `Validate` at
   every full reader, a typed sentinel for `CodeIndexIncompatible`, and
   `ParseDomain` only as a cheap peek.
3. **`staleFields` has no access to the current descriptor.** Fixed by
   `Options.CurrentEmbedder`, `StatusRequest.EmbedModel`, host wiring at
   `internal/app/host.go:222-245`, `staleAgainst` taking a `Descriptor`,
   and `policy.go:87` whitelisting `embed_dim`.

`index.Signature` stays unchanged. `LoadOptions` stays unchanged.
`embed.DomainVersion` stays unchanged. The design keeps one model
attribute source (`Descriptor`), one credential source (`Options`), and one
per-file authority (`Header.EmbedderVersion`).

A follow-up audit added a gate blocker: `engine/hygiene_test.go`
statically forbids `net/http` outside `engine/retrieval` and `engine/model`.
Step 7 now amends both allowlists. §9 is rewritten rather than amended,
because the goal text is not the operative prohibition and the existing
clause already disagrees with `crossEncoderRerank`. A final correction
scoped the hygiene tests: `TestHomeIsUntouched` enforces only the write
half of §9:677, and `TestExportedTypesCarryNoHostState` scans the engine
package root non-recursively. Invariant 5 is worded so the two existing
environment reads are not misdescribed as remote credentials.
