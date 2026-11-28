# Phase 5: hit locations, index format, README positioning, CHANGELOG

Spec §14 phase 5. Scope: Hit locations; index format v3; README positioning (EN and zh-CN); CHANGELOG entry.

Exit criteria: tests green; ready to tag `v0.5.0`. Tagging and pushing are the owner's action.

Index format v3 was introduced in task 1.4 (decision A5). This phase adds the chunk line-range fields and the format tests the spec names.

### Task 5.1: Ingest records line ranges

Spec §5: "**Hits carry a location.** `Source`, `Heading`, and `LineStart` / `LineEnd` for text formats or `Page` for PDF. `Chunk` today has no line range; ingest records it."

**Files:**
- Modify: `internal/index/types.go` (`Chunk.LineStart`, `Chunk.LineEnd`), `internal/ingest/types.go` (`passage` gains the fields), every file in `internal/ingest` that builds a passage: `markdown.go`, `text.go`, `split.go`, `strategies.go`, `strategy.go`, `strategy_fixed.go`, `pdf.go`, `docx.go`
- Test: `internal/ingest/lines_test.go`, `internal/index/lines_test.go`

**Interfaces:**
- Produces:

```go
// index
type Chunk struct {
	// ... today's fields
	LineStart int `json:"line_start"` // 1-based; 0 when the format has no lines (PDF, DOCX)
	LineEnd   int `json:"line_end"`
}
```

Rules:

- Markdown, text, CSV, HTML: `LineStart` is the 1-based line of the passage's first character in the decoded text and `LineEnd` the line of its last. Use the splitter's line metadata when it provides one (`go doc` the Markdown splitter's metadata keys); otherwise locate the passage in the decoded text by offset.
- PDF: `Page` as today; `LineStart` and `LineEnd` are 0.
- DOCX: the reader emits Markdown; record the lines of that emitted text; `Page` is 0 as today.
- No chunk's text, ID or ordinal changes. `TestSystemPromptIsStable` and the `ingest` chunking tests must pass without an assertion change; that is the proof.
- The chunker version does not move: the embedded text is the same, so an existing index is not stale. It simply carries no line ranges until it is rebuilt.

- [ ] **Step 1: Write the failing tests**

```go
func TestMarkdownChunksCarryLineRanges(t *testing.T) // three headed sections: ranges are ascending, the first starts at 1, each range contains its heading's line
func TestTextChunksCoverTheFile(t *testing.T)         // union of ranges is 1..last line; adjacent ranges touch or overlap by the overlap size
func TestCSVAndHTMLChunksCarryLines(t *testing.T)
func TestPDFChunksReportPageNotLines(t *testing.T)    // Page > 0; LineStart == LineEnd == 0
func TestChunkTextIsUnchanged(t *testing.T)           // the same inputs as before the change: Text, Body and ID equal constants recorded from v0.4.1 behaviour
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/ingest/ -run 'TestMarkdownChunksCarry|TestTextChunksCover|TestCSVAndHTML|TestPDFChunksReport|TestChunkTextIsUnchanged'`
Expected: FAIL, `unknown field 'LineStart'`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/ingest/ ./internal/index/`
Expected: PASS, with no existing assertion changed.

- [ ] **Step 5: Commit**

```sh
git add internal/index/types.go internal/ingest
git commit -m "feat: record a line range on every text chunk"
```

### Task 5.2: Hits report line ranges and pages

Spec §13: "Hits report line ranges and PDF pages."

**Files:**
- Modify: `engine/search.go` (`hitFrom`)
- Test: `engine/hit_location_test.go`

`Hit.Lines` is `{LineStart, LineEnd}` from the chunk; `Hit.Page` is the chunk's `Page`. `Hit.Path` is `filepath.Join(KB.Root, filepath.FromSlash(Hit.Source))`.

- [ ] **Step 1: Write the failing test**

```go
func TestHitsReportLineRanges(t *testing.T)    // a Markdown knowledge base: Lines.Start >= 1 and Lines.End >= Lines.Start
func TestHitsReportPDFPages(t *testing.T)      // the small PDF fixture from the ingest tests: Page >= 1; Lines is the zero range
func TestHitPathIsAbsoluteAndExists(t *testing.T)
func TestHitsFromAnOldIndexHaveNoLines(t *testing.T) // an index built by the task 1.4 v2 fixture: Lines is the zero range; no error
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./engine/ -run 'TestHitsReport|TestHitPathIs|TestHitsFromAnOldIndex'`
Expected: FAIL, `Lines` is the zero range for Markdown.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify it passes**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: report line ranges and pages on hits"
```

### Task 5.3: Index format tests: v3 round trip; v1 and v2 files load

Spec §13: "Index format: v3 round trip; v1 and v2 files load."

**Files:**
- Create: `internal/index/testdata/v041.kbvec` (an index written by the `v0.4.1` binary: three Markdown files, lite profile)
- Create: `internal/index/format_v3_test.go`, `engine/format_test.go`

- [ ] **Step 1: Write the failing test**

```go
func TestV041IndexLoadsAndIsNotStale(t *testing.T) // engine
// build the fixture with `git worktree` at v0.4.1: `kbcli index <dir> --yes` with HOME in a temp dir; commit the bytes.
// Open it with ProfileLite: Status ready, StaleFields empty, SourceTag "".
// Index it again with v0.5.0 code: the new file is version 3; both load; Chunks equal; chunk IDs equal; the new one has line ranges.
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./engine/ -run TestV041IndexLoadsAndIsNotStale`
Expected: FAIL, the fixture file does not exist.

- [ ] **Step 3: Add the fixture and make it pass**

Task 1.4's `TestV3RoundTrip`, `TestV1AndV2FilesLoad` and this test are the three the spec names. Delete nothing else.

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/index/ ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/index/testdata/v041.kbvec internal/index/format_v3_test.go engine/format_test.go
git commit -m "test: pin index format v3 and the v0.4.1 file"
```

### Task 5.4: README positioning and the CHANGELOG entry

Spec §11 "Release", "README". Spec §17 answer 1.

**Files:**
- Modify: `README.md` (line 16 and the dependency table row for langchain-golang), `README.zh-CN.md` (line 16 and the same row), `CHANGELOG.md`
- Test: `internal/app/readme_test.go`

The bullet `**The TUI is the whole product.**` in `README.md` and `**TUI 就是整个产品。**` in `README.zh-CN.md` are replaced. The new English bullet:

> - **One engine, a TUI and a CLI on top of it.** Everything kbcli knows about retrieval and grounded answering is the public `github.com/ProjAnvil/kbcli/engine` package. `kbcli` opens a two-pane chat with ranked evidence, `:settings` for all 52 settings, `:reindex`, multi-window tabs and a first-run setup wizard, and the commands manage the index. A host imports the engine and gets the same pipeline. Nothing else needs to be running. No browser, no localhost port, no separate front end.

The new Chinese bullet:

> - **一个引擎，上面是 TUI 和 CLI。** kbcli 的检索和有依据问答能力都在公共包 `github.com/ProjAnvil/kbcli/engine` 里。运行 `kbcli` 即可打开两栏聊天（左会话、右排名证据）、包含全部 52 个设置的 `:settings`、`:reindex`、多窗口标签栏，以及首次运行的设置向导；子命令负责管理索引。宿主 import engine 包，用的是同一条流水线。不需要再跑别的东西；无浏览器、无 localhost 端口、无独立前端。

The sentence at `README.md:32` and its Chinese equivalent stay as they are. The dependency table row names `v0.14.4`. No other sentence changes. The rest of both READMEs (commands, settings, tutorials) is not rewritten in this batch.

`CHANGELOG.md`: a `## [0.5.0] - 2026-11-27` entry above `[Unreleased]`, in the Keep a Changelog format the file uses, with `### Added`, `### Changed`, `### Fixed`:

- Added: the `engine` package and `engine/enginetest`; `kbcli status` and `kbcli model download`; several `--dir` for `kbcli search`, `kbcli ask` and `kbcli reindex`; hit line ranges and pages; `deep_rag` intent mode for hosts.
- Changed: kbcli is one engine with the TUI and the CLI as hosts; `langchain-golang v0.14.4`; index files are written as version 3 (older files still load); `kbcli search --json` prints one JSON object; models live under `~/.kbcli/model/` and commands no longer download them on demand.
- Fixed: a symlinked root indexes its files instead of zero; a build that produces zero chunks writes no index file.

The date is the day the entry was written; the owner adjusts it when tagging.

- [ ] **Step 1: Write the failing test**

```go
func TestReadmePositionsTheEngine(t *testing.T)
// README.md and README.zh-CN.md do not contain "The TUI is the whole product." or "TUI 就是整个产品。";
// both contain "github.com/ProjAnvil/kbcli/engine"; README.md still contains "No other ProjAnvil repository is imported at build time or at run time.";
// CHANGELOG.md contains "## [0.5.0]" above "## [0.4.1]".
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/app/ -run TestReadmePositionsTheEngine`
Expected: FAIL, the sentence is still there.

- [ ] **Step 3: Edit the three files**

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/app/ -run TestReadmePositionsTheEngine && git diff --stat README.md README.zh-CN.md`
Expected: PASS; two small diffs.

- [ ] **Step 5: Commit**

```sh
git add README.md README.zh-CN.md CHANGELOG.md internal/app/readme_test.go
git commit -m "docs: position kbcli as one engine with a TUI and a CLI"
```

### Phase 5 gate

Run the phase gate in `README.md`. Tick these §13 items: Hits report line ranges and PDF pages; Index format (v3 round trip; v1 and v2 files load); Cross-compile matrix unchanged. Every §13 item is now ticked except the `pro` rows that depend on Q10. Append a phase 5 row to `docs/perf/baselines.md`. Commit as `docs: record phase 5 gate`.

Then stop and run the whole-branch review (`superpowers:requesting-code-review`).
