package app

import (
	"context"
	"reflect"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/tui"
)

// TestAnswererProvidesStatusView pins that the host's answerer supplies the
// TUI with the engine's stage reports and outcome status, and the text
// details that live in Outcome.Meta (ruling P89).
func TestAnswererProvidesStatusView(t *testing.T) {
	cfg := testConfig(t)
	stub := &engineStub{}
	stubEngine(t, stub)
	stages := []engine.StageReport{
		{Name: engine.StageIndex, Configured: "host-managed", Ran: "ready"},
		{Name: engine.StageIntent, Configured: "adaptive", Ran: "llm"},
		{Name: engine.StageGeneration, Configured: "always", Ran: "model"},
	}
	stub.outcome = engine.Outcome{
		Status: engine.StatusAnswered,
		Answer: "an answer",
		Stages: stages,
		Meta: engine.AnswerMeta{
			Intent: "deep_rag", IntentReason: "pinned",
			Original: "it?", Rewritten: "retry policy", SearchQuery: "retry policy",
			QueryLang: "en", KBLang: "en",
		},
	}
	a := testAnswerer(t, cfg, agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "what is the retry policy?"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	reporter, ok := a.(tui.StatusReporter)
	if !ok {
		t.Fatalf("answerer %T does not implement tui.StatusReporter", a)
	}
	v := reporter.LastStatus()
	if !reflect.DeepEqual(v.Stages, stages) {
		t.Errorf("LastStatus().Stages = %+v, want %+v", v.Stages, stages)
	}
	if v.Status != engine.StatusAnswered {
		t.Errorf("LastStatus().Status = %q, want %q", v.Status, engine.StatusAnswered)
	}
	if v.Intent != "deep_rag" || v.IntentReason != "pinned" || v.Original != "it?" || v.Rewritten != "retry policy" || v.SearchQuery != "retry policy" || v.QueryLang != "en" || v.KBLang != "en" {
		t.Errorf("LastStatus() text details = %+v, want the Outcome.Meta values", v)
	}
}
