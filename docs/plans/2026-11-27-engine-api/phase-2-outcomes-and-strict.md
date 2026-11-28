# Phase 2: outcomes, the Strict policy, pinned intent, `enginetest`, the TUI status line

Spec §14 phase 2, read with spec §19 rulings 1 and 10. Scope: `StageReport`, `Status`, `PolicyStrict`; `IntentModeDeepRAG`; `enginetest`; the TUI status line consumes the reports.

Exit criteria: the strict matrix is green inside kbcli.

Decision A1 in `README.md`: the pipeline keeps failing open and reports; `engine` enforces the policy. Decision A10: the TUI reads the typed reports through a `StatusView` and its tests feed reports.

Spec §6 is the table this phase implements, minus its `memory` row (ruling 9). Read it before every task.

### Task 2.1: `Search` under `PolicyStrict`

**Files:**
- Create: `engine/policy.go`, `engine/policy_test.go`
- Modify: `engine/search.go`

**Interfaces:**
- Produces (unexported):

```go
// strictSearchError returns the first stage of a search that did not run as configured, or nil.
func strictSearchError(runs []retrieval.Run, modelNil bool) *Error
```

| Stage, in this order | Fails when | Code | `Stage` |
|---|---|---|---|
| condense | `Ran == "rule"` | `MODEL_REQUIRED` when `modelNil`, else `STAGE_FAILED` | condense |
| translation | `Err != nil` (`Ran == "skipped"`) | `MODEL_REQUIRED` when `modelNil`, else `STAGE_FAILED` | translation |
| transform | `Configured != "none"` and `Ran == "none"` | `MODEL_REQUIRED` when `modelNil`, else `STAGE_FAILED` | transform |
| retrieval | `Err != nil` | `RETRIEVAL_FAILED` | retrieval |
| rerank | `Err != nil` | `STAGE_FAILED` | rerank |

A stage that reported `not_needed`, `same_language`, `disabled`, or its own configured value never fails. Stale ingest settings under `PolicyStrict` are `INDEX_INCOMPATIBLE` with `Stage: StageIndex` and `KB` set; under `PolicyLenient` they are a `WarningStaleIndex`. An embedder that differs from the request's is never an error on a search under either policy (ruling 3). Zero hits is a normal return under both policies (ruling 1). On any error `Search` returns a nil `SearchOutcome`.

Remove `TestStrictIsRejectedUntilPhase2`.

- [ ] **Step 1: Write the failing tests**

```go
func TestStrictSearchFailsOnCondenseRule(t *testing.T)     // history, a model whose condense reply fails, a question with a pronoun
func TestStrictSearchFailsOnTranslationSkipped(t *testing.T)
func TestStrictSearchFailsOnTransformFallback(t *testing.T)
func TestStrictSearchFailsOnRerankFallback(t *testing.T)   // ProfileCustom, rerank llm, failing model
func TestStrictSearchFailsOnStaleIngestSettings(t *testing.T) // IndexIncompatible, StageIndex, KB set
func TestStrictSearchIgnoresADifferentEmbedder(t *testing.T)  // a file built by a fake neural domain: hits returned, no error
func TestStrictSearchZeroHitsIsANormalReturn(t *testing.T)
func TestStrictSearchWithoutModelFailsWhenTheStageNeedsIt(t *testing.T) // ModelRequired, StageCondense
func TestStrictSearchSucceedsWhenEveryStageRan(t *testing.T)            // same_language and not_needed are not failures
func TestLenientSearchIsUnchangedByReports(t *testing.T)                // same inputs as the first case: hits returned, the report carries Err
```

Build the scripted model with `enginetest.NewModel().On(<system prompt substring>, enginetest.Script{Err: ...})`.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestStrictSearch|TestLenientSearch'`
Expected: FAIL, the strict cases get hits and a nil error instead of `*Error`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: enforce the strict policy on search"
```

### Task 2.2: `IntentModeDeepRAG` and the intent stage

Spec §4.1: "`IntentModeDeepRAG` is a new mode value: no classifier is built, every query takes the full retrieval pipeline." Spec §13: "Pinned intent".

**Files:**
- Modify: `internal/intent/intent.go` (`ModeDeepRAG`), `internal/agent/answer.go` (`AnswerOptions.IntentMode`, `AnswerResult.Intent`), `engine/ask.go`
- Test: `internal/intent/deep_rag_test.go`, `internal/agent/answer_intent_test.go`, `engine/ask_intent_test.go`

**Interfaces:**
- Produces:

```go
package intent

const ModeDeepRAG = "deep_rag"

// internal/agent
// AnswerOptions gains: IntentMode string
// AnswerResult gains:  Intent retrieval.Run // Name "intent"

// engine, unexported
var newClassifier = intent.New // a package variable so a test can count constructions
func strictIntentError(run retrieval.Run, modelNil bool) *Error
```

`intent.New(ModeDeepRAG, ...)` returns a classifier whose `Classify` is `Decision{Intent: DeepRAG, Engine: "deep_rag", Reason: "pinned"}` and never calls `complete`. The engine does not build even that: with `IntentDeepRAG` it passes no classifier and the answer object reports `deep_rag` / `deep_rag` itself, then takes the `SearchWithHistory` route.

Intent `Run`: `Configured` is the mode; `Ran` is `off` for `off`, `deep_rag`, `llm` when the model decided, `rule` when the rule router decided; `Err` is the model error when the rule router took over. Under `PolicyStrict`, `Ran == "rule"` with `Configured` `binary` or `adaptive` fails with `STAGE_FAILED` (or `MODEL_REQUIRED` when `Model` was nil), `Stage: StageIntent`.

- [ ] **Step 1: Write the failing tests**

```go
func TestDeepRAGClassifierIsPinned(t *testing.T)          // intent: a complete that fails the test if called
func TestDeepRAGNeverConstructsClassifier(t *testing.T)   // engine: newClassifier call count 0; the model saw no intent prompt
func TestDeepRAGStageReportsDeepRAG(t *testing.T)         // StageReport{Name: StageIntent, Configured: "deep_rag", Ran: "deep_rag"}
func TestIntentOffReportsOffOff(t *testing.T)
func TestStrictIntentRuleFails(t *testing.T)              // adaptive, failing model: STAGE_FAILED, StageIntent
func TestLenientIntentRuleFallsBack(t *testing.T)         // adaptive, failing model: answered; report Ran "rule" with Err
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/intent/ ./engine/ -run 'TestDeepRAG|TestIntentOff|TestStrictIntent|TestLenientIntent'`
Expected: FAIL, `undefined: ModeDeepRAG`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/intent/ ./internal/agent/ ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/intent internal/agent engine
git commit -m "feat: add the pinned deep RAG intent mode and the intent stage report"
```

### Task 2.3: The generation stage report; no re-run under Strict

Spec §6 table row `generation`. Spec §5: "`LIMIT_REACHED`".

**Files:**
- Modify: `internal/agent/answer.go` (`AnswerOptions.RetryStream`; `AnswerResult.Generation`, `AnswerResult.LimitReached`), `engine/ask.go`
- Test: `internal/agent/answer_stages_test.go`, `engine/ask_stages_test.go`

**Interfaces:**
- Produces:

```go
// internal/agent
// AnswerOptions gains: RetryStream bool // false: a failed stream is not re-run through Invoke
// AnswerResult gains:  Generation retrieval.Run // Configured "always"; Ran "model" | "extractive"
//                      LimitReached bool
```

Generation: `Ran` is `model` when the model produced the answer and `extractive` when the fallback did; `Err` is the model error. `LimitReached` is true when the agent stopped because it used all `MaxToolRounds`. Find the recursion-limit error in langchain-golang's `langgraph` package (`go doc`); if there is no exported sentinel, `LimitReached` stays false and the task's commit message says so.

Engine under `PolicyStrict`: `RetryStream` false. `Generation.Ran == "extractive"` fails with `STAGE_FAILED`, `StageGeneration`. `LimitReached` fails with `LIMIT_REACHED`, `StageGeneration`. Under `PolicyLenient` nothing changes.

- [ ] **Step 1: Write the failing tests**

```go
// internal/agent
func TestStrictGenerationFailureIsNotRerun(t *testing.T)   // RetryStream false, Stream fails: Invoke call count 0
func TestLenientGenerationFailureRerunsOnce(t *testing.T)  // RetryStream true: exactly one Invoke
func TestGenerationRunValues(t *testing.T)                // model, extractive
// engine
func TestStrictGenerationFailureFails(t *testing.T)       // STAGE_FAILED, StageGeneration, no Outcome
func TestStrictStreamFailureDoesNotRerun(t *testing.T)
func TestStrictLimitReached(t *testing.T)                 // a stub agent that returns LimitReached: LIMIT_REACHED
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/agent/ ./engine/ -run 'TestStrictGeneration|TestLenientGeneration|TestGenerationRun|TestStrictStream|TestStrictLimit'`
Expected: FAIL, `undefined` for the new fields.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/agent/ ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add internal/agent engine
git commit -m "feat: report the generation stage and stop re-running under strict"
```

### Task 2.4: Outcome statuses, the golden Outcomes, hook safety, the retrieval fault

Spec §6 status table. Spec §13: "Status contract: one golden `Outcome` per `Status`."

**Files:**
- Create: `engine/outcome.go`, `engine/outcome_test.go`, `engine/testdata/outcomes/{answered,degraded,extractive,refused,failed}.json`, `engine/hook_test.go`, `engine/search_fault_test.go`
- Modify: `engine/ask.go`, `engine/search.go`

**Interfaces:**
- Produces (unexported):

```go
func outcomeStatus(gen, intent retrieval.Run, runs []retrieval.Run, lenient bool) Status
```

| Status | When |
|---|---|
| `refused` | the index stage ran `ready` and retrieval returned no hits; `Answer` is today's refusal text; the model was not called (ruling 1) |
| `extractive` | Lenient only: `Generation.Ran == "extractive"` |
| `degraded` | Lenient only: the model answered and any of intent, condense, translation, transform, retrieval, rerank fell back |
| `answered` | otherwise |

`Outcome.Hits` is in ledger order: `[n]` in `Answer` is `Hits[n-1]`. `Outcome.KBs` is in request order, one `IndexInfo` per knowledge base at the revision the answer was produced from.

- [ ] **Step 1: Write the failing tests**

```go
func TestOutcomeStatusAnswered(t *testing.T)
func TestOutcomeStatusRefused(t *testing.T)                    // also under PolicyStrict: a normal return
func TestOutcomeStatusExtractive(t *testing.T)
func TestOutcomeStatusDegraded(t *testing.T)                   // Lenient with one fallback per stage, table-driven
func TestOutcomeFailedIsAnError(t *testing.T)                  // no Outcome comes back with an error
func TestOutcomeGolden(t *testing.T)                          // five files; durations zeroed, temp paths as "<tmp>", BuiltAt zero
func TestOnStageHookMayCallTheEngine(t *testing.T)             // the hook calls Models() and Status(); no deadlock; returns in 5s
func TestHooksAreNeverConcurrent(t *testing.T)                 // a mutex in each hook is held across a small sleep; -race clean
func TestStrictSearchRetrievalFault(t *testing.T)              // loadEmbedder (from task 1.6) returns an embedder that fails on a marked query: RETRIEVAL_FAILED, StageRetrieval, no hits
func TestLenientSearchRetrievalFaultIsUnchanged(t *testing.T)  // empty hits, nil error, the report carries Err
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/ -run 'TestOutcome|TestOnStageHook|TestHooksAreNever|TestStrictSearchRetrievalFault|TestLenientSearchRetrievalFault'`
Expected: FAIL, `undefined: outcomeStatus` (or wrong statuses).

- [ ] **Step 3: Implement; write the golden files by hand**

Write each golden from the contract, not by regenerating it from the code, then make the test pass. That is what makes the file a contract.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./engine/`
Expected: PASS.

- [ ] **Step 5: Commit**

```sh
git add engine
git commit -m "feat: derive outcome statuses and pin them as golden files"
```

### Task 2.5: `engine/enginetest`: fault injector and the strict matrix

Spec §13: "`engine/enginetest` ships the same machinery for hosts: a scripted `language.ChatModel` fake, the stage fault injector, and the strict matrix as a suite a host runs in its own repository against its own wiring. The public `engine` package carries no test hook."

**Files:**
- Create: `engine/enginetest/faults.go`, `engine/enginetest/matrix.go`, `engine/enginetest/fixture.go`, `engine/enginetest/doc.go`, `engine/enginetest/faults_test.go`, `engine/enginetest/matrix_test.go`

**Interfaces:**
- Produces: the `Fault*` constants, `Failing`, `Wiring`, `Fixture`, `History`, `RunStrictMatrix` as in `contract.md`.

`Failing(stage)` returns a `Model` with one script whose `Err` is `errors.New("enginetest: injected <stage> fault")` and whose matcher is a substring of the system prompt kbcli sends for that stage. Take each substring from `internal/i18n/strings_en.go` and the prompt constants in `internal/retrieval`; name the source in a comment next to each matcher. The `generation` matcher is the start of the agent's system prompt; it is tried last.

`RunStrictMatrix` runs the ten cases in `contract.md`. It fails with a clear message when a fault did not trigger (the call succeeded), so a changed prompt cannot make the matrix pass vacuously. The `index/unsearchable` case writes a `.kbvec` whose header width is 16 by hand.

- [ ] **Step 1: Write the failing tests**

```go
func TestFailingMatchesItsOwnStageOnly(t *testing.T) // for each fault: the model fails the prompt of its stage and answers every other with "ok"
func TestRunStrictMatrixPassesAgainstKbcli(t *testing.T)
// engine.Open({}), Index(Fixture) under ProfileCustom, RunStrictMatrix(t, Wiring{...})
func TestRunStrictMatrixDetectsAMissingFault(t *testing.T) // a Wiring whose Options disable the stage of one case must fail that case, not skip it
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./engine/enginetest/`
Expected: FAIL, `undefined: Failing`.

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run to verify they pass, then regenerate the golden**

Run: `go test -race ./engine/... && go test ./engine/ -run TestAPIGoldenMatches -update && git diff --stat engine/testdata/api.txt`
Expected: PASS; the golden gains the `enginetest` declarations and nothing else changes.

- [ ] **Step 5: Commit**

```sh
git add engine/enginetest engine/testdata/api.txt
git commit -m "feat: ship the stage fault injector and the strict matrix for hosts"
```

### Task 2.6: The TUI status line reads the stage reports

Spec §14 phase 2: "TUI status line consumes the reports." Spec §19 ruling 10: "Its tests give a report and check what the TUI shows, including long reports." Decision A10.

Checked on 2026-11-28: no existing TUI test feeds `AnswerMeta` or asserts a status line, so none of them changes.

**Files:**
- Create: `internal/tui/status.go`, `internal/tui/status_test.go`
- Modify: `internal/tui/messages.go` (the `meta` fields of `answerMsg` and `answerDoneMsg` become a `StatusView`), `internal/tui/app.go` (the block after `onAnswer` calls `statusLines`)
- Modify: `internal/app/answerer.go` (implements `tui.StatusReporter` next to `agent.MetaAnswerer`, which stays for `kbcli ask --json`)

**Interfaces:**
- Produces:

```go
package tui

// StatusView is everything the status lines under an answer need.
type StatusView struct {
	Stages                                        []engine.StageReport
	Status                                        engine.Status
	Intent, IntentReason                          string
	Original, Rewritten, SearchQuery              string
	QueryLang, KBLang                             string
	FactsCount                                    int
	HasSummary                                    bool
}

// StatusReporter is the optional Runner extension the status lines read.
type StatusReporter interface{ LastStatus() StatusView }

// statusLines renders the status lines for one answer, in display order.
func statusLines(v StatusView, lang i18n.Lang) []string
```

`statusLines` reads *how each stage ran* from `Stages` and the text details from the view:

| Line | Shown when | Text (today's key, unchanged) |
|---|---|---|
| intent | `Intent != ""` and the intent report's `Ran` is not `off` | `chat.intent`: `Intent + "/" + Ran`, then `IntentReason` |
| translated | the translation report's `Ran` is `applied` | `chat.translated`: `QueryLang`, `KBLang`, `SearchQuery` |
| condensed | the condense report's `Ran` is `llm` or `rule` | `chat.condensed`: `Ran`, `Original`, `Rewritten` |
| session | `FactsCount > 0` or `HasSummary` | `session.title`: `FactsCount` |
| degraded | see below | `chat.degraded`: the reason |

The degraded reason keeps today's three values: `no_evidence` for `StatusRefused`; `llm_failed` for `StatusExtractive` when the generation report has an `Err`; `retrieval_failed` when the retrieval report has an `Err`. Other fallbacks produce no degraded line, as today; their own line shows the method (`condensed (rule)`).

Long input: the number of status lines never exceeds five, whatever the reports. When several reports carry one stage name (two searches in one ask), the last one decides. A stage name the function does not know is ignored. Long text is wrapped by `appendChat` to the pane width like every status line today; nothing is truncated or dropped.

- [ ] **Step 1: Write the failing tests**

```go
func TestStatusLinesFromReports(t *testing.T) // tui. Table, one case per line and per Ran value; exact expected lines
func TestStatusLinesLongText(t *testing.T)     // a 2,000-rune Rewritten in an 80-column model: the line is present and wrapped; the line after it is still there
func TestStatusLinesManyReports(t *testing.T)  // 40 reports over every stage name: at most 5 lines; the last report of a stage decides
func TestStatusLinesUnknownStage(t *testing.T) // a report named "memory": ignored
func TestStatusLinesWithoutReporter(t *testing.T) // a Runner without StatusReporter: the answer renders, no status line, no panic

// internal/app
func TestAnswererProvidesStatusView(t *testing.T) // LastStatus().Stages equals the engine's reports; Status equals the Outcome's
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/tui/ -run 'TestStatusLines' && go test ./internal/app/ -run TestAnswererProvidesStatusView`
Expected: FAIL, `undefined: StatusView`.

- [ ] **Step 3: Implement**

The TUI imports `github.com/ProjAnvil/kbcli/engine` for `StageReport` and `Status` only; it never calls the engine.

- [ ] **Step 4: Run to verify they pass**

Run: `make fmt vet race test && git diff --stat v0.4.1 -- 'internal/cli/*_test.go' 'internal/tui/*_test.go'`
Expected: green; only `internal/tui/status_test.go` appears as added.

- [ ] **Step 5: Commit**

```sh
git add internal/tui internal/app
git commit -m "feat: render the TUI status line from the engine stage reports"
```

### Phase 2 gate

Run the phase gate in `README.md`. Tick these §13 items: strict matrix; Status contract (one golden `Outcome` per `Status`); pinned intent. Append a phase 2 row to `docs/perf/baselines.md`. Commit as `docs: record phase 2 gate`.
