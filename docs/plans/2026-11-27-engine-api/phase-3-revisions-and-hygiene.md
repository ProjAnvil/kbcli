# Phase 3: published revisions, incremental BM25, the cheap check, models, hygiene

Spec §14 phase 3. Scope: per-answer state (delivered early, decision A7); published revisions (an update and a rebuild both build off to the side, write, then swap); incremental BM25; the cheap change check; `Models()`; worker caps; environment and executable lookups moved to hosts.

Exit criteria: the §13 tests green; hygiene tests green; `-race` clean.

Spec §7 "Updates and rebuilds never interrupt a search" and §8 are the text this phase implements. Read both before every task.

### Task 3.1: `internal/sparse` and published revisions in `internal/index`

Spec §7: "Every loaded knowledge base has a published revision: chunks, source states and BM25 postings, immutable once published." Spec §8: "BM25 belongs to the revision and is patched for the delta when the next revision is built. Nothing is rebuilt on a search." Decision A8.

**Files:**
- Create: `internal/sparse/sparse.go`, `internal/sparse/sparse_test.go`
- Create: `internal/index/revision.go`, `internal/index/revision_test.go`, `internal/index/bm25_equiv_test.go`
- Modify: `internal/index/store.go`, `search.go`, `types.go`; `internal/retrieval/bm25.go`, `retriever.go`, `types.go` and the retrieval tests that built a `bm25Index`

**Interfaces:**
- Produces:

```go
package sparse

type Posting struct {
	Doc int32
	TF  float32
}

// Index is append-only. Add returns the next index; the receiver never changes.
type Index struct{ /* unexported */ }

func New() *Index
func (ix *Index) Add(texts []string) *Index // appends one document per text; returns ix when texts is empty
func (ix *Index) DocLen(doc int) int32
func (ix *Index) Docs() int

type Scored struct {
	Doc   int32
	Score float64
}

// Search scores live documents with Lucene BM25 and normalizes into (0, 1].
// removed is indexed by document; live and totalLen are the live document count
// and the sum of their token lengths. df is counted from live postings.
func (ix *Index) Search(removed []bool, live, totalLen int, query string, k int, k1, b float64) []Scored
func Tokenize(text string) []string
```

`Add` clones the postings map shallowly and copies only the slices of terms the new documents touch. Untouched slices are shared.

```go
package index

// Revision is one published state of a knowledge base. Every field is
// immutable once the revision is published.
type Revision struct {
	num     uint64
	chunks  []Chunk // append-only slots within one lineage; vectors never move
	byID    map[string]int
	sources map[string]FileState
	removed []bool
	live    int
	totalLen int
	sparse  *sparse.Index
	root, embedderVersion, buildSignature, sourceTag string
	// corpus language, computed once on first use
}

func (r *Revision) Num() uint64
func (r *Revision) Len() int
func (r *Revision) Chunks() []Chunk                          // live chunks, deep copy (today's contract)
func (r *Revision) Sources() map[string]FileState
func (r *Revision) Root() string
func (r *Revision) Vector(emb embed.Embedder, query string, k int) ([]Hit, error)
func (r *Revision) Sparse(query string, k int, k1, b float64) []Hit
func (r *Revision) CorpusLanguage() string
func (r *Revision) Neighbours(hits []Hit, n int) []Hit       // today's retriever.expand, without the deep copy

// Staged is the next revision, built off to the side.
type Staged struct{ /* unexported */ }

func (s *store) Published() *Revision
func (s *store) Stage() *Staged
func (st *Staged) Add(chunks []Chunk) error                  // embeds with no lock held, then patches the staged copy
func (st *Staged) DropSource(path string)
func (st *Staged) SetSource(state FileState)
func (st *Staged) SetBuildSignature(sig string)
func (st *Staged) SetSourceTag(tag string)
func (st *Staged) Len() int

// Commit writes the staged revision to path and only then swaps it in.
// A failed write leaves the published revision untouched.
func (s *store) Commit(st *Staged, path string) error
```

The existing `Store` interface does not change. On `store`, `Add`, `DropSource` and `SetSource` are now `Stage`, one patch, and an in-memory publish (no disk); `Save` writes the published revision; `Search` reads the published revision; `Revision` is the published revision's number. `index.New` publishes an empty revision 0; `index.Load` publishes revision 1 with its sparse index built from the file. `corpusLanguage` and `chunkLanguage` move from `internal/retrieval` to `internal/index`.

`retrieval`: `bm25Index` and `ensureBM25` are deleted. `Options.Store` has type

```go
type Source interface {
	Store
	Published() *Revision
}
```

and one `Run` call takes `rev := r.store.Published()` once and reads only `rev`. The language cache (`langMu`, `langRev`) is deleted. `retrieval.Tokenize` stays as a wrapper.

When a lineage's removed slots exceed its live chunks, the next `Stage` compacts: it rebuilds the sparse index from the live chunks and renumbers slots. That is the only whole rebuild, and it happens in a writer, never on a search.

- [ ] **Step 1: Write the failing tests**

```go
// internal/sparse
func TestAddDoesNotMutateTheReceiver(t *testing.T)   // search the old index after Add: same result as before
func TestSearchEqualsRebuild(t *testing.T)           // random adds and removals, 200 steps, seeded: same docs, same scores (exact) as a fresh index of the live texts
func TestDFCountsLiveDocumentsOnly(t *testing.T)
func TestTokenizeIsUnchanged(t *testing.T)           // the cases from retrieval's bm25 tests, verbatim

// internal/index
func TestPublishedRevisionIsImmutable(t *testing.T)  // keep rev := Published(); commit an update; rev.Len(), rev.Sources() and rev.Search results are unchanged
func TestRevisionNumbersIncrease(t *testing.T)       // New: 0; Load: 1; each publish +1
func TestSearchDoesNotQueueBehindAWriter(t *testing.T) // a goroutine holds a staged commit open; 100 searches finish meanwhile
func TestCommitWritesThenSwaps(t *testing.T)         // an unwritable target directory: error; published revision and file unchanged; no temp file
func TestCommitTempNameKeepsTheLeadingDot(t *testing.T) // the temp file is <path>.tmp-<pid>-<n>
func TestCompactionEqualsRebuild(t *testing.T)       // after more removals than live chunks, the staged revision searches like a fresh index
func TestBM25PatchEqualsRebuild(t *testing.T)        // through the Store: Add and DropSource sequences; Sparse results equal a store built from the live chunks
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/sparse/ ./internal/index/ -run 'TestAddDoesNot|TestSearchEqualsRebuild|TestDFCounts|TestPublishedRevision|TestCommitWritesThenSwaps|TestBM25PatchEqualsRebuild'`
Expected: FAIL, `undefined: Published` (the `sparse` package does not build yet).

- [ ] **Step 3: Implement `sparse`, then the revision, then port `retrieval`**

Port the retrieval tests that built a `bm25Index` onto `sparse`; assertions do not change.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/sparse/ ./internal/index/ ./internal/retrieval/ ./internal/agent/ && grep -n 'ensureBM25\|newBM25Index\|store.Chunks()' internal/retrieval/*.go`
Expected: PASS; the grep prints nothing outside `_test.go`.

- [ ] **Step 5: Commit**

```sh
git add internal/sparse internal/index internal/retrieval
git commit -m "feat: publish immutable index revisions with patched BM25"
```

### Task 3.2: The retriever reads only the published revision

Delivered inside task 3.1's port. This task is its proof.

**Files:**
- Create: `internal/retrieval/published_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestRunReadsOneRevision(t *testing.T)
// A counting Store wrapper records Published() calls per Run: exactly one.
// A change committed in the middle of a Run (between the vector and the sparse call, via a hook on the wrapper)
// does not change the Run's result: it equals a Run with no change.
func TestFirstSearchAfterAChangeDoesNoDeepCopy(t *testing.T)
// A Store wrapper counts Chunks() calls: zero per Run.
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/retrieval/ -run 'TestRunReadsOneRevision|TestFirstSearchAfterAChange'`
Expected: FAIL on the `Chunks()` count or on two `Published()` calls, if task 3.1's port left either.

- [ ] **Step 3: Make it pass**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/retrieval/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/retrieval/published_test.go
git commit -m "test: prove a search reads one published revision and copies nothing"
```

### Task 3.3: `Update` builds off to the side; the cheap change check; no change, no write

Spec §7 "`Update`: apply what changed" steps 1 to 5, "Change detection is cheap", "No change, no work". Spec §13: "No change, no write".

**Files:**
- Create: `internal/ingest/check.go`, `internal/ingest/check_test.go`
- Modify: `engine/index.go`

**Interfaces:**
- Produces:

```go
package ingest

// Check lists supported files that differ from the recorded states and recorded
// files that are no longer on disk. target is "" (the whole root) or one path.
// A file is read and hashed only when its size or modification time differs
// from the recorded state, or when deep is true.
func Check(root, target string, sources map[string]index.FileState, deep bool) (changed, removed []string, err error)
```

`changed` holds absolute paths; `removed` holds relative slash paths. Removed files are looked for under the whole root even when `target` is set, as today's `Update` does.

`Engine.Update`, in order:

1. `PeekHeader`: missing → `INDEX_NOT_FOUND`; unsearchable (vector width other than 384, or an unknown embedder domain version) → `INDEX_INCOMPATIBLE`; a recorded embedder that is not present → `MODEL_UNAVAILABLE` (ruling 4). Neither of the first two loads a model.
2. `ingest.Check` with `deep` false against the recorded sources. Nothing to apply: return `IndexInfo` with `Changed` and `Removed` zero. No embedder, no write.
3. Take the knowledge base's write lock and hold it to the end.
4. Stage. For each changed file: chunk with the ingest options recorded in the signature and embed with the embedder recorded in the header (ruling 3), `DropSource`, `Add`, `SetSource`. For each removed: `DropSource`. The embedder is not held exclusively.
5. `Commit`: write `<IndexPath>.tmp-<pid>-<seq>`, fsync, rename. Then swap.
6. Release the lock.

`ctx` cancelled at any point: `CANCELED`; the published revision, the file and the directory listing are unchanged.

- [ ] **Step 1: Write the failing tests**

```go
// internal/ingest
func TestCheckNothingChangedReadsNoFile(t *testing.T)       // chmod 000 every source after recording; Check returns nothing and no error
func TestCheckHashesOnlyWhenSizeOrTimeDiffer(t *testing.T)  // a touched file with the same content: hashed, not changed
func TestCheckDeepHashesEverything(t *testing.T)            // same size and mtime, different content: Deep finds it; the cheap check does not
func TestCheckReportsRemoved(t *testing.T)
func TestCheckTargetScopesChangedNotRemoved(t *testing.T)

// engine
func TestUpdateNothingToApplyWritesNothing(t *testing.T)    // index file bytes and mtime unchanged; no temp file; loadEmbedder call count 0
func TestUpdateRecordsNewSourceTag(t *testing.T)            // only when something was applied: the tag changes with the write
func TestUpdateIsAtomicAcrossSources(t *testing.T)
// 50 sources change; a goroutine searches in a loop; every outcome shows either all old texts or all new texts for those sources, never a mix
func TestUpdateUsesTheRecordedIngestOptions(t *testing.T)    // index built with chunk_size 500; a new file is chunked with 500, not 4000
func TestUpdateCanceledLeavesNoTempFile(t *testing.T)       // cancel inside the progress callback during indexing
func TestUpdateDoesNotHoldTheEmbedderExclusively(t *testing.T) // searches embed queries while an Update embeds
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/ingest/ ./engine/ -run 'TestCheck|TestUpdate'`
Expected: FAIL, `undefined: Check`; `TestUpdateNothingToApplyWritesNothing` fails on the embedder count or the file mtime.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/ingest/ ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/ingest engine
git commit -m "feat: update beside the search with a cheap change check"
```

### Task 3.4: `Status` runs the cheap check

Spec §7: "`Status` runs the same check without embedding or writing, and reports the files that changed and the ones removed; `StatusRequest.Deep` hashes every file regardless of size and time." Spec §12: "one `stat` per supported file; no file opened". Spec §13: "Cheap check", "`StatusRequest.Deep` finds a change that kept its size and modification time".

**Files:**
- Modify: `engine/status.go`
- Test: `engine/status_check_test.go`

Recorded sources come from the resident revision when the knowledge base is open, else from `index.ReadPayload`. `Changed` and `Removed` are set only for `ready` and `updating`.

- [ ] **Step 1: Write the failing tests**

```go
func TestStatusNothingChangedOpensNoSourceFile(t *testing.T) // after Index, chmod 000 the sources; Status: ready, no Changed, no error
func TestStatusDeepFindsSameSizeSameMtimeChange(t *testing.T) // rewrite with equal length; os.Chtimes to the recorded time; Deep: Changed has it; cheap: not
func TestStatusReportsChangedAndRemoved(t *testing.T)
func TestStatusDeepNamesAnUnreadableFile(t *testing.T)        // the error names the file
func TestStatusDoesNotLoadTheEmbedder(t *testing.T)          // loadEmbedder call count 0
func TestStatusColdKnowledgeBaseReadsTheIndexOnce(t *testing.T) // a second Status on the open engine does not read the file again
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestStatus'`
Expected: FAIL, the first case errors with a permission error (the phase 1 code hashes every file).

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: check status with one stat per file"
```

### Task 3.5: `Index` builds beside the search, catches up, then swaps

Spec §7 "`Index`: rebuild" steps 1 to 3 and "Rules that hold for both". Spec §8: "One writer per knowledge base", "`IndexSlots` bounds concurrent builds". Spec §13: "Swap", "Catch-up", "Disk before memory".

**Files:**
- Modify: `engine/index.go`, `engine/engine.go`, `engine/kb.go`
- Create: `engine/index_swap_test.go`

**Interfaces:**
- Produces (unexported):

```go
// loadedKB gains:
//   building bool
//   journal  []updateDelta        // updates that succeeded since the build started
//   readAt   map[string]index.FileState // size and time of each source when the build read it
type updateDelta struct{ Changed, Removed []string }

// engine test seams, package variables, nil in production:
var testHooks struct {
	sync.Mutex
	BeforeSwap func()                        // runs after the rename, before the published pointer moves
	AfterPublish func(kb resolvedKB, rev *index.Revision) // runs after every publish; nil in production
}
```

`Engine.Index`, in order:

1. Resolve and validate. Mark the knowledge base `building` under its write lock and clear the journal. Release.
2. Take an index slot (a semaphore of `IndexSlots`).
3. Build without any lock: load the embedder, walk, chunk, embed, record each source's size and time as it was read.
4. Take the write lock and hold it to the end.
5. Catch up: for every path in the journal and then for `ingest.Check(root, "", readAt, false)`, apply what differs to the staged revision.
6. `Commit`: write, fsync, rename.
7. Swap. Run `testHooks.BeforeSwap` between 6 and 7. Clear `building`. Release.

A build that fails or is cancelled at any step leaves the published revision, the file and the directory unchanged and clears `building`. `Status` reports `building` or `updating` while a job holds the write lock or is building.

- [ ] **Step 1: Write the failing tests**

```go
func TestIndexSwapConcurrentAsksNeverWait(t *testing.T)
// Index runs in a goroutine and blocks in its progress callback at "indexing".
// 32 goroutines each run one Ask: every one returns within 2s with Status answered and names a revision.
// Release the build: the next Ask names a higher revision.
func TestIndexKilledBeforeTheRenameKeepsTheOldIndexLive(t *testing.T)
// cancel while blocked at "indexing": CANCELED; file bytes and mtime unchanged; published revision unchanged; no temp file
func TestIndexKilledBetweenRenameAndSwapRestartsOnTheNewFile(t *testing.T)
// testHooks.BeforeSwap cancels the context; the call returns CANCELED; a fresh engine loads the new file
func TestIndexCatchUpReplaysAnUpdate(t *testing.T)
// during the build: Update one source (it returns at once with Changed 1); release; the published revision holds the new text; so does the file
func TestIndexCatchUpFindsAChangeMadeDuringTheBuild(t *testing.T)
// during the build: rewrite one source on disk without Update; release; the published revision holds the new text
func TestIndexCatchUpSeesAnUpdateThatLandsAfterCatchUp(t *testing.T)
// an Update blocked on the write lock during catch-up applies on the new revision after the swap; nothing is lost
func TestOneWriterPerKnowledgeBase(t *testing.T)            // Index and Update on one knowledge base serialize; two knowledge bases do not wait for each other
func TestIndexSlotsBoundConcurrentBuilds(t *testing.T)      // IndexSlots 1: the second of two builds does not start until the first finishes
func TestFailedWriteLeavesPublishedAndFileEqual(t *testing.T) // unwritable directory: INDEX_FAILED; published revision and file unchanged
func TestStatusReportsBuildingAndUpdating(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestIndexSwap|TestIndexKilled|TestIndexCatchUp|TestOneWriter|TestIndexSlots|TestFailedWrite|TestStatusReports'`
Expected: FAIL, the asks block or the catch-up cases publish the old text.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/ -run 'TestIndex|TestOneWriter|TestFailedWrite|TestStatusReports' -count 3`
Expected: PASS three times.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: rebuild beside the search, catch up, then swap"
```

### Task 3.6: Embedder cache, `Models()`, worker caps, the open-knowledge-base bound

Spec §8: "The engine owns the models it loads", "`IndexSlots` ... and `Workers`", "Loaded knowledge bases are bounded by `MaxOpenKBs`".

**Files:**
- Modify: `engine/engine.go`, `engine/kb.go`
- Test: `engine/models_test.go`, `engine/kbcache_test.go`

- [ ] **Step 1: Write the failing tests**

```go
func TestEmbedderIsLoadedOnce(t *testing.T)          // two knowledge bases, one profile: loadEmbedder call count 1; Models() has one entry
func TestCloseClosesModels(t *testing.T)             // a closing embedder records Close; called once per model
func TestWorkersCapReachesTheLoader(t *testing.T)    // Options.Workers 3: loadEmbedder receives LoadOptions{Workers: 3}; 0 receives GOMAXPROCS(0)
func TestMaxOpenKBsEvictsTheLeastRecentlyUsed(t *testing.T)
// MaxOpenKBs 2 and three knowledge bases: after searching A, B, C, A is no longer resident; searching A loads it again and succeeds
func TestAJobPinsItsKnowledgeBase(t *testing.T)       // an Index in progress is never evicted
func TestModelsIsSortedByLoadedAt(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestEmbedderIsLoadedOnce|TestCloseClosesModels|TestWorkersCap|TestMaxOpenKBs|TestAJobPins|TestModelsIs'`
Expected: FAIL on the worker cap or the eviction.

- [ ] **Step 3: Implement**

`embed.LoadOptions.Workers` is `e.opts.Workers`. rembed receives it as `rembed.WithWorkers(n)`; `0` is not passed.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine internal/embed
git commit -m "feat: share embedders, cap workers and bound open knowledge bases"
```

### Task 3.7: Lookups move to the hosts; hygiene tests; the acceptance test

Spec §9 "Library hygiene. Enforced by tests, not by convention." Spec §8 "Acceptance".

**Files:**
- Modify: `internal/embed/rembed.go` (delete `executableDir` and `bundledRembedCache`; delete `embed.New`), `internal/embed/load_test.go`
- Modify: `internal/app/host.go` (`bundledCacheDir()` beside `os.Executable()`, today's rules; passed as `engine.Options.CacheDir`), `internal/app/app.go`
- Create: `engine/hygiene_test.go`, `engine/acceptance_test.go`

The CLI and TUI keep today's behaviour in this task: the host finds the bundled cache and passes it explicitly; otherwise it passes `CacheDir: ""` and `AllowDownload: true`, so a first `pro` build still downloads lazily. Phase 3b replaces that with explicit provisioning.

- [ ] **Step 1: Write the failing tests**

```go
func TestEngineImportClosure(t *testing.T)
// go list -deps ./engine ./engine/enginetest: no package under internal/config, internal/settings,
// internal/rerankmodel, internal/tui, and not gopkg.in/yaml.v3
func TestEnginePackageDoesNotImportI18n(t *testing.T)
func TestClosureHasNoForbiddenCall(t *testing.T)
// AST of every .go file of every kbcli package in the closure: no os.Setenv, os.Unsetenv, os.Exit,
// os.Executable, a write to os.Stdout or os.Stderr, print, println, or the log package's default logger.
// net/http is imported by internal/retrieval only, and http.NewRequestWithContext appears in crossEncoderRerank only.
func TestExportedTypesCarryNoHostState(t *testing.T)
// AST of package engine: no yaml struct tag on an exported struct; no exported field named Home, HomeDir or Env;
// no string constant containing ".kbcli" or "KBCLI_"
func TestHomeIsUntouched(t *testing.T)              // HOME -> a temp dir; Open, Index, Status, Search, Ask, Close; the temp dir has no entries
func TestEnvironmentIsUnchanged(t *testing.T)       // snapshot before and after the same sequence
func TestAbsentModelWithoutDownloadIsProfileUnsupported(t *testing.T)
// CacheDir "" and REMBED_CACHE -> an empty temp dir; HTTPS_PROXY -> http://127.0.0.1:1 so any request fails fast;
// Index under ProfilePro with AllowDownload false -> *Error CodeProfileUnsupported; no *net.OpError in the chain
func TestAcceptanceSearchesDuringIndexAndUpdate(t *testing.T)
// -race. One knowledge base of 60 sources.
// A: Index in a goroutine, paused in its progress callback; 32 concurrent searches; each returns within 2s.
// B: an Update that changes 50 sources; 32 concurrent searches.
// For every outcome: KBs names a revision; the set of source texts in its hits is a subset of that revision's.
// Revision source sets are captured at each publish through a white-box hook.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestEngineImportClosure|TestEnginePackageDoesNot|TestClosureHas|TestExportedTypes|TestAbsentModel'`
Expected: FAIL, `TestClosureHasNoForbiddenCall` finds `os.Executable` in `internal/embed`.

- [ ] **Step 3: Implement; port the `embed` tests that used the executable-directory lookup**

`internal/app` gets a test for `bundledCacheDir` with the same cases those tests had.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/... ./internal/embed/ ./internal/app/ -count 1`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine internal/embed internal/app
git commit -m "feat: move environment and executable lookups to the hosts and test engine hygiene"
```

### Phase 3 gate

Run the phase gate in `README.md`. Tick these §13 items: Swap; Concurrency (`-race`); Hygiene; No partial state (the Update half); No change, no write; Cheap check; Catch-up; Disk before memory; `StatusRequest.Deep`. Append a phase 3 row to `docs/perf/baselines.md`, including the "Search latency during a full `pro` rebuild" row as `not measured` unless Q10 was approved. Commit as `docs: record phase 3 gate`.
