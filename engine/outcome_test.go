package engine

import (
	"context"
	"errors"
	"testing"

	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

func enginetestEmptyModel() *enginetest.Model { return enginetest.NewModel() }

func stageRun(name, configured, ran string, err error) retrieval.Run {
	return retrieval.Run{Name: name, Configured: configured, Ran: ran, Err: err}
}

func healthyRuns() []retrieval.Run {
	return []retrieval.Run{
		stageRun("condense", "on", "not_needed", nil),
		stageRun("translation", "auto", "same_language", nil),
		stageRun("transform", "none", "none", nil),
		stageRun("retrieval", "hybrid", "hybrid", nil),
		stageRun("rerank", "off", "off", nil),
	}
}

func TestOutcomeStatusAnswered(t *testing.T) {
	gen := stageRun("generation", "always", "model", nil)
	intent := stageRun("intent", "adaptive", "llm", nil)
	if got := outcomeStatus(gen, intent, healthyRuns(), true); got != StatusAnswered {
		t.Errorf("outcomeStatus with every stage as configured = %s, want %s", got, StatusAnswered)
	}
	// Deep RAG and off are configured values, not fallbacks.
	for _, ran := range []string{"deep_rag", "off"} {
		pinned := stageRun("intent", ran, ran, nil)
		if got := outcomeStatus(gen, pinned, healthyRuns(), true); got != StatusAnswered {
			t.Errorf("outcomeStatus with intent %s = %s, want %s", ran, got, StatusAnswered)
		}
	}
}

func TestOutcomeStatusRefused(t *testing.T) {
	// No generation report means no answer ran: retrieval found nothing.
	intent := stageRun("intent", "adaptive", "llm", nil)
	for _, lenient := range []bool{true, false} {
		if got := outcomeStatus(retrieval.Run{}, intent, healthyRuns(), lenient); got != StatusRefused {
			t.Errorf("outcomeStatus with no generation (lenient %v) = %s, want %s", lenient, got, StatusRefused)
		}
	}
}

func TestOutcomeStatusExtractive(t *testing.T) {
	gen := stageRun("generation", "always", "extractive", errors.New("model down"))
	intent := stageRun("intent", "adaptive", "llm", nil)
	if got := outcomeStatus(gen, intent, healthyRuns(), true); got != StatusExtractive {
		t.Errorf("outcomeStatus with an extractive answer = %s, want %s", got, StatusExtractive)
	}
	// Strict never returns an extractive outcome: the call fails instead.
	if got := outcomeStatus(gen, intent, healthyRuns(), false); got != StatusAnswered {
		t.Errorf("outcomeStatus with an extractive answer under strict = %s, want %s", got, StatusAnswered)
	}
}

func TestOutcomeStatusDegraded(t *testing.T) {
	gen := stageRun("generation", "always", "model", nil)
	fallback := errors.New("model down")
	rows := []struct {
		name   string
		intent retrieval.Run
		runs   []retrieval.Run
	}{
		{"intent", stageRun("intent", "adaptive", "rule", fallback), healthyRuns()},
		{"condense", stageRun("intent", "adaptive", "llm", nil), withRun(healthyRuns(), stageRun("condense", "on", "rule", fallback))},
		{"translation", stageRun("intent", "adaptive", "llm", nil), withRun(healthyRuns(), stageRun("translation", "auto", "skipped", fallback))},
		{"transform", stageRun("intent", "adaptive", "llm", nil), withRun(healthyRuns(), stageRun("transform", "hyde", "none", fallback))},
		{"retrieval", stageRun("intent", "adaptive", "llm", nil), withRun(healthyRuns(), stageRun("retrieval", "hybrid", "hybrid", fallback))},
		{"rerank", stageRun("intent", "adaptive", "llm", nil), withRun(healthyRuns(), stageRun("rerank", "llm", "llm", fallback))},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if got := outcomeStatus(gen, row.intent, row.runs, true); got != StatusDegraded {
				t.Errorf("outcomeStatus = %s, want %s: %s fell back", got, StatusDegraded, row.name)
			}
			if got := outcomeStatus(gen, row.intent, row.runs, false); got != StatusAnswered {
				t.Errorf("outcomeStatus under strict = %s, want %s: degraded is lenient only", got, StatusAnswered)
			}
		})
	}
}

// withRun replaces the run of the same name, so each row has exactly one
// fallback and no other.
func withRun(runs []retrieval.Run, replacement retrieval.Run) []retrieval.Run {
	out := append([]retrieval.Run{}, runs...)
	for i, run := range out {
		if run.Name == replacement.Name {
			out[i] = replacement
			return out
		}
	}
	return append(out, replacement)
}

func TestOutcomeFailedIsAnError(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	req := askRequest(kb, enginetestEmptyModel())
	req.Policy = PolicyStrict
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageGeneration {
		t.Errorf("Ask returned %v, want the generation stage named", err)
	}
}
