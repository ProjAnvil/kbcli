package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/agent"
	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

const agentPrompt = "You are kbcli, a read-only research assistant"

func TestStrictGenerationFailureFails(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	// An empty default answer makes the agent fall back to the extractive
	// answer: the generation stage did not run as configured.
	req := askRequest(kb, enginetest.NewModel())
	req.Policy = PolicyStrict

	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageGeneration {
		t.Errorf("Ask returned %v, want the generation stage named", err)
	}
}

func TestStrictStreamFailureDoesNotRerun(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	// Stream fails for a script with no deltas, while Invoke would answer:
	// under strict the failed stream must not be re-run through Invoke.
	model := enginetest.NewModel().On(agentPrompt, enginetest.Script{Content: "a grounded answer"})
	req := askRequest(kb, model)
	req.Policy = PolicyStrict

	out, err := e.Ask(context.Background(), req, Hooks{OnDelta: func(string) {}})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageGeneration {
		t.Errorf("Ask returned %v, want the generation stage named", err)
	}
	for i, call := range model.Calls() {
		if !call.Streamed {
			t.Errorf("call %d went through Invoke, want no re-run after a failed stream", i+1)
		}
	}
}

// limitRunner is the stub agent whose run used every tool round.
type limitRunner struct{}

func (limitRunner) Run(context.Context, []agent.Turn, string, agent.StreamHooks) (agent.AnswerResult, error) {
	return agent.AnswerResult{Answer: "no answer within the tool budget", LimitReached: true}, nil
}

func TestStrictLimitReached(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	original := newAnswerRunner
	newAnswerRunner = func(agent.AnswerOptions) (agent.AnswerRunner, error) { return limitRunner{}, nil }
	t.Cleanup(func() { newAnswerRunner = original })

	req := askRequest(kb, enginetest.NewModel().Default("unused"))
	req.Policy = PolicyStrict
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeLimitReached, "")
	if got.Stage != StageGeneration {
		t.Errorf("Ask returned %v, want the generation stage named", err)
	}
}

// askFallbackCase isolates one retrieval-stage fallback of an Ask: the
// injected fault is the only thing that can make the strict call fail. The
// lenient twin of the same request must still return an outcome.
type askFallbackCase struct {
	name   string
	stage  StageName
	code   Code
	cause  error
	status Status // the lenient outcome's status
	kb     func(t *testing.T) KB
	edit   func(t *testing.T, req *AskRequest)
}

// askFallbackCases returns the stage fallbacks of spec §3 and §6 that Search
// already pins, but through Ask. The retrieval fault needs the engine's own
// retriever seam; the model stages use the scripted test model.
func askFallbackCases() []askFallbackCase {
	failOn := func(prompt string) *enginetest.Model {
		return enginetest.NewModel().On(prompt, enginetest.Script{Err: policyBoom}).Default("a grounded answer")
	}
	return []askFallbackCase{
		{
			name: "condense", stage: StageCondense, code: CodeStageFailed, cause: policyBoom,
			status: StatusDegraded,
			kb:     func(t *testing.T) KB { return KB{ID: kbID, Root: searchDocs(t)} },
			edit: func(t *testing.T, req *AskRequest) {
				// "it" is the anaphora that makes the failed LLM gate
				// fall back to the rule instead of standing pat.
				req.Question = "does it need a rebuild?"
				req.History = searchHistory
				req.Options.CondenseEnabled = Bool(true)
				req.Model = failOn(condensePrompt)
			},
		},
		{
			name: "translation", stage: StageTranslation, code: CodeStageFailed, cause: policyBoom,
			status: StatusDegraded,
			kb: func(t *testing.T) KB {
				// The corpus is Chinese, but carries the English query words
				// so the lexical lane still finds evidence without a
				// translation: only the stage's fallback is under test.
				root := realPath(t, docsDir(t, t.TempDir(), map[string]string{
					"retry.md": "# Retry 重试\n\nretry policy 重试策略在两次尝试之间等待二百毫秒。\n",
				}))
				return KB{ID: kbID, Root: root}
			},
			edit: func(t *testing.T, req *AskRequest) {
				req.Options.QueryTranslation = QueryTranslationAuto
				req.Model = failOn(translationPrompt)
			},
		},
		{
			name: "transform", stage: StageTransform, code: CodeStageFailed, cause: policyBoom,
			status: StatusDegraded,
			kb:     func(t *testing.T) KB { return KB{ID: kbID, Root: searchDocs(t)} },
			edit: func(t *testing.T, req *AskRequest) {
				req.Options.QueryTransform = TransformHyDE
				req.Model = failOn(transformPrompt)
			},
		},
		{
			name: "retrieval", stage: StageRetrieval, code: CodeRetrievalFailed, cause: retrievalFault,
			status: StatusRefused,
			kb:     func(t *testing.T) KB { return KB{ID: kbID, Root: searchDocs(t)} },
			edit: func(t *testing.T, req *AskRequest) {
				stubRetriever(t, func(inner retrieval.TracedRetriever) (retrieval.TracedRetriever, error) {
					return faultRetriever{TracedRetriever: inner, fault: retrievalFault}, nil
				})
			},
		},
		{
			name: "rerank", stage: StageRerank, code: CodeStageFailed, cause: policyBoom,
			status: StatusDegraded,
			kb:     func(t *testing.T) KB { return KB{ID: kbID, Root: searchDocs(t)} },
			edit: func(t *testing.T, req *AskRequest) {
				req.Profile = ProfileCustom
				req.Options.RerankEnabled, req.Options.RerankType = true, RerankLLM
				req.Model = failOn(rerankPrompt)
			},
		},
	}
}

// TestStrictAskFailsOnRetrievalStageFallback pins that a stage that falls
// back inside an Ask's retrieval fails the strict call with no outcome, as
// the same fallbacks already do in Search (spec §3 and §6).
func TestStrictAskFailsOnRetrievalStageFallback(t *testing.T) {
	for _, c := range askFallbackCases() {
		t.Run(c.name, func(t *testing.T) {
			stubLoader(t, nil)
			e := mustOpen(t, Options{})
			kb := c.kb(t)
			indexed(t, e, kb.Root, "v1")
			req := askRequest(kb, enginetest.NewModel().Default("a grounded answer"))
			c.edit(t, &req)
			req.Policy = PolicyStrict

			out, err := e.Ask(context.Background(), req, Hooks{})
			assertNoOutcome(t, out, err)
			got := assertError(t, err, c.code, "")
			if got.Stage != c.stage {
				t.Errorf("Ask returned %v, want the %s stage named", err, c.stage)
			}
			if !errors.Is(err, c.cause) {
				t.Errorf("Ask returned %v, want one that wraps %v", err, c.cause)
			}
		})
	}
}

// TestLenientAskStageFallbackReturnsOutcome is the counterpart of the strict
// cases: the same fallback returns an outcome whose status says how the
// answer came about, and whose stage report carries the fault.
func TestLenientAskStageFallbackReturnsOutcome(t *testing.T) {
	for _, c := range askFallbackCases() {
		t.Run(c.name, func(t *testing.T) {
			stubLoader(t, nil)
			e := mustOpen(t, Options{})
			kb := c.kb(t)
			indexed(t, e, kb.Root, "v1")
			req := askRequest(kb, enginetest.NewModel().Default("a grounded answer"))
			c.edit(t, &req)

			out := mustAsk(t, e, req, Hooks{})
			if out.Status != c.status {
				t.Errorf("Ask returned status %s, want %s: the lenient fallback still answers", out.Status, c.status)
			}
			st := stageNamed(t, out.Stages, c.stage)
			if st.Err == nil || !errors.Is(st.Err, c.cause) {
				t.Errorf("the %s stage carries %v, want the injected fault %v", c.stage, st.Err, c.cause)
			}
		})
	}
}
