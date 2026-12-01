# Phase 4: several knowledge bases in one search and one ask

Spec §14 phase 4, read with spec §19 rulings 3, 7 and 8. Scope: fan-out, fusion by rank, one rerank, `Hit.KB`; `kbcli search`, `kbcli ask` and `kbcli reindex` take `--dir` more than once; `search --json` is one object.

Exit criteria: a docs-only update rewrites only the docs index; `README.md` in two knowledge bases stays two hits; a search returns one fused, reranked list.

Spec §7 "Several knowledge bases are searched together" and §14 "Several knowledge bases in one search, and how others do it" (the seven numbered consequences) are the text this phase implements, with ruling 3 on top: knowledge bases may use different embedders, and each is searched with its own.

The exceptions to "CLI behaviour is unchanged" live here, all ruled in spec §19: `search --json` is one object; `ask`, `search` and `reindex` take several `--dir`. The TUI and the other commands stay on one directory.

Implementation note (after ruling 16's module split): this plan's `internal/*`
paths name the pre-split packages. The implementations live in the public
support packages `engine/index`, `engine/retrieval`, `engine/agent` and
`engine/*`; the root `internal/*` packages are thin aliases. Task 4.4 keeps
`fsTools(root string)` for the existing single-root tests and adds
`fsToolsMulti(roots []Root)` for the rooted form; `AnswerOptions` gains `Roots`
alongside `Root`.

### Task 4.1: A hit names its knowledge base; fusion keys on the pair

Spec §7: "Evidence identity is the pair (`KB.ID`, chunk ID)."

**Files:**
- Modify: `internal/index/types.go` (`Hit.KB`), `internal/retrieval/rrf.go`, `transform.go`, `rerank.go`
- Test: `internal/retrieval/kbkey_test.go`

**Interfaces:**
- Produces:

```go
// index
type Hit struct {
	KB    string `json:"kb,omitempty"` // names the knowledge base when several are searched; "" otherwise
	// ... today's fields
}

// retrieval, unexported
func hitKey(h index.Hit) string   // h.KB + "\x00" + h.Chunk.ID
func lessHit(a, b index.Hit) bool // score descending, then KB, then chunk ID
```

`fuseRRF`, `mergeDedupe`, `sortByScore` and every tie-break use `hitKey` and `lessHit`. With one knowledge base `KB` is empty and every ordering is today's.

- [ ] **Step 1: Write the failing tests**

```go
func TestFuseRRFKeepsTheSameIDFromTwoKnowledgeBases(t *testing.T)
// [a(KB "x"), a(KB "y")] -> two hits; [a(KB "x"), a(KB "x")] -> one
func TestMergeDedupeKeysOnThePair(t *testing.T)
func TestSortTiesBreakOnKBThenID(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/retrieval/ -run 'TestFuseRRFKeeps|TestMergeDedupeKeys|TestSortTies'`
Expected: FAIL, `unknown field 'KB' in struct literal`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/retrieval/ ./internal/index/ ./engine/...`
Expected: PASS, with no change to an existing assertion.

- [ ] **Step 5: Commit**

```sh
git add internal/index/types.go internal/retrieval
git commit -m "feat: identify evidence by knowledge base and chunk ID"
```

### Task 4.2: Fan-out, cross-knowledge-base fusion, one rerank

Spec §14 consequences 1 to 6.

**Files:**
- Modify: `internal/retrieval/types.go`, `retriever.go`
- Test: `internal/retrieval/multi_test.go`; port the construction sites in the other retrieval tests

**Interfaces:**
- Produces:

```go
package retrieval

// Source is one knowledge base's published state.
type Source interface {
	Published() *index.Revision
	ID() string // "" for a single-source retriever
	Embedder() embed.Embedder // the embedder this knowledge base was built with
}

// Options replaces Store with:
type Options struct {
	Sources  []Source // one or more
	Settings Settings
	Complete CompleteFunc
	Embedder embed.Embedder // the request's embedder: used by the local_maxsim reranker
}

func Single(store index.Store) Source // wraps a Store for a single-source retriever; ID ""
```

One `Run` takes every source's `Published()` once, up front. Each source embeds its queries with its own `Embedder()` (ruling 3). Then, where today's code calls `rawSearch(q)`:

1. Each source runs its own lane search concurrently (at most `Workers` goroutines): vector, BM25, or hybrid fused with today's weights and cut to `candK`. With more than one source every hit is tagged with its source's `ID()`.
2. `combineKBs(lists, candK, rerankOn)`:
   - one source: that list;
   - rerank off: `fuseRRF` over the lists with equal weights, cut to `candK`; its score is the order;
   - rerank on: the lists concatenated in source order with ranks relabelled when they add up to `candK` or fewer; otherwise `fuseRRF`, cut to `candK`.
3. With more than one source, the list that reaches the reranker is cut to `candK` if it is longer. With one source nothing is cut here, so a single-knowledge-base search is today's search.

Language groups (consequence 6). After condense, which runs once:

- `from := textLanguage(q)`; for each source `to_i := rev_i.CorpusLanguage()`.
- Sources group by `to`. A group whose `to` is empty or equals `from` searches `q`; each other group gets one translation call and searches its result.
- `transformedSearch` runs once per group, over that group's sources. The group results are fused by rank with equal weights.
- The two fuse-back steps (the verbatim question and the un-translated condensed query) run over every source, as today.

The translation report is `applied` when any group was translated, `same_language` when none needed it, `skipped` when a needed translation failed. The transform report is the worst of the groups' reports in today's terms (a `none` outranks a transform that ran).

Rerank runs once on the final list. `min_score` applies after it. `ContextExpand` looks neighbours up on the revision of each hit's source.

- [ ] **Step 1: Write the failing tests**

```go
func TestOverTheCapFusesByRank(t *testing.T)         // two sources of 30 hits each, candK 40, rerank on: 40 hits from both sources
func TestUnderTheCapKeepsEveryList(t *testing.T)     // 10 + 10, candK 40, rerank on: 20 hits, source A's first
func TestRerankOffRanksByTheFusionScore(t *testing.T) // rerank off: order equals fuseRRF's
func TestTheRerankerRunsOnce(t *testing.T)           // ProfileCustom, rerank llm; the model saw one rerank prompt
func TestCondenseRunsOnce(t *testing.T)              // three sources; one condense call
func TestTranslationRunsPerLanguage(t *testing.T)
// an English query; a zh source and an en source; one translation call; the zh source was searched with the translation, the en source with the original
func TestASmallKnowledgeBaseIsNotCrowdedOut(t *testing.T) // its first hit scores what the first hit of a large one does
func TestEachSourceEmbedsWithItsOwnEmbedder(t *testing.T) // two counting embedders: each saw only its own source's queries
func TestSingleSourceRunIsUnchanged(t *testing.T)    // the same store through Single: hits equal the phase 3 result for six queries
func TestFanOutIsBounded(t *testing.T)               // Workers 2 and five slow sources: at most two search at once
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/retrieval/ -run 'TestOverTheCap|TestUnderTheCap|TestRerankOffRanks|TestTheRerankerRunsOnce|TestCondenseRunsOnce|TestTranslationRunsPerLanguage|TestASmall|TestEachSourceEmbeds|TestSingleSourceRun|TestFanOut'`
Expected: FAIL, `undefined: Single`.

- [ ] **Step 3: Implement; port the construction sites**

`Options{Store: s, ...}` becomes `Options{Sources: []Source{Single(s)}, ...}` in the other tests. Assertions do not change.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/retrieval/ ./engine/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/retrieval
git commit -m "feat: search several knowledge bases with one fused, reranked list"
```

### Task 4.3: `Engine.Search` over several knowledge bases

Spec §13 "Several knowledge bases", read with ruling 3.

**Files:**
- Modify: `engine/search.go`, `engine/ledger.go`
- Test: `engine/search_multi_test.go`

Behaviour:

- Validate before anything is loaded: `KBs` empty, repeated `ID` (`KB_DUPLICATE_ID`), one root inside another after symlink resolution (`KB_OVERLAP`).
- Check every index with `PeekHeader` alone, in request order; the first missing one is `INDEX_NOT_FOUND` and the first unsearchable one `INDEX_INCOMPATIBLE`, each with `Error.KB`. Then load every recorded embedder; an absent one is `MODEL_UNAVAILABLE` with `Error.KB`. Nothing is downloaded.
- One retriever over one `Source` per knowledge base, `ID()` the `KB.ID`.
- `SearchOutcome.KBs` is in request order.
- The ledger keys on `(Hit.KB, Hit.ChunkID)`.

- [ ] **Step 1: Write the failing tests**

```go
func TestSameRelativePathStaysTwoHits(t *testing.T)
// two knowledge bases, each with README.md of different text; one search returns a hit from each;
// Ledger.Register gives them two different numbers
func TestSearchOverlapIsKBOverlap(t *testing.T)
func TestSearchDuplicateIDIsKBDuplicateID(t *testing.T)
func TestSearchMixesEmbedders(t *testing.T)               // two files with different recorded domains, through the fake loader: hits from both, one ranking
func TestSearchUnsearchableFileIsIncompatible(t *testing.T) // names the knowledge base; loadEmbedder call count 0
func TestSearchMissingIndexNamesTheKnowledgeBase(t *testing.T)
func TestSearchMissingModelIsUnavailable(t *testing.T)     // ModelUnavailable, StageIndex, KB set; nothing downloaded
func TestSearchRerankerIsInvokedOnce(t *testing.T)
func TestSearchReturnsOneFusedList(t *testing.T)           // sources alternate in the first ranks for equal queries
func TestSearchNamesEveryRevision(t *testing.T)            // KBs[i].KB == KBs[i].ID, in request order
func TestSearchChecksEveryIndexBeforeLoadingAModel(t *testing.T)
func TestDocsOnlyUpdateLeavesTheOtherIndexAlone(t *testing.T) // Update on the docs knowledge base: the other index file's bytes and mtime are unchanged
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestSameRelativePath|TestSearchOverlap|TestSearchDuplicateID|TestSearchMixes|TestSearchUnsearchable|TestSearchMissing|TestSearchRerankerIs|TestSearchReturnsOneFused|TestSearchNamesEveryRevision|TestSearchChecksEvery|TestDocsOnly'`
Expected: FAIL, `INVALID_ARGUMENT` for two knowledge bases.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/ && go test ./engine/ -run TestAPIGoldenMatches`
Expected: PASS; the golden is unchanged (no exported declaration changes).

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: search several knowledge bases from the engine"
```

### Task 4.4: `Engine.Ask` over several knowledge bases; file tools over several roots

Spec §19 ruling 7: "`AskRequest` carries `KBs`; evidence and file paths are written `<KB.ID>/<Source>` when several knowledge bases are searched, and the file tools resolve that form."

**Files:**
- Modify: `engine/ask.go`, `internal/agent/answer.go`, `internal/agent/fstools.go`, `internal/agent/tools.go`, `internal/retrieval/context.go`
- Test: `engine/ask_multi_test.go`, `internal/agent/fstools_multi_test.go`

**Interfaces:**
- Produces:

```go
// internal/agent
type Root struct {
	ID   string // "" when there is one root
	Path string
}
// AnswerOptions replaces Root string with:
//   Roots []Root // one or more; the file tools are built for each
// fsTools gains the root ID form: fsTools(roots []Root) []coretools.Tool
```

Rules:

- Retrieval is the search of task 4.3: one fused, reranked list; `Outcome.Hits` is one list in global order; `Outcome.KBs` is in request order.
- With several knowledge bases the evidence line is `[n] <KB.ID>/<Source>` in the grounded prompt and in every `kb_search` result; with one it is `[n] <Source>`, as today.
- File tools with several roots: `ls` with an empty input lists the root names; every other path must start with a root ID (`docs/README.md`). A path without one is an error that names the root IDs. With one root the tools take bare relative paths, as today.
- The TUI passes one knowledge base; nothing it shows changes.

- [ ] **Step 1: Write the failing tests**

```go
// internal/agent
func TestFileToolsResolveKBPrefixedPaths(t *testing.T) // read_file "code/README.md" reads under the code root
func TestFileToolsNeedThePrefixWithSeveralRoots(t *testing.T) // "README.md" -> an error naming "docs" and "code"
func TestFileToolsListRootNames(t *testing.T)          // ls "" -> "docs", "code"
func TestFileToolsSingleRootIsUnchanged(t *testing.T)  // the existing fstools_test.go cases still pass unchanged

// engine
func TestAskSeveralKnowledgeBasesReturnsOneEvidenceList(t *testing.T)
func TestAskEvidenceLinesAreKBPrefixed(t *testing.T)   // the model's prompt shows "[1] docs/README.md"; with one knowledge base "[1] README.md"
func TestAskMixedEmbedders(t *testing.T)               // two files with different recorded domains
func TestAskRejectsOverlapAndDuplicateIDs(t *testing.T)
func TestOutcomeKBsAreInRequestOrder(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/agent/ ./engine/ -run 'TestFileTools|TestAskSeveral|TestAskEvidenceLines|TestAskMixed|TestAskRejects|TestOutcomeKBs'`
Expected: FAIL, `undefined: Root`.

- [ ] **Step 3: Implement; regenerate the golden**

Run: `go test ./engine/ -run TestAPIGoldenMatches -update`
Expected in `git diff engine/testdata/api.txt`: `AskRequest.KB` became `KBs`, `Outcome.Index` became `KBs`. Nothing else.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/... ./internal/agent/ ./internal/tui/`
Expected: PASS, with no TUI test change.

- [ ] **Step 5: Commit**

```sh
git add engine internal/agent engine/testdata/api.txt
git commit -m "feat: ask over several knowledge bases with rooted file tools"
```

### Task 4.5: `kbcli search --json` is one object; `ask` and `reindex` take several `--dir`

Spec §19 rulings 7 and 8. The shapes are in `contract.md` under "CLI surface added by the rulings".

**Files:**
- Modify: `internal/cli/root.go`, `internal/cli/search.go`, `internal/cli/ask.go`, `internal/cli/index.go`, `internal/cli/errors.go`
- Modify: `internal/app/host.go`: `func KBNames(roots []string) []string` (each root's base name; a repeat gets `-2`, `-3`), `func (a *App) SearchMany(ctx context.Context, cfg *config.Config, dirs []string, query string, k int) ([]engine.Hit, error)`, `func (a *App) AskMany(ctx context.Context, cfg *config.Config, dirs []string, question string) (engine.Outcome, error)`
- Test: `internal/cli/multi_dir_test.go` (new file)

`--dir` becomes a string slice. `resolveRoot` uses the first value. Every command but `search`, `ask` and `reindex` errors with `--dir may be given more than once only for "kbcli search", "kbcli ask" and "kbcli reindex"` when two or more are given. `--index` and `--out` together with more than one `--dir` error with `--index and --out cannot be combined with more than one --dir`.

`kbcli search --json` always prints `{"query": ..., "result": [...]}`; `result` is `[]` (not `null`) when nothing is found. The text output with one `--dir` is exactly today's (task 0.5's goldens are the proof); with several, each line carries the knowledge-base name before the source.

`kbcli ask` over several directories passes one `KB` per directory and prints every hit with `kb` and `path`. `kbcli reindex --dir a --dir b` rebuilds each in the given order, prints one summary block per directory, stops at the first failure with a non-zero exit, and leaves the directories before it rebuilt. A directory without `.kbvec` is the `no index` error (exit 3) naming the directory.

- [ ] **Step 1: Write the failing tests**

```go
func TestSearchJSONIsOneObject(t *testing.T)             // one dir: decodes into a struct with Query and Result; result[i] has dir, kb, rank, source, path, id
func TestSearchJSONEmptyResultIsAnEmptyList(t *testing.T)
func TestSearchJSONSeveralDirs(t *testing.T)             // hits from both; ranks 1..k with no gap
func TestSearchTextSeveralDirs(t *testing.T)             // every hit line starts with the knowledge-base name
func TestSearchOneDirTextIsUnchanged(t *testing.T)       // task 0.5's goldens pass
func TestAskJSONSeveralDirs(t *testing.T)                // BaseURL points at a closed port, so the answer is the extractive fallback; the envelope's hits come from both dirs, each with kb and path
func TestReindexSeveralDirs(t *testing.T)                // both rebuilt in order; one summary block per directory
func TestReindexStopsAtTheFirstFailure(t *testing.T)     // the second directory made unreadable: non-zero exit; the first is rebuilt
func TestSearchDirWithoutIndexExitsThree(t *testing.T)
func TestOtherCommandsRejectTwoDirs(t *testing.T)        // update, settings, eval, the root command
func TestIndexAndOutRejectTwoDirs(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/cli/ -run 'TestSearchJSON|TestSearchTextSeveralDirs|TestAskJSONSeveralDirs|TestReindexSeveralDirs|TestReindexStops|TestOtherCommandsReject|TestIndexAndOutReject'`
Expected: FAIL, cobra reports the second `--dir` as a duplicate or ignores it, and the JSON decodes into a list.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `make fmt vet race test && git diff --stat v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go'`
Expected: green; the `git diff` lists `internal/cli/multi_dir_test.go` as added and nothing else.

- [ ] **Step 5: Commit**

```sh
git add internal/cli internal/app
git commit -m "feat: one JSON object for kbcli search and several directories for search, ask and reindex"
```

### Phase 4 gate

Run the phase gate in `README.md`. Tick the §13 item "Several knowledge bases" and the Index half of "No partial state" (`TestDocsOnlyUpdateLeavesTheOtherIndexAlone`). Append a phase 4 row to `docs/perf/baselines.md` with the `Search over several knowledge bases` row, measured with `BenchmarkEngineMultiKBSearch` (two knowledge bases of 1,062 chunks each; add it to `engine/bench_test.go` in this phase). Commit as `docs: record phase 4 gate`.
