# Engine API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `github.com/ProjAnvil/kbcli/engine` the one public engine for indexing, status, search and grounded asking; move the CLI and the TUI onto it as hosts; give kbcli explicit model management; ship as `v0.5.0`.

**Architecture:** One pipeline. The pipeline packages under `internal/` stop depending on `config.Config` and take plain option structs; `engine` is a thin public facade over them that maps exported types onto internal ones and owns the embedder cache, the loaded knowledge bases, job coordination and model provisioning. `internal/app` becomes a host: it maps `config.Config` to engine options, supplies the chat model it builds itself, keeps the TUI's session memory, and adapts `engine.Ask` back onto the `agent.Answerer` interfaces the TUI consumes.

**Tech Stack:** Go 1.27.4, langchain-golang v0.14.4, rembed, aikit, cobra, bubbletea. Standard library only for the API golden tool and the model downloader.

**Spec:** `docs/specs/2026-11-25-engine-api-spec.md`. **Spec §19 holds the owner's rulings of 2026-11-28; where §19 and the rest of the spec disagree, §19 wins.** Executors read the spec section named in each task.

**Plan files:**

| File | Covers |
|---|---|
| `contract.md` | The exported `v0.5.0` surface and the new CLI surface: every type, function, constant and JSON shape the tasks must produce |
| `phase-0-baselines-and-fixes.md` | Spec §14 phase 0 (6 tasks) |
| `phase-1-engine-core.md` | Spec §14 phase 1 (12 tasks) |
| `phase-2-outcomes-and-strict.md` | Spec §14 phase 2 (6 tasks) |
| `phase-3-revisions-and-hygiene.md` | Spec §14 phase 3 (7 tasks) |
| `phase-3b-model-management.md` | Spec §19 ruling 12: model management (5 tasks) |
| `phase-4-multi-kb-search.md` | Spec §14 phase 4 (5 tasks) |
| `phase-5-locations-format-docs.md` | Spec §14 phase 5 (4 tasks) |

45 tasks plus the module split from spec §20 ruling 16. Phase 6 (`local_maxsim` token-vector cache, build-time curve) is not in this plan.

## Global Constraints

Every task's requirements include this section.

- Scope is spec §14 phases 0 to 5 plus model management (spec §19 ruling 12) and the nested module split (spec §20 ruling 16). Phase 6 is not done. No `kbcli serve`, no wire protocol, no MCP surface, no source-file indexing.
- There is one pipeline. Hosts get no second, thinner path. `internal/app`, `internal/cli` and `internal/tui` call the same `engine` package a host calls. The nested `engine` module is self-contained and never requires the root product module.
- Under `PolicyStrict` no fallback is reachable. A stage that did not run as configured fails the call.
- No exported `engine` type carries a `~/.kbcli` path, an environment variable name or a YAML tag.
- `engine`, `engine/enginetest` and everything in their import closure must not import `internal/config`, `internal/settings`, `internal/rerankmodel`, `internal/tui` or `gopkg.in/yaml.v3`. The `engine` package itself must not import `internal/i18n`.
- Nothing in that closure calls `os.Setenv`, `os.Unsetenv`, `os.Exit`, writes to `os.Stdout` or `os.Stderr`, or calls `os.Executable`. The engine opens a network connection on one of three host-authorized paths: a model download behind `Options.AllowDownload`; a `cross_encoder` rerank against a `RerankBaseURL` the host passed; or remote embedding against a descriptor the host registered in `Options.RemoteEmbedders`.
- The engine keeps no conversation memory and never records an embedder anywhere but in the index file.
- TUI and CLI behaviour is unchanged except what spec §19 rules: `search --json` is one object; `ask`, `search` and `reindex` take several `--dir`; commands stop downloading models on demand; zero chunks writes no file. **No existing file under `internal/cli/*_test.go` or `internal/tui/*_test.go` is modified or deleted** (checked 2026-11-28: none of them pins the status lines or the `search --json` shape); new test files there are allowed.
- Search and Ask read only a published revision. `Update` and `Index` build the next revision off to the side, write it to disk, then swap it in. One writer per knowledge base. A rebuild replays the updates applied while it ran before it publishes.
- A search over several knowledge bases returns one list in global order; one rerank decides the order. Each knowledge base is searched with the embedder recorded in its own file.
- Code, comments and test assertion messages are in English.
- Commit after every task on branch `feat/engine-api`. Conventional commits in the style of the history (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`; lowercase; no scope).
- Never push, tag, open a pull request or merge.
- Dependency floors: `github.com/projanvil/langchain-golang v0.14.4`, `github.com/rostamlabs/rembed v0.3.0` unchanged.
- If the spec (read with §19) and the code disagree, or a task hits a gap this plan does not cover: stop and report. Do not change the spec's direction.
- If an existing test under `internal/cli` or `internal/tui` would have to change to make a task pass: stop and report.

## Phase gate

Run at the end of every phase, in the checkout root. All must pass before the next phase starts. When the nested engine module exists, run the test and vet commands in both modules; `go.work` makes the root `./...` include the engine module.

```sh
make fmt vet race test
git diff --name-status v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go'   # only added (A) files may appear
while read -r os arch; do GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build ./... && echo "ok $os/$arch"; done <<'EOF'
darwin amd64
darwin arm64
linux amd64
linux arm64
windows amd64
EOF
go test ./engine/ -run TestAPIGoldenMatches                         # from phase 1 on
go test -race ./engine/... -run 'Concurrent|Race|During|Swap|CatchUp'  # from phase 3 on
```

Run `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset, so the no-model path is what the gate tests. The cross-compile loop uses `while read` on purpose: it runs under bash and zsh (a `set -- $spec` loop does not split the word under zsh and fails all five targets).

Then update two records and commit them as `docs: record <phase> gate`:

1. **§13 checklist.** Tick the items this phase delivered in the table below, naming the test that pins each.
2. **§12 baselines.** Re-run the benchmarks in `docs/perf/baselines.md` and append the numbers for this phase. No number may regress by more than 20% against the phase 0 baseline without a note explaining why. `pro` rows run only when the model is present at `~/.kbcli/model/rembed/intfloat--multilingual-e5-small/`; otherwise write `not measured: model absent`. Compare `pro` rows on the minimum of five runs, taken in phase 0's order (the build benchmark last): a run straight after the three builds measured a rerank median 24% above the recorded one, as much as the gate itself.

The five cross-compile targets are the ones `.github/workflows/release.yml` builds. `README.md` lists three and `ci.yml` two; the spec's "five targets" is the release set.

## Architecture decisions

These follow from the spec and from §19. Each is overridable; a change here changes the tasks that name it.

**A1. The pipeline is policy-free; the engine enforces the policy.** Every stage keeps today's fail-open behaviour and reports how it ran (`Configured`, `Ran`, `Err`). `engine.Ask` and `engine.Search` inspect the reports: under `PolicyLenient` they derive the outcome status; under `PolicyStrict` the first stage that did not run as configured becomes an `*engine.Error`.

**A2. Option structs live in `engine`; internal packages get narrow settings structs.** `engine.QueryOptions` is the one full struct. Inside `engine` it is mapped to `retrieval.Settings` and `agent.AnswerOptions`. `internal/config` maps `Config` to the engine types; it imports `engine`, never the reverse.

**A3. A boolean whose default is on is a `*bool`.** `CondenseEnabled` defaults to on, so a plain `bool` cannot express "off" when a zero value means the default. `engine.Bool(b)` returns the pointer.

**A4. The profile rules are written once.** `engine` holds the rules and returns typed `ForcedReason` values. `config.ApplyProfile` calls it and adds the English sentences the TUI shows.

**A5. Index format v3 is introduced in phase 1, not phase 5.** `SourceTag` is stamped "into the index header", which needs a header field. Phase 5 adds the chunk line-range fields and the format tests.

**A6. A v0.4.1 index is not stale under v0.5.0.** The build signature gains `exclude_hidden=true` only when the option is on, and a missing key reads as `false`.

**A7. Per-answer state exists from the moment `engine.Ask` exists; none of it is memory.** The engine holds nothing between calls. The conversation-scoped pieces a TUI window needs (the sticky answer language, session memory) stay in the host: `AskRequest.ActiveLang` and `AskRequest.Context` go in, `Outcome.ActiveLang` comes out, and `internal/app` runs the session store itself.

**A8. BM25 belongs to the revision and is patched, not rebuilt (phase 3).** An `Update` clones the postings map shallowly and copies only the slices of terms the changed documents touched. A full `Index` builds postings from scratch. `bm25_k1` and `bm25_b` are applied at search time.

**A9. Each knowledge base is searched with the embedder recorded in its own file (ruling 3).** The engine reads `EmbedderVersion` from the header and asks its embedder cache for that provider and model. `Profile` chooses the embedder only for `Index`. `INDEX_INCOMPATIBLE` is reserved for a file that cannot be searched at all.

**A10. The TUI status line reads the stage reports (ruling 10).** `internal/tui` defines `StatusView` (reports plus the few text details a line needs) and an optional `StatusReporter` interface on the runner. The rendering is one pure function with tests that feed reports, including long ones. `agent.AnswerMeta` stays only for the CLI's `ask --json` envelope.

**A11. Hygiene is enforced by tests, not review (phase 3).** One test walks `go list -deps` of `engine` and `engine/enginetest`; one walks their ASTs for the forbidden calls.

**A12. kbcli owns model downloads (rulings 5 and 12).** `internal/modelstore` downloads a model's files with progress into a directory the caller names and verifies them against `assets/model.sha256` where a pin exists. `embed.Load` always loads rembed from a local directory, so rembed's own Hub path and its `REMBED_CACHE` download logic are never used. kbcli's hosts pass `~/.kbcli/model/rembed` as `CacheDir`; a question never triggers a download.

**A13. Self-contained nested engine module (owner ruling 16, 2026-12-01).** The root module remains the complete product and keeps the CLI and TUI paths unchanged. The engine becomes `github.com/ProjAnvil/kbcli/engine` in a nested `go.mod`. The engine module must not require the root module. Engine dependency packages move to public support packages under `engine/`; the root keeps thin wrappers with type aliases. Existing tests under `internal/cli` and `internal/tui` stay byte-for-byte unchanged. `internal/rerankmodel` stays in the root product. A committed `go.work` uses a workspace-only `replace` for untagged local builds; published `go.mod` files contain no `replace`.

## File map

New files are created by the task that needs them; nothing is created as an empty scaffold.

```
engine/                         public package (the facade)
  engine.go                     Engine, Options, Open, Close, Models
  model.go                      EnsureModel, ModelProgress
  kb.go                         KB, KBState, IngestOptions, IndexOptions, Progress, IndexInfo, KB validation
  query.go                      QueryOptions, Profile, Policy, Lang, value constants, profile rules
  index.go                      Index, Update
  status.go                     Status
  search.go                     Search, SearchRequest, Hit, LineRange, SearchOutcome, Ledger, GroundingPrompt
  ask.go                        Ask, AskRequest, Turn, Hooks, ToolEvent, Outcome
  report.go                     StageReport, vocabularies, Error, codes
  settings.go                   SettingCatalog, ResolveSettings, ApplyProfile, OptionsFromSettings
  doc.go                        package comment
  api_golden_test.go            TestAPIGoldenMatches
  contract_test.go              the operation contract the CLI and TUI rely on
  testdata/api.txt              the API golden
  testdata/outcomes/*.json      one golden Outcome per Status
engine/enginetest/              public: Model, Faults, RunStrictMatrix
internal/apigolden/             the golden dumper
internal/testcorpus/            the deterministic benchmark corpus shared by every phase's benchmarks
internal/modelstore/            model downloader, progress state file
internal/index/signature.go     build signature and drift
engine/index/revision.go        published revision (phase 3)
engine/sparse/                  BM25 postings (phase 3)
engine/ingest/check.go          cheap change check (phase 3)
internal/retrieval/settings.go  Settings, DefaultSettings
internal/agent/answer.go        the per-answer object
internal/app/host.go            config -> engine options, config -> index options, model directories
internal/app/answerer.go        agent.Answerer adapter over engine.Ask
internal/app/session.go         the TUI's session memory, run by the host
internal/cli/status.go          kbcli status
internal/cli/model.go           kbcli model download
internal/tui/status.go          StatusView, StatusReporter, statusLines
docs/perf/baselines.md          §12 baselines
```

## §13 test checklist

| Spec §13 item | Pinned by (task) |
|---|---|
| Unit tests of every `engine` operation against fake models and fake stores | 1.6, 1.7, 1.8, 1.9 |
| Strict matrix: each stage and failure injection fails with that stage named and no `Outcome` | 2.5 (`enginetest.RunStrictMatrix`), 2.1 to 2.3. **Done in phase 2:** `TestRunStrictMatrixPassesAgainstKbcli` runs all ten cases against kbcli; `TestRunStrictMatrixDetectsAMissingFault` pins that a disabled stage fails rather than skips; `TestFailingMatchesItsOwnStageOnly` pins the injector |
| Status contract: one golden `Outcome` per `Status` | 2.4. **Done in phase 2:** `TestOutcomeGolden` pins one golden per status |
| Swap: concurrent asks during `Index` complete without waiting; killed before the rename keeps the old index live; killed between rename and swap restarts on the new file | 3.5. **Done in phase 3:** `TestIndexSwapConcurrentAsksNeverWait`, `TestIndexKilledBeforeTheRenameKeepsTheOldIndexLive`, `TestIndexKilledBetweenRenameAndSwapRestartsOnTheNewFile` |
| Pinned intent: `IntentModeDeepRAG` never constructs a classifier; stage reports `deep_rag` / `deep_rag` | 2.2. **Done in phase 2:** `TestDeepRAGNeverConstructsClassifier`, `TestDeepRAGStageReportsDeepRAG` |
| Concurrency: `-race`, asks during `Index` and `Update` | 3.7. **Done in phase 3:** `TestAcceptanceSearchesDuringIndexAndUpdate`, `TestIndexSwapConcurrentAsksNeverWait`, `TestUpdateDoesNotHoldTheEmbedderExclusively`; `-race` green in both modules |
| Hygiene: `HOME` in a temp dir untouched; environment snapshot equal; `AllowDownload=false` with an absent model yields `PROFILE_UNSUPPORTED` with no socket | 1.3, 3.7. **Done in phase 3:** `TestHomeIsUntouched`, `TestEnvironmentIsUnchanged`, `TestAbsentModelWithoutDownloadIsProfileUnsupported`, `TestEngineImportClosure`, `TestClosureHasNoForbiddenCall` |
| Symlinked root indexes the same chunk count as the real path | 0.3. **Done in phase 0:** `TestWalkFollowsSymlinkedRoot`, `TestBuildSymlinkedRootIndexesSameChunkCount`, `TestScanFollowsSymlinkedRoot`, `TestScanRecognisesProtectedDirectoryThroughSymlink` |
| `ExcludeHidden`: `.DS_Store` and `.git` present indexes and hashes the same as without | 1.7 |
| `SourceTag` round trip through `Index`, `Update` and `Status` | 1.7 |
| Several knowledge bases: same relative path stays two hits; overlap and repeated ID are rejected; a missing `.kbvec` is named; knowledge bases with different embedders are searched together; an unsearchable file is `INDEX_INCOMPATIBLE`; the reranker is invoked once | 4.3, 4.4. **Done in phase 4:** `TestSameRelativePathStaysTwoHits`, `TestSearchOverlapIsKBOverlap`, `TestSearchDuplicateIDIsKBDuplicateID`, `TestSearchMissingIndexNamesTheKnowledgeBase`, `TestSearchMixesEmbedders`, `TestSearchMultiUnsearchableFileIsIncompatible`, `TestSearchRerankerIsInvokedOnce`, plus the ask and rooted-file-tool cases in `engine/ask_multi_test.go` and `engine/agent/fstools_multi_test.go` |
| No partial state: 32 concurrent searches during an `Update` that changes 50 sources | 3.7, 4.3. **Done in phase 3:** `TestUpdateIsAtomicAcrossSources`, `TestAcceptanceSearchesDuringIndexAndUpdate`. **Index half done in phase 4:** `TestDocsOnlyUpdateLeavesTheOtherIndexAlone` |
| No change, no write: an `Update` with nothing to apply leaves the index file's modification time unchanged | 3.3. **Done in phase 3:** `TestUpdateNothingToApplyWritesNothing` |
| Cheap check: a `Status` with nothing changed opens no file for reading | 3.4. **Done in phase 3:** `TestStatusNothingChangedOpensNoSourceFile`, `TestCheckNothingChangedReadsNoFile` |
| Catch-up: an `Update` during an `Index` lands in the published revision | 3.5. **Done in phase 3:** `TestIndexCatchUpReplaysAnUpdate`, `TestIndexCatchUpFindsAChangeMadeDuringTheBuild`, `TestIndexCatchUpSeesAnUpdateThatLandsAfterCatchUp` |
| Disk before memory: a failed write leaves the published revision and the file equal | 3.5. **Done in phase 3:** `TestFailedWriteLeavesPublishedAndFileEqual`, `TestCommitWritesThenSwaps` |
| `StatusRequest.Deep` finds a change that kept its size and modification time | 3.4. **Done in phase 3:** `TestStatusDeepFindsSameSizeSameMtimeChange`, `TestCheckDeepHashesEverything` |
| Model downloader: pinned checksums, resume after interruption, cancellation, progress and no partial final file | 3b.1. **Done in phase 3b:** `TestFetchDownloadsEveryFileOfAnXLMRobertaModel`, `TestFetchVerifiesPinnedChecksum`, `TestFetchResumeAfterInterruption`, `TestFetchCancelled`, `TestFetchReportsProgress`, `TestPinsMatchAssets` |
| No command downloads a model because a question was asked; commands stop with the `kbcli model download` hint | 3b.2, 3b.3. **Done in phase 3b:** `TestSearchNeverDownloads`, `TestAskNeverDownloads`, `TestIndexWithoutTheModelExitsTwo`, `TestSearchAndAskWithoutTheModelExitTwo`, `TestUpdateWithoutTheModelExitsTwo` |
| `kbcli status --json` is one object; all four model states and progress are visible; `kbcli model download` writes and clears the state file | 3b.4. **Done in phase 3b:** `TestStatusJSON`, `TestStatusShowsDownloadProgress`, `TestStatusNeverPrintsTheAPIKey`, `TestModelDownloadFetchesTheMissingModel`, `TestModelDownloadNothingToDo`, `TestModelDownloadFailureMarksIncomplete`, `TestModelDownloadProgressLines` |
| Both READMEs describe model management without the stale first-use or `REMBED_CACHE` wording | 3b.5. **Done in phase 3b:** `TestReadmeDescribesModelManagement` |
| Hits report line ranges and PDF pages | 5.1, 5.2. **Done in phase 5:** `TestMarkdownChunksCarryLineRanges`, `TestTextChunksCoverTheFile`, `TestCSVAndHTMLChunksCarryLines`, `TestPDFChunksReportPageNotLines`, `TestChunkLineRangesRoundTrip`, `TestHitsReportLineRanges`, `TestHitsReportPDFPages`, `TestHitPathIsAbsoluteAndExists`, `TestHitsFromAnOldIndexHaveNoLines` |
| Index format: v3 round trip; v1 and v2 files load | 1.4 (v3 write and read), 5.3. **Done in phase 5:** `TestV3RoundTrip`, `TestV1AndV2FilesLoad`, `TestV3FormatKeepsLineFields`, `TestV041IndexLoadsAndIsNotStale` |
| CLI and TUI suites pass unchanged | every task; phase gate. Phase 0, phase 3b, phase 4 and phase 5: green, see the gate log |
| Cross-compile matrix unchanged (`CGO_ENABLED=0`, five targets) | phase gate; phase 3b, phase 4 and phase 5 green, see the gate log |

## Gate log

- **Phase 5, 2026-12-01, `e7015f3`.** Tasks 5.1 to 5.4 done (commits `111372d`, `9438305`, `1f0551d`, `32bdba8`, `e7015f3`). Every text chunk now carries a 1-based line range, and a hit reports it alongside a PDF page; the chunker version, text, body, ID and ordinal are unchanged, so an existing index stays usable until it is rebuilt. A v0.4.1 index loads ready and untagged, a rebuild writes version 3 with the same chunks plus line ranges, and the v1, v2 and v3 fixtures still load. Both READMEs present one public engine with the TUI and CLI as hosts, and `CHANGELOG.md` carries the `[0.5.0]` entry. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden green and unchanged; race subset green. Protected CLI/TUI test diff against `v0.4.1`: ten added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: hits with locations and the index format are ticked; the CLI/TUI suites and cross-compile matrix stay green. §12: `lite` retrieval median 1.499 ms, two-knowledge-base search median 1.025 ms, `lite` model load median 2.176 ns and local index 2,711 bytes per chunk; the `pro` rows and full-rebuild latency are `not measured: model absent to the benchmark`.
- **Phase 3b, 2026-12-01, `615bf7a`.** Tasks 3b.1 to 3b.5 done (commits `3cb5675`, `c4f5e79`, `e09dc13`, `8136f8f`, `615bf7a`). kbcli own downloads go into `~/.kbcli/model/` through a downloader that follows rembed's hub file layout (Apache-2.0), pins checksums from `assets/model.sha256` and stages every file through a temp name. `embed.Load` loads from a local directory only; `Index` may download, but `Search`, `Ask`, `Update` and `Status` never do, and the CLI stops with the `kbcli model download` hint while the TUI provisions on its boot screen. `kbcli status` and `kbcli model download` share one state file, and `kbcli status --json` is one object with `config`, `profile`, `chat`, `models` and `knowledge_base`; the API key is never printed. Both READMEs describe the four model states and the commands. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden and the race subset green. Protected CLI/TUI test diff against `v0.4.1`: nine added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: downloader integrity, no download on a question, the status/download contract and the README wording are ticked. §12: `lite` retrieval median 1.46 ms, `lite` model load median 2.195 ns, local index 2,711 bytes per chunk; the neural `Model load` row carries cold 195.95 ms and warm 147.87 ms from the already-present `~/.kbcli/model/rembed/` directory; the other `pro` rows are `not measured: model absent to the benchmark` because the gate ran with `KBCLI_BENCH_MODEL_ROOT` unset and the helper skips without downloading.
- **Phase 3, 2026-12-01, `6eab8d1`.** Tasks 3.1 to 3.7 done (commits `88c6c0e`, `2ea1113`, `1815da3`, `a6bd642`, `019b8ec`, `0001c7a`, `6eab8d1`). Every loaded knowledge base now has an immutable published revision with append-only BM25 postings patched for a delta; the retriever takes one revision per `Run` and copies no chunks. `Update` and `Index` build off to the side, write a hidden temp file, then swap; `Index` journals updates and checks sources again before it publishes. `Options.MaxOpenKBs` bounds resident knowledge bases with LRU eviction and job pinning; one embedder is shared per model and closed with the engine. Executable and bundled-cache lookups moved to `internal/app`; the engine import closure has no forbidden call. Ruling P91 resolves a tag-only `Update` as "nothing to apply", so it writes nothing and the file keeps its old tag. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden green (no declarations changed); race subset green. Protected CLI/TUI test diff against `v0.4.1`: six added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: swap, concurrency, hygiene, no partial state, no change/no write, cheap check, catch-up, disk before memory and `StatusRequest.Deep` are ticked. §12: `lite` retrieval median 1.40 ms, `lite` model load median 1.895 ns, local index 2,711 bytes per chunk; every `pro` row and the full-rebuild search-latency row carry `not measured: model absent`.
- **Phase 4, 2026-12-01, `ec52869`.** Tasks 4.1 to 4.5 done (commits `ec55aa1`, `1e6ecc0`, `4afa934`, `f3304e1`, `ec52869`). A hit now carries its knowledge base and evidence is keyed by `(KB, ChunkID)`; one retriever fans out to every knowledge base with the embedder recorded in its own file, fuses by rank when the lists exceed `candidate_k`, and reranks once. `Search` and `Ask` take several KBs, with rooted file tools and `<KB.ID>/<Source>` evidence lines; `kbcli search --json` is one object and `search`, `ask` and `reindex` take several `--dir`. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden and the race subset green; the golden is unchanged. Protected CLI/TUI test diff against `v0.4.1`: ten added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: several knowledge bases and the index half of no partial state are ticked; the CLI/TUI suites and cross-compile matrix stay green. §12: the new `Search over several knowledge bases` row is 0.946 ms median for two knowledge bases of 1,062 chunks each; `lite` retrieval is 1.315 ms, `lite` model load 2.081 ns and local index 2,711 bytes per chunk; the `pro` rows and full-rebuild latency are `not measured: model absent to the benchmark`.

Each entry is written once, at the end of the phase, and names the commit the gate ran on.

- **Phase 2, 2026-12-01, `b588167`.** Tasks 2.5 and 2.6 done (commits `55b53d9` and `b588167`); the phase 2 exit criterion, the strict matrix green inside kbcli, is met. `enginetest` ships `Failing`, `Fixture`, `History`, `Wiring` and `RunStrictMatrix`, with a fault injector whose matchers name their prompt sources and a ten-case matrix that fails when a fault does not trigger. The TUI status lines now read `StatusView` from the engine's stage reports, with the text details carried in `Outcome.Meta`; `agent.MetaAnswerer` stays for `kbcli ask --json`. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden green; it gains only the `enginetest` declarations. Protected CLI/TUI test diff against `v0.4.1`: six added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: strict matrix, one golden `Outcome` per `Status` and pinned intent are ticked. §12: `lite` retrieval median 1.30 ms, `lite` model load median 2.115 ns, local index 2,711 bytes per chunk; `pro` rows carry `not measured: model absent` because the gate ran with `KBCLI_BENCH_MODEL_ROOT` unset. The scripted model used by the engine's own tests moved to `engine/internal/testmodel` to break the import cycle created when `enginetest` began importing `engine`; the public `enginetest.Model` remains a concrete type and the golden kept all of its methods.
- **Phase 1, 2026-12-01, `842508d`.** Tasks 1.1 to 1.12 done. The nested engine module split landed before this gate (owner ruling 16, commits `672aec0` and `9773e7c`), with root wrappers keeping the protected CLI and TUI tests unchanged. `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: green. `cd engine && GOWORK=off go test ./...`: green. API golden green. Protected test diff against `v0.4.1`: five added files, no modification or deletion. Cross-compile `CGO_ENABLED=0` for darwin/amd64, darwin/arm64, linux/amd64, linux/arm64 and windows/amd64: all green. §13: every operation has unit tests; `ExcludeHidden` and `SourceTag` round trip are pinned; v3 write and read are pinned; CLI/TUI suites pass unchanged. §12: `lite` retrieval median 1.29 ms, `lite` model load median 2.20 ns, local index 2,711 bytes per chunk; `pro` rows carry `not measured: model absent` because the gate ran with `KBCLI_BENCH_MODEL_ROOT` unset. Ruling P89 repaired the `Outcome.Meta` contract before the gate so `kbcli ask --json` and the TUI keep their diagnostics. The engine module graph contains no root module and no TUI dependency.
- **Phase 0, 2026-11-29, `ccea482`.** Six tasks, each reviewed clean (Tasks 0.2 and 0.3 after one fix round). `make fmt vet race test` with `KBCLI_BENCH_MODEL_ROOT` unset: 18 packages ok under `-race`, `go vet` silent, `gofmt` changed nothing. Existing CLI and TUI test files against `v0.4.1`: three added (`internal/cli/golden_test.go`, `internal/cli/index_zero_test.go`, `internal/tui/reindex_zero_test.go`), none modified or deleted. Cross-compile `CGO_ENABLED=0`: darwin/amd64, darwin/arm64, linux/amd64, linux/arm64, windows/amd64 all ok. §13: `Symlinked root` delivered. §12: every row filled in `docs/perf/baselines.md` or carries its reason; the `pro` model was downloaded once, as the owner approved, and its six files match `assets/model.sha256`. Exit criteria of spec §14 phase 0: regression tests for the symlinked root (`internal/ingest/walk_symlink_test.go`, `internal/app/build_symlink_test.go`, `internal/scan/scan_symlink_test.go`) and for the zero-chunk write (`internal/app/zero_chunk_test.go`, `internal/cli/index_zero_test.go`, `internal/tui/reindex_zero_test.go`); the API golden dumper exists and is tested (`internal/apigolden`). Delivered beyond the plan's letter, each with a ledger ruling: the preflight scan and its protected-directory guard follow a symlinked root too (P11, P15); the TUI keeps its stale banner on a zero-chunk reindex (P16); a live-adapter streaming test pins the upgraded model library (P5).

## Owner's rulings, 2026-11-28

Recorded in spec §19. The plan is written to them; nothing is open.

| # | Ruling | Where it changes the plan |
|---|---|---|
| 1 | Zero hits is not a failure | 1.8, 2.4 |
| 2 | The host never passes an embedder to `Search` or `Ask`; `IndexOptions.Embedder` and `StatusRequest.Embedder` choose one for a build | 1.7 |
| 3 | Knowledge bases with different embedders share a search; `INDEX_INCOMPATIBLE` only for an unsearchable file; an embedder that differs is `stale` | 1.7, 1.8, 4.3 |
| 4 | A model deleted by search or ask time: `MODEL_UNAVAILABLE` | 1.8, 3.3 |
| 5 | kbcli downloads its own models into `~/.kbcli/model/`; a question never triggers a download | phase 3b |
| 6 | Zero chunks is a success that writes no file | 0.4, 1.7 |
| 7 | `ask` and `reindex` take several `--dir`; `AskRequest.KBs`; file tools resolve `<KB.ID>/<Source>` | 4.4, 4.5 |
| 8 | `search --json` is one object with one `result` list, for one directory or several | 4.4 |
| 9 | The engine keeps no conversation memory; `AskRequest.Context` | 1.9, 1.11, 2.3 |
| 10 | The TUI status line reads the stage reports; tests feed reports, including long ones | 2.6 |
| 11 | langchain-golang v0.14.4 first | 0.1 |
| 12 | `kbcli status` and `kbcli model download`; commands stop downloading on demand | phase 3b |
| 13 | Given 2026-11-30: `AskRequest.IntentModel`, optional, nil = `Model`; the intent classifier and the direct answer use it | 1.9, 1.11, 2.2 |
| 14 | Given 2026-11-30: an explicit zero is not the default; `hybrid_vector_weight`, `bm25_k1`, `bm25_b` and `chunk_overlap` are pointer fields with `engine.Float` and `engine.Int` | 1.7, 1.8, 1.10, 1.11 |
| 15 | Given 2026-11-30: `Close` returns `CLOSE_FAILED` when a loaded model fails to release | 1.6, 3.6 |

## Review Focus

Conditions the spec implies but no exit criterion names. Each has its test in the owning task.

1. **A v0.4.1 index must not turn stale on upgrade.** Covered by `TestSignatureMatchesConfigSignature` and `TestSignatureAbsentExcludeHiddenIsFalse`: the v0.4.1 signature literal reports no change under today's defaults, and an absent `exclude_hidden` key reads as false.
2. **A failed or cancelled job must leave no temp file and no half-applied state.** Test in 3.3 and 3.5.
3. **A closed engine must refuse every operation, and `Close` must be safe twice and concurrently with a search.** Test in 1.6.
4. **A hook that calls back into the engine must not deadlock.** Test in 2.4.
5. **The same folder reached through two paths must be caught as an overlap.** Test in 1.6 and 4.3.
6. **An index whose recorded model is gone must fail with `MODEL_UNAVAILABLE` and must not download anything.** Test in 1.8 and 3b.2.
7. **A download cut off halfway must leave no file that looks complete, and the next attempt must succeed.** Test in 3b.1.
8. **A status line fed a very long report or very long text must neither grow without bound nor lose the answer.** Test in 2.6.

Two more that the tasks pin: a blank query is `INVALID_ARGUMENT` and embeds nothing (1.8); an unreadable index file is `KBFailed` in `Status` and leaves any published revision untouched (1.7).
