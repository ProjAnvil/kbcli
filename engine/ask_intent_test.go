package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/intent"
	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
)

// intentFailingModel fails only the classification prompt and answers every
// other call, so the rule router takes over and the answer can still be made.
func intentFailingModel() *enginetest.Model {
	return enginetest.NewModel().On(classifyPrompt, enginetest.Script{Err: policyBoom}).Default("a grounded answer")
}

func TestDeepRAGNeverConstructsClassifier(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := enginetest.NewModel().Default("a grounded answer")

	original := newClassifier
	calls := 0
	newClassifier = func(mode, lang string, complete intent.CompleteFunc) *intent.Classifier {
		calls++
		return original(mode, lang, complete)
	}
	t.Cleanup(func() { newClassifier = original })

	req := askRequest(kb, model)
	req.Options = QueryOptions{Agent: AgentReact, IntentMode: IntentDeepRAG}
	out := mustAsk(t, e, req, Hooks{})
	if out.Status != StatusAnswered || out.Answer != "a grounded answer" {
		t.Errorf("Ask = %s/%q, want %s/%q", out.Status, out.Answer, StatusAnswered, "a grounded answer")
	}
	if calls != 0 {
		t.Errorf("newClassifier was called %d times for a deep RAG ask, want 0", calls)
	}
	for i, call := range model.Calls() {
		if strings.Contains(call.System, classifyPrompt) {
			t.Errorf("call %d of the model carried the intent prompt %q, want no classification", i+1, call.System)
		}
	}
}

func TestDeepRAGStageReportsDeepRAG(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	req := askRequest(kb, enginetest.NewModel().Default("a grounded answer"))
	req.Options = QueryOptions{Agent: AgentReact, IntentMode: IntentDeepRAG}

	out := mustAsk(t, e, req, Hooks{})
	st := stageNamed(t, out.Stages, StageIntent)
	if st.Configured != "deep_rag" || st.Ran != "deep_rag" || st.Err != nil {
		t.Errorf("the intent stage is %+v, want deep_rag/deep_rag with no error", st)
	}
	if out.Meta.Intent != "deep_rag" || out.Meta.IntentEngine != "deep_rag" || out.Meta.IntentReason != "pinned" {
		t.Errorf("Outcome.Meta = %+v, want the pinned deep RAG decision", out.Meta)
	}
}

func TestIntentOffReportsOffOff(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	req := askRequest(kb, enginetest.NewModel().Default("a grounded answer")) // askRequest sets IntentOff
	out := mustAsk(t, e, req, Hooks{})

	st := stageNamed(t, out.Stages, StageIntent)
	if st.Configured != "off" || st.Ran != "off" {
		t.Errorf("the intent stage is %+v, want off/off", st)
	}
}

func TestStrictIntentRuleFails(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	req := askRequest(kb, intentFailingModel())
	req.Options = QueryOptions{Agent: AgentReact} // adaptive, so a failed model routes by rule
	req.Policy = PolicyStrict

	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageIntent {
		t.Errorf("Ask returned %v, want the intent stage named", err)
	}
}

func TestLenientIntentRuleFallsBack(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	req := askRequest(kb, intentFailingModel())
	req.Options = QueryOptions{Agent: AgentReact} // adaptive
	out := mustAsk(t, e, req, Hooks{})

	if out.Status != StatusDegraded || out.Answer != "a grounded answer" {
		t.Errorf("Ask = %s/%q, want %s/%q: a failed intent falls open and degrades", out.Status, out.Answer, StatusDegraded, "a grounded answer")
	}
	st := stageNamed(t, out.Stages, StageIntent)
	if st.Configured != "adaptive" || st.Ran != "rule" {
		t.Errorf("the intent stage is %+v, want adaptive/rule", st)
	}
	if st.Err == nil || !errors.Is(st.Err, policyBoom) {
		t.Errorf("the intent stage carries %v, want the model's error", st.Err)
	}
}
