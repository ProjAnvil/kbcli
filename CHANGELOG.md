# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.8.9] - 2027-01-02

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.5.7`.
`github.com/projanvil/langchain-golang` stays at `v0.21.0`. The index format,
the CLI command surface, the settings catalog, the Go host API and the
streaming contract are unchanged. A `.kbvec` file built by v0.8.8 stays valid
with no rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.5.5` to `v0.5.7` in both
  modules. `v0.5.6` adds the workflows authoring skill, its assembly gate and
  the `WorkflowRun` shell class. `v0.5.7` fixes static extras being dropped on
  a tool refresh and makes dependent assemblies follow settings rebuilds.
  `engine.Complete` and the provider list are unchanged; the new tool and skill
  gate on `workflows.enabled`, which defaults to off.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.5.7`.

### Tests

- `go build ./...`, `go vet ./...` and `go test ./... -count=1` with
  `GOWORK=off` are green for both the root and `engine` modules. `go mod tidy
  -diff` is clean.

## [0.8.8] - 2027-01-01

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.5.5` and
`github.com/projanvil/langchain-golang v0.21.0`. The index format, the CLI
command surface, the settings catalog, the Go host API and the streaming
contract are unchanged. A `.kbvec` file built by v0.8.7 stays valid with no
rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.5.0` to `v0.5.5` in both
  modules. The five upstream patches add the interactive-app plane (`AppWrite`,
  `apps-enabled`, `apps-max-bytes`), the presentation contract (user updates,
  final-answer discipline, output styles), CC reasoning deltas on the SSE
  thinking lane, workflow-plane settings keys and `BindSession` origins, and a
  `langchain-golang` alignment to `v0.21.0`. All new planes are gated by
  settings that default to off; `engine.Complete` and the provider list are
  unchanged.
- Upgrade `github.com/projanvil/langchain-golang` from `v0.20.0` to `v0.21.0`
  in both modules, as required by `woca/engine v0.5.5`. `v0.21.0` adds
  `StructuredStreamer`, `MergeChunk`, `ParsePartialJSON` and `CumulativeParser`,
  and streams structured output across the anthropic, openai, ollama and gemini
  partners. kbcli builds its chat model directly through
  `internal/app/model.go:buildModel` and installs no middleware, so none of
  these paths run inside a kbcli answer.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.21.0` and `v0.5.5`.

### Tests

- `go build ./...`, `go vet ./...` and `go test ./... -count=1` with
  `GOWORK=off` are green for both the root and `engine` modules. `go mod tidy`
  produces no further changes.

## [0.8.7] - 2026-12-27

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.5.0` and
`github.com/projanvil/langchain-golang v0.20.0`. The index format, the CLI
command surface, the settings catalog, the Go host API and the streaming
contract are unchanged. A `.kbvec` file built by v0.8.6 stays valid with no
rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.4.8` to `v0.5.0` in both
  modules. `v0.5.0` introduces the middleware plane: `WrapModelCall`,
  `WrapToolCall`, `WrapModelStreamHook`, `BeforeAgent`/`AfterAgent`,
  `StateSchemaContributor`/`ToolProvider`, Go lifecycle hooks and
  `EventTransformer`, with prebuilt middleware (`ModelRetry`, `ToolRetry`,
  `ModelFallback`, `Summarization`, `PII`, `ModelCallLimit`) mountable through
  `WithMiddleware`. It also fixes legacy `AfterModel` being skipped under a
  middleware chain, deprecates `ModelHook` in favor of `WrapModelCall` while
  keeping it working, and fails fast on `jump_to` / `structured_response`
  commands. Zero-middleware paths are byte-identical. kbcli composes its own
  chat model in `internal/app/model.go:buildModel`, builds the `woca` answer
  agent through `engine/agent/woca.go` with `RunWithMessages`,
  `WithoutBuiltinTools` and `HostTool`, and installs no middleware, so its
  host-plane path is unchanged.
- Upgrade `github.com/projanvil/langchain-golang` from `v0.19.2` to `v0.20.0`
  in both modules, as required by `woca/engine v0.5.0`. `v0.20.0` adds Claude
  Opus 5.6 and Sonnet 5.6 model profiles in `partners/anthropic` and
  `TranscriptEntry.SearchText` in `langgraph/channels`, fixes native structured
  output parsing from the last text block and `TranscriptChannel` message
  retention across channel switches, and drops inputs by default on end-of-run
  LangSmith patches. All additions are opt-in or outside kbcli's answer
  pipeline.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.20.0` and `v0.5.0`.

### Tests

- `go build ./...`, `go vet ./...`, `go test -race -count=1` in both
  modules, plus `GOWORK=off` builds and tests and `go mod tidy -diff` for both
  modules, are green.

## [0.8.6] - 2026-12-24

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.4.8` and
`github.com/projanvil/langchain-golang v0.19.2`. The index format, the CLI
command surface, the settings catalog, the Go host API and the streaming
contract are unchanged. A `.kbvec` file built by v0.8.5 stays valid with no
rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.4.6` to `v0.4.8` in both
  modules. `v0.4.7` was tagged and retracted before any consumer picked it up;
  `v0.4.8` skips that number and ships its content. The upstream engine
  re-exports `Providers()`, `ValidProvider` and the two provider constants
  from `engine/config`, collapses the settings provider whitelist to
  `anthropic | openai`, and renames content-addressed subagent nodes from
  `subagent:<name>-<fp4>` to `subagent-<name>-<fp4>` to satisfy the new
  `AddNode` guard. kbcli builds its own chat model in
  `internal/app/model.go:buildModel`, passes it through `WithChatModel`, and
  composes tools with `WithoutBuiltinTools` plus `HostTool`. It constructs no
  MCP server specs and no subagent definitions, so the host-plane path is
  unchanged.
- Upgrade `github.com/projanvil/langchain-golang` from `v0.19.0` to `v0.19.2`
  in both modules. `v0.19.1` adds `Agent.StreamEventsWithOptions`, `desc`
  struct tags for `FromFunc` property descriptions, the `cmd/doccheck` compile
  gate, context-carried callbacks and corrected `FakeChatModel` stream/bind
  semantics. `v0.19.2` gives provider-less fake replies a per-run uuid instead
  of the constant `lc_run--`, rejects `/` and `:` in `AddNode` names, and
  renames the reserved Sends channel to `__pregel_tasks` with a load-time
  migration in the savers. kbcli uses none of these paths in its answer
  pipeline.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.19.2` and `v0.4.8`.

### Tests

- `go build ./...`, `go vet ./...` and `go test -race -count=1 ./...` for both
  the root and `engine` modules, plus `GOWORK=off` builds and tests for the
  root module, are green.

## [0.8.5] - 2026-12-22

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.4.6` and
`github.com/projanvil/langchain-golang v0.19.0`. The index format, the CLI
command surface, the settings catalog, the Go host API and the streaming
contract are unchanged. A `.kbvec` file built by v0.8.4 stays valid with no
rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.4.0` to `v0.4.6` in both
  modules. Across those six releases the upstream engine closes MCP clients
  with the assembly, removes the process-global build race, adds the
  2026-07-28 stateless MCP client with a dual-era fallback, merges streamed
  Anthropic thinking fragments, pins `WithRequireFinishSignal(true)` in its
  own `BuildModel`, and adds the `stream_interrupted` result subtype. kbcli
  composes tools with `WithoutBuiltinTools` plus `HostTool`, constructs its own
  chat model in `internal/app/model.go:buildModel`, and does not construct MCP
  server specs, so the host-plane path it uses is unchanged.
- Upgrade `github.com/projanvil/langchain-golang` from `v0.16.2` to `v0.19.0`
  in both modules. The finish-signal system, the typed StateGraph facade, the
  rate limiter, the global LLM cache, deferred nodes, nested boolean filters,
  `CacheBackedEmbeddings` and self-query translators arrive. All of the
  v0.19.0 additions are opt-in; the finish-signal check resolves on by default
  only for the vendors' own API endpoints, and kbcli's default `base_url` is
  the OpenAI default, so a truncated stream there now fails instead of
  returning a partial answer. Custom gateways keep the previous behaviour.
- Add indirect dependencies pulled by the two upgrades: the OpenTelemetry
  packages, `github.com/go-logr/logr`, `github.com/go-logr/stdr`,
  `github.com/cespare/xxhash/v2`, `github.com/google/uuid`,
  `golang.org/x/crypto v0.58.0` and, in the root module,
  `github.com/kr/text v0.2.0`.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.19.0` and `v0.4.6`.

### Tests

- `go build ./...`, `go build ./engine/...`, `go vet ./...`,
  `go vet ./engine/...`, `go test -count=1 ./... ./engine/...`,
  `go test -race -count=1 ./... ./engine/...`, `GOWORK=off` builds and tests
  for both modules, `go mod tidy -diff` for both modules, and Windows/Linux
  cross-compiles are green.

## [0.8.4] - 2026-12-11

A dependency-only patch release. Both Go modules now require
`github.com/projanvil/woca/engine v0.4.0`. The index format, the CLI command
surface, the settings catalog, the Go host API and the streaming contract are
unchanged. A `.kbvec` file built by v0.8.3 stays valid with no rebuild.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.3.0` to `v0.4.0` in both
  modules. That release makes the agent-built `Skill` tool selectable by name
  through `Use("Skill")`, adds `AgentTools` to the tool plan, emits the
  available-skills prompt manifest only when the tool is bound, and rejects
  session-plane options in `engine.Complete`. kbcli uses `WithoutBuiltinTools`
  with `HostTool` declarations and does not call `engine.Complete`, so its
  host-plane path is unaffected.
- `README.md`, `README.zh-CN.md` and `internal/app/readme_test.go` name
  `v0.4.0`.

### Tests

- `go build ./...`, `go build ./engine/...`, `go vet ./...`,
  `go vet ./engine/...`, `go test -count=1 ./... ./engine/...`,
  `go test -race -count=1 ./... ./engine/...`, `GOWORK=off` builds and tests
  for both modules, `go mod tidy -diff` for both modules, and Windows/Linux
  cross-compiles are green.

## [0.8.3] - 2026-12-11

A patch release that upgrades the WoCA engine and fixes the three
settings-screen issues listed under Known Issues in v0.8.2. Remote
request-shape and query-time values no longer enter the build signature,
`profile` carries an IDX marker, and `exclude_hidden` becomes a real host
setting. The settings catalog grows from 60 to 61 fields. No embedding-domain
version changed, and a `.kbvec` file valid on v0.8.2 stays valid.

### Changed

- Upgrade `github.com/projanvil/woca/engine` from `v0.2.4` to `v0.3.0` in both
  modules. That release adds `ModelSpec`, `WithModelSpec` and the
  `DefaultAnthropic` / `DefaultOpenAI` presets, requires an explicit provider
  and model when a session has no host-owned chat model, introduces
  `SuperstepsPerRound`, and merges `reasoning_content` / `reasoning` kwargs into
  the stream replay. kbcli supplies its own model through `WithChatModel`, so
  the host-plane API it uses is unchanged.
- Both READMEs and `internal/app/readme_test.go` name `v0.3.0`.

### Fixed

- A remote index no longer reports INDEX STALE for `embed_prefix_query` or
  `embed_dialect`. The persisted build signature now records only the bytes
  that are chunked and the embedder identity. Remote model attributes remain in
  the header's `EmbedderVersion` domain, which `staleDescriptorFields` compares
  with the configured descriptor. `index.SignatureChanges` ignores the four
  remote-only keys that v0.8.2 and earlier wrote, so an existing index stays
  valid without a rebuild. `IndexAffectingChanges` still names `embed_dim` and
  `embed_prefix_document` as rebuild reasons when settings are saved.
- `profile` is marked index-affecting in the engine settings catalog. The
  settings screen now shows its IDX marker, matching the reindex prompt that
  `SaveSettings` and `config set` already issued on a tier switch.
- `exclude_hidden` is a host configuration field. It is editable through the
  settings screen and the CLI, reaches `engine.IngestOptions`, and is sealed
  into the build signature. Changing it prompts a reindex. Bilingual labels and
  the catalog golden are updated. The catalog now has 61 fields in 8 groups,
  still 25 of them numeric.

### Tests

- `engine/index/signature_remote_test.go` pins the absence of remote-only keys
  and the tolerance of legacy headers.
- `internal/config/index_signature_test.go` covers the host-side signature and
  the new `exclude_hidden` field. `internal/app/host_test.go` covers the
  ingest-options plumbing. The catalog golden, the bilingual-label test and
  the engine-catalog parity test are updated for 61 fields.
- `go build`, `go vet`, `go test -count=1`, `go test -race -count=1`,
  `GOWORK=off` builds and tests for the engine module, `go mod tidy -diff`,
  and Windows/Linux cross-compiles are green. Coverage is 77.3% in the root
  module and 85.9% in the engine module; every instrumented changed line is
  covered (17/17).

## [0.8.2] - 2026-12-11

A patch release that makes streaming answer text a property of the engine and
of the CLI, not of one intent route. `engine.Hooks.OnDelta` now carries the
answer of every intent and every deterministic fallback, and `kbcli ask`
writes those deltas to stdout as they arrive. The index format, the settings
catalog and the Go host API are unchanged.

### Added

- Streaming answer text is a property of the engine and of the CLI, not of one
  intent route. `engine.Hooks.OnDelta` delivers the answer of every intent
  (`direct`, `rag`, `quick_rag`, `deep_rag`) and of every deterministic
  fallback. The deltas after the `OnReset` calls rebuild `Outcome.Answer`.
- The direct route streams its completion through `ChatModel.Stream`. A model
  that cannot stream falls back to one `Invoke` and delivers the answer as one
  delta. New `agent.StreamWith` exposes the streaming completion helper.
- `kbcli ask` streams the answer to stdout in text mode by default. `--json`
  stays one envelope and `--no-stream` writes the answer in one write. The
  multi-knowledge-base path uses the same stream.
- `App.AskStreamHooked` and `app.AskManyWithHooks` are the host entry points
  that carry streaming hooks to the engine.

### Fixed

- A streaming generation that fell back to `Invoke` no longer leaves the live
  transcript empty. A provider whose result text differs from its deltas is
  reconciled with a reset and one final delta.
- A canceled request no longer prints a fallback answer from the headless CLI.

## [0.8.1] - 2026-12-11

A patch release that makes the WoCA engine the default at every layer and
upgrades `github.com/projanvil/woca/engine` from `v0.2.3` to `v0.2.4`. The
CLI and TUI already defaulted to `woca` in v0.8.0. The engine module and the
Go host API now agree with them.

### Changed

- The engine's zero-value `QueryOptions.Agent` now resolves to `woca`. A host
  that names no agent gets the WoCA engine host plane. `agent.NewAnswer` applies
  the same default. The settings catalog lists `woca` first and reports it as
  the default value.
- Upgrade `github.com/projanvil/woca/engine` from `v0.2.3` to `v0.2.4`. That
  release adds an explicit legacy SSE transport for MCP servers. It does not
  change the host-plane API kbcli uses.
- Both READMEs and `internal/app/readme_test.go` name `v0.2.4`.

### Fixed

- The engine integration tests that characterize the langchain streaming path
  now set `agent=react` explicitly. Two new tests pin the woca default at both
  the engine and the agent layer.

### Breaking Changes

- Go hosts that built `QueryOptions{}` or `agent.AnswerOptions{}` without an
  `Agent` field now get the WoCA graph. It calls `ChatModel.Stream` on every
  answer. Set `Agent: "react"` explicitly to keep the previous graph. The
  index format, the CLI command surface and `embed.Descriptor` are unchanged.

## [0.8.0] - 2026-12-10

A minor release that changes the default answer agent. `kbcli ask` and the TUI
chat window now run on the [WoCA engine](https://github.com/ProjAnvil/WoCA)
host plane (`github.com/projanvil/woca/engine v0.2.3`). The host still owns the
chat model, the retrieval tools, the grounding prompt and the citation ledger.
`react` and `deep` remain available through the `agent` setting. No embedding
domain changed, so a `.kbvec` file does not need a rebuild.

### Added

- `agent=woca`, backed by the WoCA engine host plane. The adapter in
  `engine/agent/woca.go` calls `RunWithMessages` with the complete host message
  slice, registers only `kb_search` and the filesystem tools through
  `WithoutBuiltinTools` and `HostTool(..., CatRead)`, and maps
  `WithStreamDeltas` events to `OnDelta` and `OnReset`.
- `AgentWoca` in the engine query options and `config.AgentWoca` in the host
  config. `validateQueryEnums` and `Config.Validate` accept the new value.
- The `agent` field of the settings catalog accepts `woca`. The CLI
  `config set` and `settings set` commands, the TUI settings screen and the
  catalog golden file stay in sync.
- `WithMaxToolRounds` maps the host's `max_iterations` onto the WoCA graph. A
  `max_rounds_reached` result becomes `*langgraph/types.GraphRecursionError`,
  so the existing `LimitReached` diagnostic keeps working.
- A stream-failure fallback: when `RetryStream` is set, a failed woca turn
  retries without stream hooks, matching the react agent behaviour.
- Eight unit tests for the woca backend: message validation, tool-round reset,
  recursion limits, model errors, empty streams, cancellation and both stream
  and non-stream answer paths.

### Changed

- **The default agent is now `woca`.** `config.Default().Agent` is `woca`;
  `react` and `deep` are still selectable. A config file with no `agent` key
  resolves to `woca` on load. Set `agent: react` to keep the previous graph.
- `langchain-golang` moves from `v0.15.0` to `v0.16.2` in both modules, as
  required by WoCA engine v0.2.3. `go test -race` and the live SSE adapter
  tests pass on the new version.
- Both READMEs describe the three ProjAnvil projects kbcli uses, and document
  the `agent` setting and `max_iterations`.
- The engine's `AnswerOptions.Agent` accepts `woca`. Its zero value still
  builds the legacy react graph, so Go hosts that set nothing keep their
  behaviour.
- New transitive dependencies from WoCA engine: `goquery`, `zerolog`,
  `golang.org/x/image`, `golang.org/x/sync`, `golang.org/x/time`,
  `cascadia` and `go-colorable`.

### Fixed

- The settings catalog no longer rejects the product's default agent. Before
  this release, `agent: woca` was the shipped default but `config set agent
  woca` and the TUI option list only knew `react` and `deep`.

### Upgrade notes

1. **No reindex is required.** v0.8.0 does not invalidate any embedding
   domain. Switching between `lite` and `pro` still needs one `kbcli reindex`.
2. **Keep the previous agent with `agent: react`** in `~/.kbcli/config.yaml`,
   or run `kbcli config set agent react`. The `react` and `deep` graphs are
   unchanged.
3. **Use a streaming-capable chat model.** The WoCA graph calls
   `ChatModel.Stream` on every answer. OpenAI-compatible and Anthropic
   adapters support it; a model that only implements `Invoke` must use
   `agent: react`.
4. **Pin the new engine version** with
   `go get github.com/ProjAnvil/kbcli/engine@v0.8.0`.
5. **Go hosts:** `AnswerOptions.Agent` now accepts `"woca"`. The zero value
   still selects the react graph; set the field explicitly to opt in.

### Tests

- `go build ./...`, `go vet ./...` and `go test -race -count=1 ./...` are green
  in both modules.
- Coverage: engine module 85.0%, root module 75.8%. The new
  `engine/agent/woca.go` reaches 94.1% statement coverage.
- New tests cover the woca stream and non-stream paths, malformed message
  slices, tool-round resets, recursion limits, model errors, empty streams,
  cancellation, the catalog golden file, the config selector and the query
  enum.

### Known limitations

- The WoCA graph is compiled once per `Ask`. Its startup cost is higher than
  the prebuilt react graph.
- The six single-turn completion stages (condense, translation, transform,
  LLM rerank, intent and direct answer) still call `model.Invoke` directly.
  They are not routed through the WoCA engine.
- `agent=woca` needs a streaming-capable model; see Upgrade notes.
- `embed_prefix_query` and `embed_dialect` do not change stored vectors, yet
  they are part of the build signature. Changing either can report INDEX STALE
  without a real need to rebuild.
- A `profile` switch prompts a reindex but has no IDX marker in the settings
  screen. It is not part of the build signature, so the banner is one-shot.
- `exclude_hidden` is index-affecting in the engine catalog but has no host
  field or signature entry (decision A6).
- `local_maxsim` needs token vectors. A remote embedder cannot provide them.
- Retrieval uses an exact brute-force scan with a full sort. ANN search and
  vector quantization are not implemented.
- Windows runtime behaviour has not been verified on real hardware.

## [0.7.0] - 2026-12-08

A minor release with a breaking Go engine API. `embed.Descriptor` becomes the
single source of model attributes. Remote embedding and remote rerank endpoints
are configured explicitly. The TUI keeps a snapshot of the effective settings,
so unsaved edits never change what is active.

### Added

- `embed.Descriptor` with `Provider`, `Ref`, `Dim`, `Domain`, `QueryPrefix`,
  `DocumentPrefix`, `MaxTokens`, `Precision`, `Provision`, `BaseURL`, `APIKey`,
  `Timeout`, `Client` and `Dialect`, exposed through `DescriptorOf` and
  `ValidateDomain`.
- Remote embedding over OpenAI-compatible, Cohere and TEI wire shapes, with
  eight new configuration fields: `embed_base_url`, `embed_api_key`,
  `embed_dim`, `embed_prefix_query`, `embed_prefix_document`, `embed_dialect`,
  `rerank_dialect` and `rerank_timeout_seconds`.
- Remote rerank dialects `cohere_v1`, `cohere_v2`, `tei` and `infinity`. TEI
  logits pass through a sigmoid. `RerankTimeout` defaults to 15 seconds and is
  independent of the query timeout.
- `engine.Probe`, plus `kbcli config test embed|rerank` and the TUI `t` key.
  A remote probe failure maps to exit code 5.
- `*retrieval.RerankError` with six failure kinds: config, canceled, timeout,
  transport, http and response. URLs and keys are redacted from non-2xx
  bodies, index headers, status output and logs.
- `config.EffectiveProfile` as the single profile normalizer. A remote embedder
  reads as `custom`; legacy `local` and `multilingual` aliases still resolve.
- An effective-settings snapshot in the TUI. Edits touch a draft only. Leaving
  and re-entering settings keeps unsaved edits; `ctrl+c` never writes them.
- `DisplayString` shows the built-in `intfloat/multilingual-e5-small` embed
  model under `pro` while the config keeps `embed_model` empty for signature
  compatibility.

### Changed

- `embed.Dim` now describes only the built-in width. Hosts read the width of a
  loaded model from `Descriptor.Dim`.
- `.kbvec` headers accept any `Dim`. `EmbedderVersion` is authoritative and
  remote domains use `remote:<ref>#d<Dim>#<Domain>`. Static attributes come
  from the header; credentials come only from `Options.RemoteEmbedders`.
- `IndexSignature` adds `embed_domain` only for `rembed`.
  `IndexAffectingChanges` gains `embed_dim`, both prefixes and `embed_dialect`.
- `internal/app/rootstore.go` opens a stored index with
  `index.NewFromPayload`, so no re-embedding happens on open.
- `ApplyProfile` clears eleven remote-only fields under `lite` and `pro`. The
  TUI and both CLIs refuse edits to them with a `profile=custom` hint.
  `custom` keeps them.
- Saving a change of effective profile now prompts a reindex. The banner is
  one-shot because `IndexSignature` has no `profile` key.
- A remote embedder forces `custom` and disables only
  `rerank_type=local_maxsim`. `lite` and `pro` stay selectable as the way out
  of a remote configuration.
- `AllowDownload` never gates remote inference. `remote` with `local_maxsim`
  is rejected by `Validate` and at search time. `Codes()` stays frozen at 17.
- The settings catalog grows to 60 fields in 8 groups, 25 of them numeric.
  Both READMEs are updated.

### Fixed

- A managed profile no longer leaves stale remote URLs, keys or model values
  after a switch back from `custom`.
- The settings screen no longer loses the effective configuration on `esc` or
  on `ctrl+c`. The snapshot stays unchanged until save.
- `pro` no longer shows `<empty>` for `embed_model`; it shows the model the
  engine loads.
- Remote rerank failures report a typed error and a stage instead of a raw
  transport error.

### Upgrade notes

1. **Go hosts must read model attributes from `embed.Descriptor`.** `embed.Dim`
   is no longer the width of a loaded provider. Use `DescriptorOf(p).Dim`.
2. **Supply credentials through `Options.RemoteEmbedders`.** Never put a URL or
   key in an index header, status output or log line.
3. **Use `EmbedQuery` and `EmbedDocuments` for asymmetric models.** Never call
   `Embed` or `EmbedBatch` directly on a neural provider.
4. **No reindex is required.** Neither v0.6.0 nor v0.7.0 invalidates embedding
   domains. A `.kbvec` file valid on v0.6.0 stays valid. Switching between
   `lite` and `pro` still needs one `kbcli reindex`.
5. **Remote users must select `profile: custom`.** Run
   `kbcli config test embed` and `kbcli config test rerank` before indexing.
6. **Pin the new engine version** with
   `go get github.com/ProjAnvil/kbcli/engine@v0.7.0`.

### Tests

- `go build ./...`, `go vet ./...` and `go test -race -count=1 ./...` are green
  in both modules.
- New tests cover descriptor validation, remote embedding and rerank dialects,
  typed rerank failures, probe error codes, profile transitions, managed-tier
  cleanup, effective snapshots and displayed model references.

### Known limitations

- `embed_prefix_query` and `embed_dialect` do not change stored vectors, yet
  they are part of the build signature. Changing either can report INDEX STALE
  without a real need to rebuild.
- A `profile` switch prompts a reindex but has no IDX marker in the settings
  screen. It is not part of the build signature, so the banner is one-shot.
- `exclude_hidden` is index-affecting in the engine catalog but has no host
  field or signature entry (decision A6).
- `local_maxsim` needs token vectors. A remote embedder cannot provide them.
- Retrieval uses an exact brute-force scan with a full sort. ANN search and
  vector quantization are not implemented.
- Windows runtime behaviour has not been verified on real hardware.

## [0.6.0] - 2026-12-06

A minor release with a breaking Go API. One `engine/model` component now
provisions both the embedder and the cross-encoder. The TUI starts a download
when settings are saved, and the full offline archive supplies every local
model without a second download.

### Added

- A unified `engine/model` component that downloads, verifies and reports both the embedder and the aikit cross-encoder, so an engine-only host can provision every model without the root product.
- `Options.ModelSpecs`, `EnsureModels`, `Engine.ModelStatus`, and kind-aware progress and state APIs, with a built-in downloader and a host override seam.
- TUI model provisioning on settings save. Startup stays available for settings changes. The focused model field shows the download size, `Save and download` starts provisioning, and progress stays visible in settings and chat.
- Full offline archives make both bundled model trees available without user selection, download, or copy. The bundled cross-encoder is used directly for `custom`+`aikit`; the `pro` profile rules are unchanged.
- `engine/model.KnownDownloadBytes` reports the approximate size of a selectable model, so the settings screen can show a download hint.
- `DOWNLOAD_FAILED` distinguishes a failed fetch from a missing model.

### Changed

- `Options.ModelFetch` now takes a `model.Spec` and reports `model.Progress`; `EnsureModel` is replaced by `EnsureModels`. Engine hosts must migrate.
- The root product dropped `internal/modelstore` and `internal/rerankmodel`; the CLI and TUI now use `engine/model`.
- Question submission stays blocked while a TUI model download runs. A failed download reports an error and produces no degraded answer. `esc` opens settings after a failure.
- `langchain-golang` is upgraded to `v0.15.0` in the root and engine modules.

### Upgrade notes

1. **Go hosts must update `ModelFetch`.** The new signature is
   `func(context.Context, model.Spec, func(model.Progress)) error`.
   `model.Spec.Kind` selects `model.Embedder` or `model.Reranker`.
2. **Replace `engine.EnsureModel` with `engine.EnsureModels`.** Build specs
   with `Options.ModelSpecs`, then call `EnsureModels`. `ModelProgress` is an
   alias of `model.Progress`.
3. **Handle `DOWNLOAD_FAILED`.** A fetch that starts and fails now has its own
   error code. A missing model keeps the previous code.
4. **No index rebuild is needed.** No embedding-domain version changed. A
   `.kbvec` file valid on v0.5.0 stays valid.
5. **CLI and TUI users see a new save label.** `s` in settings now means
   `Save and download`. If the selected model is missing, the download starts
   immediately. A failed download leaves the config saved and reports the error.
6. **Full archive users need no model download.** Both model trees are found
   beside the executable and used directly, independent of the active profile.

### Known limitations

- The embedder size hint is approximate. The downloader resolves its file list
  from the model manifest, so no fixed byte total exists before inspection.
- A failed TUI download drops the pending question. No degraded answer is
  produced. The user must retry or change the model.
- The bundled cross-encoder is `ms-marco-MiniLM-L-6-v2`, trained on English.
  `local_maxsim` needs an embedder with token vectors; the `lite` hash embedder
  does not provide them.
- `embed.Dim` remains fixed at 384. Models with 768 or 1024 dimensions are
  unusable.

## [0.5.0] - 2026-12-01

### Added

- A self-contained `github.com/ProjAnvil/kbcli/engine` module and `engine/enginetest`, so a Go host can run the same retrieval pipeline and strict matrix in its own repository.
- Public engine operations for indexing, status, search, grounded asking, model discovery and bounded multi-knowledge-base reuse.
- `kbcli status` and `kbcli model download`, with pinned, resumable and explicit model provisioning.
- Several `--dir` flags for `kbcli search`, `kbcli ask` and `kbcli reindex`, so one command searches or rebuilds more than one knowledge base.
- Line ranges and PDF pages on hits, the `deep_rag` intent mode and index format version 3.
- A standalone `eval/` project for IR datasets, metrics, baselines and gates.

### Changed

- kbcli is one engine with the TUI and the CLI as hosts; both READMEs now describe that positioning.
- `langchain-golang` is upgraded to `v0.14.4`.
- Version 1 and version 2 index files still load. A `.kbvec` file does not need a rebuild only because of the version-3 write format.
- `kbcli search --json` prints one JSON object with a `result` array instead of one object per line.
- Models live under `~/.kbcli/model/`, and commands no longer download them because a question was asked.
- Existing CLI and TUI test files remain unchanged except for added files.

### Fixed

- A symlinked root indexes its files instead of producing zero chunks.
- A build that produces zero chunks writes no index file.
- Strict `Ask` fails on a fallback in condense, translation, transform, retrieval or rerank instead of returning a degraded answer.
- `FSDeny` denies exact and descendant paths in `ls`, `glob`, `grep` and `read_file`, and reports `ToolDenied`.
- Streaming tool hooks no longer arrive before the preamble that requested them.
- `App.Close` cancels and waits for session background writers before it releases the engine.

## [0.4.1] - 2026-11-24

A product-tier rename and an offline packaging correction. Runtime profiles
become capability tiers (`lite` / `pro` / `custom`), `lite` becomes the default
for fresh installs, and the full offline archive finally ships the model the
full-feature tier actually needs.

### Added

- **Offline `pro` weights in the full archive.** Release archives now bundle
  `intfloat/multilingual-e5-small` (revision
  `614241f622f53c4eeff9890bdc4f31cfecc418b3`) under
  `model/rembed/intfloat--multilingual-e5-small/`, plus the legacy aikit
  cross-encoder. kbcli auto-detects the bundled rembed cache next to the
  executable and points `REMBED_CACHE` at it, so `pro` indexing and querying
  work with zero network access. Both model sets are pinned and verified
  against `assets/model.sha256` during the release build.
- **Profile aliases and migration.** `local` and `multilingual` remain
  accepted aliases for `lite` and `pro` in config files, workspace overrides
  and `kbcli config set`, and are rewritten to the canonical names on save.
  A config file with no `profile` key is pinned to `custom` on load so an
  existing installation keeps its previous rerank settings.
- **Tests** for tier enforcement, alias canonicalization, legacy-config
  migration, offline bundle detection, incomplete/unsafe bundle rejection and
  the bundled model's cache configuration.

### Changed

- **Profiles are product tiers.** `profile` now accepts `lite`, `pro` and
  `custom`. `lite` replaces `local` and `pro` replaces `multilingual`. The
  names describe capability rather than implementation: `pro` also improves
  same-language conceptual recall, and it is deliberately not called `full`
  because `full` is the name of the offline release archive.
- **`lite` is the default for fresh installs.** It downloads nothing and
  starts with reranking disabled. `pro` still forces `rembed`, hybrid
  retrieval, a wider candidate pool and token-level MaxSim reranking;
  `custom` still keeps manual combinations.
- **Bilingual README guidance.** Both READMEs now document the tier names,
  the default, the upgrade path, the offline archive layout and the corrected
  settings catalog counts (52 fields in 8 groups).
- **Release workflow.** The model download step fetches both model sets in
  one pinned, checksum-verified step and stages them into every full archive.

### Fixed

- **The full archive shipped the wrong model.** It previously contained only
  the English-only `cross-encoder/ms-marco-MiniLM-L-6-v2` aikit reranker,
  which no productized tier uses by default, and omitted the multilingual
  embedding model that `pro` requires. Air-gapped `pro` installs were
  therefore impossible.
- **Stale README statements.** The settings catalog counts and the
  "reranking is on by default" claim had not been updated for the settings
  redesign and the new default tier.

### Upgrade notes

1. **Fresh installs start on `lite`.** No config change is needed; reranking
   is off and no model is downloaded. Run `kbcli config set profile pro` and
   `kbcli reindex` to switch to the full-feature tier.
2. **Existing configs are preserved.** A `config.yaml` without a `profile`
   key loads as `custom`. A config with `profile: local` or
   `profile: multilingual` resolves to `lite` or `pro` automatically. The
   canonical name is written on the next save.
3. **Switching tiers changes the embedding domain.** Moving between `lite`
   and `pro` requires one `kbcli reindex`; query-time knobs do not.
4. **Offline users should re-download the full archive.** Older full
   archives do not contain the `pro` weights. Alternatively set
   `REMBED_CACHE` to a directory containing
   `intfloat--multilingual-e5-small/`.

### Known limitations

- `pro` weights are ~450 MB, so a full archive is substantially larger than
  the normal binary. The same weights are duplicated in each per-platform
  archive.
- `custom` + `aikit` still downloads the English-only cross-encoder on first
  use unless the full archive is used; it is not the recommended tier for
  multilingual corpora.
- `embed.Dim` remains fixed at 384, so 768/1024-dimension models are unusable.

## [0.4.0] - 2026-11-24

A minor release that makes multilingual retrieval a first-class supported
workflow. It adds retrieval profiles with enforced settings, local token-level
reranking through the existing embedder, automatic KB language detection,
translation on quick-RAG routes, and a headless `kbcli ask --json` command for
agent and tool callers. The settings screen now places profile, embedding and
rerank controls on one page and moves LLM credentials to their own sidebar.

### Added

- **Retrieval profiles.** `profile` accepts `local`, `multilingual` and
  `custom`. Profiles force a supported embedder/rerank/translation stack and
  record each forced change with a reason. `custom` is the default and keeps
  pre-v0.4.0 behaviour.
- **Local MaxSim reranking.** `rerank_type: local_maxsim` uses token vectors
  from the active `rembed` model to rescore candidates. No second model, no
  external rerank service and no token vectors stored in the index.
- **Headless answers.** `kbcli ask <question>` answers without the TUI.
  `--json` emits a stable envelope with the answer, hits, profile, intent,
  detected query language, KB language, translation diagnostics and degraded
  status. `--explain` sends retrieval diagnostics to stderr.
- **Stable exit codes.** `0` success, `2` config error, `3` no index, `4` LLM
  failure and `5` retrieval failure.
- **Automatic KB language detection.** `kb_language: auto` now uses chunk-level
  majority voting instead of raw character counts, so identifier-heavy code
  samples no longer misclassify a Chinese corpus. Chunk metadata keys
  `language` and `lang` are honoured when present.
- **Query translation diagnostics.** `CondenseMeta` and `AnswerMeta` expose
  query language, KB language and translated search query. The TUI and
  headless JSON both surface them.
- **Tests.** New coverage for profile enforcement, local MaxSim reranking,
  quick-RAG translation, corpus language voting and headless command wiring.

### Changed

- **Quick RAG no longer skips translation.** It still skips condensing and
  query transforms, but cross-language alignment now runs for simple
  definitional questions.
- **Reranking uses the translated query.** After translation, candidates are
  reranked with the same language used for evidence search, avoiding a return
  to the original query-language bias.
- **Settings layout.** The first sidebar is now `Profile & Models`. It shows
  the effective profile summary and policy notes. A separate `LLM` sidebar
  holds `chat_provider`, `api_key`, `base_url` and `model`.
- **Bilingual README guidance.** Both READMEs document profile selection,
  headless usage and warm latency/recall trade-offs between `local` and
  `multilingual`.

### Fixed

- English queries against Chinese knowledge bases no longer default to an
  unrelated high-score PDF for definition-style questions. In the measured
  corpus, Chinese and English variants of "system design" now return the same
  top five chunks.
- Mixed-language queries such as `what's 系统设计` are detected as English,
  translated to the KB language and reranked consistently.
- Policy-forced settings are re-applied after workspace overrides are merged,
  so a workspace cannot silently break a selected profile.

### Upgrade notes

- No index invalidation is required for existing indexes. Switching from
  `local` to `multilingual` changes the embedder and therefore requires
  `kbcli reindex` once.
- Existing configurations without `profile` keep `custom` behaviour. Set
  `profile: multilingual` explicitly to opt into the new enforced stack.
- `kbcli config keys` now reports 52 fields in 8 groups.

## [0.3.1] - 2026-11-22

A patch release that corrects the neural embedder's retrieval-domain contract
and enables hybrid retrieval by default. It also adds a dependency-free
evaluation command and machine-readable search output. **`rembed` indexes are
invalidated**: run `kbcli reindex` once after upgrading. Indexes built with the
default `local` embedder are unchanged.

### Fixed

- **Asymmetric e5 prefixes.** `rembed` previously prepended `"query: "` to
  both queries and documents. The e5 family is trained with `"query: "` on
  queries and `"passage: "` on documents; using one prefix for both sides
  puts documents in the query representation space and silently degrades
  recall. `EmbedQuery` and `EmbedDocuments` now apply the correct side through
  an optional `QueryPrefixer` capability, and `CountForEmbedding` counts the
  document-side prefix.
- **Stale index detection.** `rembedVersion` now carries a domain version
  (`#v2`), so `loadStore` rejects indexes built with the old symmetric prefix
  instead of comparing incompatible vectors. `IndexSignature()` records
  `embed_domain` for neural providers only, and `IndexSignatureChanges` now
  reports every differing key, including derived keys such as `chunker` and
  `embed_domain` that have no editable setting.
- **Neural model memory.** `rembed.Load` now uses `WithInt8()` weight-only
  quantization, cutting weight traffic about 4x with cosine >= 0.999 against
  fp32. rembed falls back to fp32 on CPUs without AVX2+FMA. No new dependency
  and no change to binary size.

### Changed

- **Hybrid retrieval is the default.** `retrieval_method` now defaults to
  `hybrid`, which fuses dense vectors with BM25 by weighted RRF before
  reranking. `vector` and `bm25` remain available for single-channel
  workloads. This is a query-time change: no re-index is required for
  `local` indexes, and the BM25 index is still built lazily on first use.

### Added

- **`kbcli eval`** runs a deterministic self-retrieval smoke test over indexed
  chunks. It reports `recall@1`, `recall@k`, MRR and p50/p95 query latency,
  and accepts `--samples`, `--top-k` and `--json`. It needs no API key, no
  labelled data and no model download, so it can run in CI. Queries are
  generated from chunk bodies, so recall is optimistic by design: use it to
  detect regressions between configurations, not to claim answer quality.
- **`kbcli search --json`** prints ranked hits as a stable JSON array with
  `rank`, `score`, `source`, `heading`, `body` and `id`, for tool consumers.
- **Tests** for the prefix capability, the rembed domain version and the
  store's end-to-end query/document prefix wiring.

### Upgrade notes

1. **Users of `embedder: rembed` must rebuild once.** Run `kbcli reindex` in
   the workspace, or type `:reindex` inside the TUI. The loader rejects an old
   `.kbvec` with a clear message. The old file stays on disk and is ignored.
2. **Users of the default `local` embedder need no action.** Its vectors,
   version (`local-v1`) and build signature are unchanged.
3. **Review the retrieval default.** Workloads tuned for `vector` can restore
   the previous behaviour with
   `kbcli config set retrieval_method vector`.
4. **Establish a baseline.** Run `kbcli eval --samples 50` before and after
   changing retrieval settings so recall changes are measurable.

### Known limitations

- The default `local` embedder is still a zero-dependency hashing model. It
  remains the largest recall bottleneck; `embedder: rembed` is opt-in.
- `rembed` int8 weight quantization can fall back to fp32 on CPUs without
  AVX2+FMA. Vectors then differ slightly across machines, so a `.kbvec`
  built on one host should be rebuilt on a host with a different CPU feature
  set when exact reproducibility matters.
- The vector width is still fixed at 384. Models with 768 or 1024 dimensions
  are not usable yet.
- `chunk_size: 4000` is a rune cap, while the default neural model accepts
  about 512 tokens. `capPassagesByTokens` hard-splits over-long sections, so
  the rune cap has little effect for `rembed` users.
- `Chunk.Metadata` is still never populated, and retrieval has no metadata
  filter. `kbcli eval` is a self-retrieval smoke test, not a question-answer
  benchmark.
- Retrieval still uses an exact brute-force scan with a full sort. An ANN
  index and vector quantization are not implemented.
- `read_file` can read any text file inside the workspace, including `.env`
  style secrets. Its results are not numbered with `[n]`.
- The boot and reindex full-screen modals still accept only `ctrl+c`.
- Windows runtime behavior has not been verified on real hardware.

## [0.3.0] - 2026-11-22

The second feature release. It adds a first-run API key wizard, per-extension
chunking, a production-grade retrieval pipeline, cancellable streaming with a
per-tab spinner, read-only workspace tools and a rewritten grounded system
prompt. It also upgrades the agent SDK. **Existing `.kbvec` indexes are
invalidated**: run `kbcli reindex` once after upgrading.

### Added

- **First-run API key wizard.** A full-screen TUI wizard collects
  `chat_provider`, a masked `api_key`, `base_url` and `model` before chat.
  Saving validates the config, runs a 5-second HTTP probe against the endpoint
  (any HTTP response counts as reachable), persists `~/.kbcli/config.yaml`, and
  rebuilds the agent, retriever and session so the new key takes effect without
  a restart. `ctrl+s` skips it and records `setup_done: true` for offline use.
  A failed probe only produces a warning; the config is still saved.
- **Per-extension chunking.** `internal/ingest` now uses a `Strategy` interface
  and a `Registry` that selects a splitter by file extension: Markdown headings
  for `.md` / `.markdown` / `.mdx`, plain-text recursive split for `.txt` /
  `.text`, row groups for `.csv`, HTML headings for `.html` / `.htm`, pages for
  `.pdf`, and converted Markdown sections for `.docx`. `chunk_strategy: fixed`
  restores the legacy single-size splitter for every format.
- **New settings.** `section_size` (default 1000 runes) caps one structured
  section, `chunk_strategy` (`auto` | `fixed`) selects the chunker, and
  `candidate_k` (default 40) widens the pre-rerank candidate pool. `setup_done`
  is persisted but hidden from the settings catalog. The catalog is now 49
  fields in 7 groups, 23 of them numeric.
- **Production RAG fixes.** Retrieval fetches `candidate_k` candidates, recalls
  the original question alongside a condensed rewrite with weighted RRF,
  normalizes and re-sorts reranker scores, and applies `min_score` after
  reranking. A shared citation ledger numbers the grounded prompt and
  `kb_search` results consistently, and each citation is a separate budget part
  so trimming never cuts an `[n]` marker. Empty or failed retrieval now returns
  an explicit refusal; `AnswerMeta.Degraded` / `Reason` surface degradation in
  the TUI status line.
- **Read-only workspace tools.** The ReAct agent now receives `ls`,
  `read_file`, `glob` and `grep` alongside `kb_search`. All four are scoped to
  `Store.Root()`: absolute paths, `..` traversals and symlinks escaping the
  workspace are rejected, binary files are refused, and results are capped at
  200 entries, 64 KiB per read and 100 grep matches. No write tool is exposed.
- **Cancellable streaming.** One cancellable context now spans the whole
  post-`enter` pipeline (intent classification, retrieval, reranking and
  generation). `esc` cancels it; a per-request generation drops late delta,
  reset and done messages so a cancelled answer never reappears. The thinking
  indicator is an animated braille spinner with an `esc to cancel` hint, and
  tool-round preambles are cleared from the live transcript via `StreamHooks`.
  `chat.cancelled` and the revised `chat.thinking` are bilingual.
- **Streaming API surface.** `agent.StreamHooks` / `HookedStreamAnswerer`
  expose `OnReset` so a ReAct tool-round preamble never reaches the answer.
  `askWithContext` builds a command from a model-owned context, and
  `answerResetMsg` / `thinkingTickMsg` / `spinRunning` drive the live
  transcript, the shared spinner chain and stale-message filtering in the TUI.
- **Per-tab spinners.** One shared spinner tick chain is driven by
  `anyWindowBusy()` instead of the active window's state, so switching to an
  idle tab never freezes a background request's animation. `tabBarView`
  reserves one fixed cell per tab for the rotating frame (blank when idle),
  keeping the bar width constant when requests start or finish. `spinRunning`
  prevents duplicate chains when several tabs generate at once.
- **Tests and i18n.** New coverage for the wizard, runner rebuild, strategy
  registry, candidate widening, post-rerank threshold, context expansion,
  original-query recall, citation-safe trimming, short-question routing,
  index invalidation, filesystem-tool path confinement, tool-round filtering,
  cancellation, stale-message dropping and spinner frames. All new UI strings
  are bilingual with parity tests.

### Changed

- `chunk_size` now caps **plain-text chunks only**; structured formats are
  capped per section by `section_size`. `IndexSignature()` additionally records
  `section_size`, `chunk_strategy` and the `per-ext-v1` chunker version.
- Short ASCII questions such as `why?` no longer route to `direct`; they reach
  the knowledge base instead of silently bypassing grounding.
- `bm25_top_k` is relabelled "BM25 candidate K"; `candidate_k` is now the broad
  query-time pool and does not invalidate the index.
- **Defaults raised.** `max_iterations` 8 → 50 so multi-step tool loops no
  longer trip `graph: recursion limit (8) exceeded`; `context_max_chunk_chars`
  800 → 1600 so each injected citation carries roughly twice the context
  (6 hits × 1600 runes stays inside the 16000-rune budget).
- **System prompts rewritten.** `SystemPrompt`, `SystemPromptZh` and the
  bilingual `prompt.system_*` strings no longer tell the model to recite
  evidence. They define instruction priority, treat retrieved text as
  untrusted, require synthesis across passages, describe the read-only tool
  policy, keep `[n]` citations, and specify gap handling. `systemPromptFor`
  selects the agent-level prompt from the configured language.
- Both READMEs document the wizard, the per-extension strategy table, the
  revised chunk-size semantics and the updated field counts.
- `esc` no longer quits the chat screen. While a request runs it cancels that
  request; while idle it is a no-op, so an accidental second `esc` after a
  cancel cannot exit the app. `q`, `:q` and `ctrl+c` remain the quit keys.
- **Dependency upgrade.** `github.com/projanvil/langchain-golang` moves
  `v0.14.1` → `v0.14.3`. v0.14.2 is an additive Python-parity batch (new
  retrievers, compressors, formatters and output parsers) and v0.14.3 fixes
  its CI; neither changes any API kbcli imports. `go mod tidy` promoted
  `github.com/muesli/termenv v0.16.0` from indirect to direct because
  `internal/tui/theme_quit_test.go` imports it.

### Fixed

- `context_expand` neighbours are no longer discarded by the final `take(k)`;
  primary hits are taken first, then neighbours are appended and capped.
- Reranker scores are normalized (`sigmoid` for `aikit` logits, clamp for
  cross-encoder relevance) and the hits are re-sorted, so reranking actually
  changes the order and `min_score` is comparable to the displayed score.
- A failed query transform now falls back to the original question, not the
  rewritten one.
- `Ask` no longer hides retrieval and LLM failures; degradation is reported
  instead of polluting the session with fallback text.
- Grounded prompt and `kb_search` no longer use two independent `[n]` numberings.
- **Streaming is no longer a broken half-path.** `streamAnswer` now keeps only
  the last model round that produced no tool calls (detected from
  `StreamModelEnd.ToolCalls` and `StreamToolStart`), so a ReAct preamble never
  leaks into the answer. An upstream `context.Canceled` terminal event no
  longer forces a redundant `Invoke` when final text is already available,
  while a real caller cancellation is propagated instead of resurrecting a
  discarded answer. A cancelled run never writes a fabricated fallback answer
  or an assistant turn into session memory.

### Upgrade notes

- Existing `.kbvec` indexes are **invalidated** by the new chunker version and
  signature fields. Run `kbcli reindex` (or `:reindex`) once after upgrading;
  no compatibility shim is provided.
- The first launch opens the API key wizard. Configure `api_key` beforehand or
  press `ctrl+s` to stay offline.

### Known limitations

- The default embedder is still a zero-dependency hashing model rather than a
  semantic vector model; it remains the largest recall bottleneck.
- Retrieval still expands to adjacent chunks of the same file, not to sibling
  files in the top hit's directory.
- Windows runtime behaviour is still unverified on real hardware.

## [0.2.0] - 2026-11-22

The first feature release after 0.1.1. Highlights: streaming answers, an
Emacs-style `ctrl+x` multi-window TUI with a tab bar, in-TUI boot and reindex
screens, intent routing with a local cross-encoder reranker on by default,
and Anthropic chat support. See the
[release notes](https://github.com/ProjAnvil/kbcli/releases/tag/v0.2.0) for
the full narrative and upgrade guide.

### Added

- **Streaming answers.** `agent.StreamAnswerer` adds `AskStream`, which
  consumes `StreamEvents` from the `langchain-golang` fork and forwards
  `model_delta.Text` deltas to the TUI as they arrive. Text renders
  incrementally, the busy spinner is hidden while streaming, and conversation
  history is written exactly once when the stream completes. A stream error
  or an empty stream fails open to the existing `Ask` path.
- **Multi-window chat.** `ctrl+x` is a window prefix following the Emacs `C-x`
  convention: `ctrl+x t` opens a window, `ctrl+x n` / `ctrl+x p` move between
  them, `ctrl+x 0`...`ctrl+x 8` jump to a numbered window, `ctrl+x x` closes
  the current window, and `ctrl+x w` opens a toast-style picker with up/down
  navigation, enter to switch and esc to cancel. The prefix times out after
  750 ms and keys pressed after it never reach the text input.
- **Browser-style tab bar.** One fixed row above the help line lists all
  windows and highlights the active one. New windows extend the bar to the
  right; the input row, tab bar and help row never shift.
- **Isolated per-window state.** Each window keeps its own transcript,
  evidence, input, viewport, focus, stream state, `agent.Answerer`, evidence
  sink and session memory (`root#window-N`). Background answers are routed
  back to the window that asked the question, not the visible one.
- **TUI boot screen.** First-run provisioning of the managed reranker model
  happens inside the TUI: ASCII wordmark, byte-level progress bar, phase and
  file labels, and an error view. Chat stays blocked until it completes.
- **`reindex` in-screen view.** Reindex reuses the boot-screen layout with a
  file-level progress bar, phase and current-file labels, and a persistent
  error view. Chat input stays blocked for the whole run.
- **`bubbles/key` bindings.** Chat bindings now use `key.Binding` and
  `key.Matches` with a `help.KeyMap` implementation; `ctrl+c` is a shared
  global quit binding available before the model exists.
- **Bilingual strings** for every boot, reindex, window, picker and key-help
  label in English and Simplified Chinese, with parity tests.
- **Tests** for the boot screen, reindex view, streaming (agent and TUI),
  multi-window answer routing, window picker, tab bar, prefix timeout and
  managed model provisioning.
- **Docs**: keyboard shortcuts and windows sections in both READMEs, plus
  updated boot, rerank and install instructions.

### Changed

- Reranking is on by default with the local `aikit` cross-encoder
  (`rerank_enabled: true`, `rerank_type: aikit`,
  `rerank_model: ms-marco-MiniLM-L-6-v2`). First run downloads five model
  files (~92 MB) into `~/.kbcli/model/` via the boot screen; setting
  `rerank_model_path` uses an external local model and skips it.
- Startup model provisioning moved from the CLI to the TUI. The CLI no longer
  writes progress lines to stderr before the alternate screen starts.
- Chunk defaults now follow LangChain (`chunk_size: 1024`,
  `chunk_overlap: 200`) and `rembed` input tokens are capped. Changing either
  chunk setting invalidates existing indexes and shows INDEX STALE.
- `chat_provider` selects `openai` (Chat Completions) or `anthropic` (Messages
  API), with a protocol-appropriate default `base_url` fallback for the
  official Anthropic API.
- Porto-derived intent routing (`off` / `binary` / `adaptive`) picks
  `direct`, `quick_rag` or `deep_rag` before retrieval; an unusable classifier
  falls back to keyword rules. Five new settings: `intent_mode`,
  `intent_provider`, `intent_api_key`, `intent_base_url`, `intent_model`.
- The TUI theme now follows the terminal background (OSC 11 / `COLORFGBG`);
  `:q` quits; `ctrl+]` toggles the evidence pane for full-width chat; chat
  messages wrap to the chat pane width.
- Markdown ingestion strips headings so they are not duplicated into chunk
  bodies; reindex runs as a blocking modal with progress.
- Full offline release archives (names containing `full`) bundle the binary
  and all five model files; each release also uploads `checksums.txt`.

### Fixed

- Long chat lines no longer disappear beneath the evidence pane; they wrap to
  the pane width.
- Opening a new window no longer leaves a frozen duplicate input box or
  pushes the tab bar down a row: `App.NewWindow` no longer writes to stderr
  while the alternate screen is active, and the bottom layout reserve is
  fixed at six rows.
- `TestMinScoreAndContextExpand` no longer depends on whether the reranker
  model is present locally: it disables the now-default reranker and compares
  the expanded chunk against its parent's score.

### Removed

- `internal/cli/progress.go` and its test. The console percentage progress
  printer is dead code now that the TUI owns model and reindex progress.

### Upgrade notes

- Existing `.kbvec` indexes are stale after the chunk-default change. Run
  `kbcli reindex` (or `:reindex` in the TUI) once after upgrading.
- The first launch downloads ~92 MB of reranker model files. Use a `full`
  release archive, or set `rerank_model_path` to a local model directory, to
  stay fully offline.
- Scripts that parsed the old stderr progress line will no longer see it;
  progress is rendered inside the TUI.

### Known limitations

- Windows runtime behaviour is still unverified on real hardware; only
  cross-compilation and static checks were performed.
- Retrieval expands to adjacent chunks of the same file (`context_expand`),
  not to sibling files in the top hit's directory. Directory-level synthesis
  is not implemented yet.

## [0.1.1] - 2026-11-22

### Changed

- The Go module path now matches the GitHub organisation casing
  (`github.com/ProjAnvil/kbcli`); `go install github.com/ProjAnvil/kbcli/cmd/kbcli@v0.1.1`
  is the documented remote install.
- `kbcli version` now reports the installed module version for binaries
  installed with `go install pkg@version`, while Makefile `-ldflags` injection
  still takes precedence.

### Added

- A GitHub Actions release workflow cross-compiles darwin/amd64, darwin/arm64,
  linux/amd64, linux/arm64 and windows/amd64 binaries and uploads them as
  release assets on every `v*` tag push.

## [0.1.0] - 2026-11-21

### Added

- Single-file `.kbvec` vector index with a magic header, embedder-domain
  isolation, and atomic writes; legacy `.kbcli.kbvec` files remain loadable.
- Zero-dependency in-process hashing embedder by default and an optional
  pure-Go `rembed` embedder; both are 384-dimensional.
- OpenAI-compatible Chat Completions backend with a deterministic extractive
  fallback, so chat and search work offline.
- Porto-derived retrieval pipeline: vector, BM25, weighted-RRF hybrid,
  reranking, query transforms (HyDE, multi-query, decomposition, step-back),
  query condensation, plus `min_score` and `context_expand`; every
  LLM-dependent stage fails open.
- Bilingual English / Simplified Chinese TUI with a two-pane chat view, a
  master-detail settings screen, and per-workspace session facts with history
  compaction.
- Global `~/.kbcli/config.yaml` plus sparse per-workspace `settings.json`
  overrides, with an INDEX STALE banner driven by a version-2 build signature.
- Cobra commands `index`, `reindex`, `update`, `config`, `settings`, `search`,
  `version`, and in-TUI commands `:reindex`, `:update`, `:settings`, `:stale`,
  `:clear`, `:help`, `:index`.
- All filesystem paths use Go standard-library helpers; the tree cross-compiles
  for Windows, macOS, and Linux. The Windows runtime has NOT been verified on
  real hardware.
- `:index` requires a two-step directory confirmation backed by a bounded
  read-only preflight (20,000 files / 12 levels) whose risk grading protects
  home and system roots.

### Changed

- Startup no longer auto-indexes, no longer walks parent directories, and
  performs no directory walk at all; indexing is strictly on demand.

---

This is the first public release, so there are no prior entries.
