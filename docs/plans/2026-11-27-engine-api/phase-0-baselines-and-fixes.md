# Phase 0: baselines, API golden scaffolding, two fixes

Spec §14 phase 0, read with spec §19 rulings 6 and 11. Exit criteria: regression tests for the symlinked root and the zero-chunk write; performance baselines recorded; the API golden tool exists and is tested.

Work in the worktree `/Users/yuhaochen/Documents/codebase/projanvil/kbcli-engine` on branch `feat/engine-api`. Run every command from its root.

### Task 0.1: Bump langchain-golang to v0.14.4

Spec §11: "langchain-golang moves `v0.14.3` → `v0.14.4` to match Sentia (verified green)." Spec §19 ruling 11: first.

**Files:**
- Modify: `go.mod`, `go.sum`

- [ ] **Step 1: Record the baseline test output**

Run: `go test ./... 2>&1 | tee /tmp/kbcli-before-bump.txt`
Expected: every package `ok`.

- [ ] **Step 2: Bump offline**

Run: `GOPROXY=off go get github.com/projanvil/langchain-golang@v0.14.4 && GOPROXY=off go mod tidy && grep langchain-golang go.mod`
Expected: `github.com/projanvil/langchain-golang v0.14.4`, and no other `require` line changes version.
If `go get` reports the module is not in the local cache, stop and report: the bump needs the network.

- [ ] **Step 3: Verify**

Run: `make vet test`
Expected: the same packages pass as in step 1. If a package fails to build or a test fails, fix only a mechanical rename reported by the compiler. If a behaviour test fails, stop and report the output; do not change behaviour to make it pass.

- [ ] **Step 4: Commit**

```sh
git add go.mod go.sum
git commit -m "chore: bump langchain-golang to v0.14.4"
```

### Task 0.2: API golden dumper

Spec §11: "A CI check diffs the exported API against a golden file. The typed vocabularies and the settings catalog are part of that snapshot." This task builds the dumper. The engine snapshot and the CI step come with task 1.12.

**Files:**
- Create: `internal/apigolden/apigolden.go`
- Create: `internal/apigolden/apigolden_test.go`
- Create: `internal/apigolden/testdata/fixture/a.go`, `internal/apigolden/testdata/fixture/b.go`
- Create: `internal/apigolden/testdata/fixture.golden`
- Create: `internal/apigolden/testdata/quiet/a.go`, `internal/apigolden/testdata/quiet/b.go`, `internal/apigolden/testdata/quiet.golden`

**Interfaces:**
- Produces: `func Dump(dir string) (string, error)`

`Dump` parses every non-test `.go` file in `dir` and returns the exported surface as Go source text:

- exported `func`, `type`, `const`, `var` declarations, and exported methods of exported types;
- function and method bodies removed; doc comments removed; line comments inside declarations removed;
- struct fields: exported ones only; interface methods: exported ones only;
- sorted by declaration name, then by receiver type for methods;
- one blank line between declarations; the result passes through `go/format.Source`;
- a first line `// api of <package name>`, read from the package clause (a clause carries only the name, not the import path).

**Steps:**

- [ ] **Step 1: Write the failing tests**

```go
func TestDumpFixture(t *testing.T)                 // Dump("testdata/fixture") equals testdata/fixture.golden
func TestDumpIgnoresDocsAndUnexported(t *testing.T) // fixture and quiet differ only in doc comments, an unexported func and an unexported struct field
```

`fixture` holds: one exported const block with typed string constants, one exported struct with an exported and an unexported field, one exported interface with two methods, one exported func, one method on the struct, one unexported func, and a doc comment on each declaration. `quiet` is the same surface with different doc text and the unexported helper renamed. Write `fixture.golden` by hand in the format above; the test fails until `Dump` produces exactly it.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/apigolden/`
Expected: FAIL, `undefined: Dump`.

- [ ] **Step 3: Implement `Dump`**

Use `go/parser.ParseDir` with a filter that skips `_test.go` files, `go/ast`, `go/printer` and `go/format`. Standard library only; no new dependency.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/apigolden/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/apigolden
git commit -m "feat: add exported API golden dumper"
```

### Task 0.3: A symlinked root indexes the same as the real path

Spec §2: "A symlinked root indexes **0 files and exits 0**". Spec §7: "Roots are resolved."

Cause: `filepath.WalkDir` calls `os.Lstat` on its root, so a symlink to a directory is reported as a non-directory and the walk visits nothing.

**Files:**
- Modify: `internal/ingest/walk.go` (`walk`)
- Test: `internal/ingest/walk_symlink_test.go` (new file), `internal/app/build_symlink_test.go` (new file)

**Interfaces:**
- Produces: no signature change. `ingest.Walk` now follows a symlinked root and still returns paths under the root it was given.

- [ ] **Step 1: Write the failing tests**

```go
func TestWalkFollowsSymlinkedRoot(t *testing.T) // ingest
// dir holds a.md and sub/b.md; link -> dir.
// got := Walk(link, DefaultOptions())
// len(got) == 2; filepath.Rel(link, p) for each equals the relative name from Walk(dir, ...);
// every path has link as its prefix.

func TestBuildSymlinkedRootIndexesSameChunkCount(t *testing.T) // app
// Build(ctx, link, "", nil) and Build(ctx, dir, "", nil) return the same count, and it is 2.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/ingest/ -run TestWalkFollowsSymlinkedRoot && go test ./internal/app/ -run TestBuildSymlinkedRoot`
Expected: FAIL, `got 0 paths, want 2` and `got 0 chunks, want 2`.

- [ ] **Step 3: Implement**

In `walk`: after `absRoot`, `resolved, err := filepath.EvalSymlinks(absRoot)`; on success and when `resolved != absRoot`, walk `resolved` and rewrite every collected path back under `absRoot` with `filepath.Rel` and `filepath.Join`. The two root checks inside the callback (`p == absRoot`, skipping the walk root) must compare against the directory actually walked.

- [ ] **Step 4: Run to verify they pass, then the whole suite**

Run: `go test ./internal/ingest/ ./internal/app/ ./internal/cli/ && make test`
Expected: PASS, and no existing test changes.

- [ ] **Step 5: Commit**

```sh
git add internal/ingest/walk.go internal/ingest/walk_symlink_test.go internal/app/build_symlink_test.go
git commit -m "fix: index a symlinked root instead of zero files"
```

### Task 0.4: Zero chunks writes no index file

Spec §19 ruling 6: "An `Index` that produces zero chunks, for any reason, returns success, writes no `.kbvec`, and leaves an existing one untouched."

Verified on `v0.4.1`: a folder with no supported files, or whose only supported files are empty or whitespace, prints `chunks indexed: 0`, exits 0 and writes an empty `.kbvec`.

**Files:**
- Modify: `internal/app/app.go` (`build`, after the indexing loop), `internal/cli/index.go` (the summary lines of `index` and `reindex`)
- Test: `internal/app/zero_chunk_test.go` (new file), `internal/cli/index_zero_test.go` (new file)

**Interfaces:**
- Produces: no signature change. `App.Build` returns `(0, nil)` and does not save when the build produced zero chunks. The workspace setting is still recorded, as today.

- [ ] **Step 1: Write the failing tests**

```go
func TestBuildZeroChunksWritesNoIndex(t *testing.T) // app
// dir holds an empty a.md and a whitespace-only b.txt. Build(ctx, dir, "", nil) returns 0 and a nil error;
// <dir>/.kbvec does not exist.

func TestBuildFolderWithoutSupportedFilesWritesNoIndex(t *testing.T) // app
// dir holds only notes.exe. Same result: 0, nil, no .kbvec.

func TestBuildZeroChunksLeavesAnExistingIndexUntouched(t *testing.T) // app
// build a real index; empty every source; build again to the same path:
// the file's bytes and modification time are unchanged.

func TestIndexReportsNoIndexWritten(t *testing.T) // cli
// `kbcli index <empty-folder> --yes` exits 0; output contains "chunks indexed: 0" and "no index written";
// it does not contain "index:".
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/app/ -run 'TestBuildZeroChunks|TestBuildFolderWithoutSupportedFilesWrites' && go test ./internal/cli/ -run TestIndexReportsNoIndexWritten`
Expected: FAIL, `<dir>/.kbvec` exists.

- [ ] **Step 3: Implement**

In `build`, after the loop: when `store.Len() == 0`, skip the `saving` progress and `Save`, keep the workspace-setting write, skip `install`, report `ProgressDone`, and return `0, nil`. The CLI prints `chunks indexed: 0` and `no index written` instead of the `index:` and `elapsed:` lines, for both `index` and `reindex`.

- [ ] **Step 4: Run everything**

Run: `make test`
Expected: PASS. If an existing test relied on a zero-chunk build writing a file, stop and report which one; do not edit a test under `internal/cli` or `internal/tui`.

- [ ] **Step 5: Commit**

```sh
git add internal/app/app.go internal/app/zero_chunk_test.go internal/cli/index.go internal/cli/index_zero_test.go
git commit -m "fix: write no index file for a build that produced zero chunks"
```

### Task 0.5: Behaviour anchors for the migration

These are characterization tests. They pass on the first run; that is their check. They exist so phases 1 to 5 can prove the CLI text output, the settings catalog and the agent prompt did not move.

**Files:**
- Create: `internal/cli/golden_test.go`, `internal/cli/testdata/golden/{index,reindex,search,update}.golden`
- Create: `internal/config/catalog_golden_test.go`, `internal/config/testdata/catalog.golden.json`
- Create: `internal/agent/prompt_stable_test.go`
- Test fixture: `internal/cli/testdata/corpus/` (three short `.md` files with distinct keywords; one Chinese)

`search --json` has no golden: its shape changes in task 4.4 (ruling 8).

**Interfaces:**
- Produces (test only): `func runGolden(t *testing.T, name string, args ...string) string` in `internal/cli/golden_test.go`.

- [ ] **Step 1: Write the anchors**

```go
func TestCliOutputGolden(t *testing.T) // cli
// Each case builds a fresh temp copy of testdata/corpus and runs the command through NewRootCmd
// with SetOut/SetErr captured. Before comparing, replace the temp root with "<dir>" and the
// "elapsed: ..." line with "elapsed: <elapsed>".
// cases: index <dir> --yes | reindex | search "retry backoff" --top-k 2 | update <dir>

func TestFieldCatalogGolden(t *testing.T) // config
// json.Marshal(config.Fields()) equals testdata/catalog.golden.json; 52 entries; 8 groups.

func TestSystemPromptIsStable(t *testing.T) // agent
// sha256 of systemPrompt(i18n.LangEn, "") and systemPrompt(i18n.LangZh, "") equals two constants
// computed from the current text. Comment each constant with the first line of the prompt.
```

Use `t.TempDir()` plus `t.Setenv("HOME", tmp)` for every CLI case so `~/.kbcli` is never touched. Pass a `config.Config` with `QueryTranslation: "off"` and `CondenseEnabled: false`, so no case can reach a language model; `HTTPS_PROXY` set to `http://127.0.0.1:1` makes any attempt fail loudly.

- [ ] **Step 2: Run to verify they pass against `v0.4.1` behaviour**

Run: `go test ./internal/cli/ -run TestCliOutputGolden && go test ./internal/config/ -run TestFieldCatalogGolden && go test ./internal/agent/ -run TestSystemPromptIsStable`
Expected: PASS. If a golden is not deterministic across two runs, find what varies (a path, a time, map order) and mask that; never loosen the comparison.

- [ ] **Step 3: Commit**

```sh
git add internal/cli/golden_test.go internal/cli/testdata internal/config/catalog_golden_test.go internal/config/testdata internal/agent/prompt_stable_test.go
git commit -m "test: anchor CLI output, settings catalog and agent prompt"
```

### Task 0.6: Performance baselines

Spec §12. The owner approved downloading the `pro` embedding model on 2026-11-28. It goes straight to the location ruling 5 gives it, `~/.kbcli/model/rembed/`, so later phases use the same files.

**Files:**
- Create: `internal/retrieval/bench_test.go`, `internal/embed/bench_test.go`
- Create: `internal/index/size_test.go`
- Create: `docs/perf/baselines.md`

**Interfaces:**
- Produces (test only):
  - `BenchmarkLiteHybridSearch`: 2,124 chunks built with the local hash embedder; one hybrid search per op, no LLM.
  - `TestIndexBytesPerChunk`: logs `size / chunks` for a 2,124-chunk index; asserts nothing.
  - `BenchmarkProIndexBuild` (in `internal/embed`): embeds the 2,124-chunk corpus through the neural model with `embed.Load("rembed", "", LoadOptions{CacheDir: os.Getenv("KBCLI_BENCH_MODEL_ROOT")})`; one full build per op. It exists only from task 1.3 on; until then measure with the v0.4.1 path described in step 3.
  - `BenchmarkProLocalMaxSimRerank`, `BenchmarkProHybridSearch` (in `internal/retrieval`): 50 candidates through `local_maxsim`; one hybrid search over a 2,124-chunk neural index.
  - Every `pro` benchmark and the `pro` setup skip with `t.Skip("set KBCLI_BENCH_MODEL_ROOT to the model cache root")` when the variable is empty.

Since task 0.6 runs before task 1.3, write the `pro` benchmarks in this task against today's API (`embed.New("rembed", "")`, `retrieval.New` with `RerankType: config.RerankLocalMaxSim`), gated by `KBCLI_BENCH_MODEL_ROOT` through `t.Setenv("REMBED_CACHE", root)`. Tasks 1.1 and 1.3 port them with the rest of their packages.

- [ ] **Step 1: Write the benchmark and the size test**

Corpus for every benchmark: 2,124 chunk bodies of about 600 bytes, mixed English and Chinese, built deterministically from a seeded generator so every phase measures the same input. Put the generator in one test helper under `internal/testcorpus` so `retrieval`, `embed` and later `engine` share it.

- [ ] **Step 2: Measure `lite`**

```sh
go test ./internal/retrieval/ -run '^$' -bench BenchmarkLiteHybrid -benchmem -count 5 | tee /tmp/bench-lite.txt
go test ./internal/index/ -run TestIndexBytesPerChunk -v
sysctl -n machdep.cpu.brand_string; sysctl -n hw.ncpu
```

- [ ] **Step 3: Download the `pro` model once, to its final place**

```sh
go build -o /tmp/kbcli-v041 ./cmd/kbcli
mkdir -p "$HOME/.kbcli/model/rembed"
tmp=$(mktemp -d); printf '# probe\n\nprobe text\n' > "$tmp/p.md"
HOME="$tmp/home" REMBED_CACHE="$HOME/.kbcli/model/rembed" /tmp/kbcli-v041 index "$tmp/p.md" --yes --embedder rembed
ls -la "$HOME/.kbcli/model/rembed/intfloat--multilingual-e5-small/"
```

Expected: six files, `model.safetensors` about 450 MB. This is a network download the owner approved. If it fails, write `not measured: download failed (<error>)` in every `pro` row and continue; do not retry in a loop.

- [ ] **Step 4: Measure `pro`**

```sh
export KBCLI_BENCH_MODEL_ROOT="$HOME/.kbcli/model/rembed"
go test ./internal/embed/ -run '^$' -bench BenchmarkProIndexBuild -benchtime 1x -count 3 | tee /tmp/bench-pro-build.txt
go test ./internal/retrieval/ -run '^$' -bench 'BenchmarkPro' -benchmem -count 5 | tee /tmp/bench-pro-search.txt
```

- [ ] **Step 5: Write `docs/perf/baselines.md`**

One table with a row per spec §12 path and these columns: `Phase`, `Date`, `Machine`, `Value`, `Command`. Fill every row: `lite` retrieval (median, min and max of five runs), `pro` embedding (seconds per full build of 2,124 chunks and chunks per second), `Update` rewrite (bytes per chunk), `Search` over several knowledge bases (`not measured: capability arrives in phase 4`), `Status` check (`arrives in phase 3`), search latency during a full `pro` rebuild (`idle p50 recorded here; during-rebuild from phase 3`), `pro` `local_maxsim` rerank (median ns per query), model load (hash and neural). Add a second table for the cross-compile record with the five targets.

- [ ] **Step 6: Commit**

```sh
git add internal internal/testcorpus docs/perf/baselines.md
git commit -m "test: add retrieval and embedding benchmarks and record performance baselines"
```

### Phase 0 gate

Run the phase gate in `README.md`. For the §13 checklist tick `Symlinked root`. Append a phase 0 row to `docs/perf/baselines.md`. Commit as `docs: record phase 0 gate`.
