package enginetest

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
)

func TestRunStrictMatrixPassesAgainstKbcli(t *testing.T) {
	root := t.TempDir()
	if err := Fixture(root); err != nil {
		t.Fatalf("Fixture: %v", err)
	}
	e, err := engine.Open(engine.Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer e.Close()
	kb := engine.KB{ID: "fixture", Root: root}
	if _, err := e.Index(context.Background(), kb, engine.IndexOptions{Profile: engine.ProfileCustom}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	w := Wiring{
		Engine: e,
		KB:     kb,
		Options: engine.QueryOptions{
			CondenseEnabled:  engine.Bool(true),
			QueryTranslation: engine.QueryTranslationAuto,
			QueryTransform:   engine.TransformHyDE,
			RerankEnabled:    true,
			RerankType:       engine.RerankLLM,
		},
	}
	RunStrictMatrix(t, w)
}

// TestRunStrictMatrixDetectsAMissingFault pins that a host whose options turn
// off a stage under test fails that case instead of skipping it.
func TestRunStrictMatrixDetectsAMissingFault(t *testing.T) {
	root := t.TempDir()
	if err := Fixture(root); err != nil {
		t.Fatalf("Fixture: %v", err)
	}
	e, err := engine.Open(engine.Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer e.Close()
	kb := engine.KB{ID: "fixture", Root: root}
	if _, err := e.Index(context.Background(), kb, engine.IndexOptions{Profile: engine.ProfileCustom}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	w := Wiring{
		Engine:  e,
		KB:      kb,
		Options: engine.QueryOptions{CondenseEnabled: engine.Bool(false)},
	}
	failures := runStrictMatrix(w)
	found := false
	for _, f := range failures {
		if f.caseName == "condense" {
			found = true
			if !strings.Contains(f.problem, "did not trigger") {
				t.Errorf("the condense failure is %q, want it to say the fault did not trigger", f.problem)
			}
		}
	}
	if !found {
		t.Errorf("runStrictMatrix with condense disabled reported %+v, want a condense failure", failures)
	}
}
