package engine

import (
	"context"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/agent"
	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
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
