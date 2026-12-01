package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/agent"
	"github.com/ProjAnvil/kbcli/engine/index"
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

// The golden files are hand-written contracts, one per Status. A snapshot
// keeps only what the contract fixes: durations, temporary paths and file
// times are not part of it.
type goldenStage struct {
	Name       string `json:"name"`
	Configured string `json:"configured"`
	Ran        string `json:"ran"`
	Code       Code   `json:"code"`
}

type goldenOutcome struct {
	Status     string           `json:"status"`
	Answer     string           `json:"answer"`
	Hits       []string         `json:"hits"`
	Stages     []goldenStage    `json:"stages"`
	Warnings   []Warning        `json:"warnings"`
	ActiveLang Lang             `json:"active_lang"`
	Meta       agent.AnswerMeta `json:"meta"`
}

func snapshotOutcome(out Outcome) goldenOutcome {
	g := goldenOutcome{
		Status:     string(out.Status),
		Answer:     out.Answer,
		Warnings:   out.Warnings,
		ActiveLang: out.ActiveLang,
		Meta: agent.AnswerMeta{
			Intent: out.Meta.Intent, IntentReason: out.Meta.IntentReason, IntentEngine: out.Meta.IntentEngine,
			Condensed: out.Meta.Condensed, Original: out.Meta.Original, Rewritten: out.Meta.Rewritten,
			Method: out.Meta.Method, SearchQuery: out.Meta.SearchQuery, QueryLang: out.Meta.QueryLang,
			KBLang: out.Meta.KBLang, Translated: out.Meta.Translated, TranslateFrom: out.Meta.TranslateFrom,
			TranslateTo: out.Meta.TranslateTo, Degraded: out.Meta.Degraded, Reason: out.Meta.Reason,
		},
	}
	for _, hit := range out.Hits {
		g.Hits = append(g.Hits, hit.KB+"/"+hit.Source+"#"+itoa(hit.Rank))
	}
	for _, st := range out.Stages {
		row := goldenStage{Name: string(st.Name), Configured: string(st.Configured), Ran: string(st.Ran)}
		if st.Err != nil {
			row.Code = st.Err.Code
		}
		g.Stages = append(g.Stages, row)
	}
	return g
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// goldenRunner stands in for the answer object so the five outcomes are
// exactly the ones the contract describes, without depending on a model.
type goldenRunner struct {
	result     agent.AnswerResult
	hit        bool
	onEvidence func([]index.Hit)
}

func (r goldenRunner) Run(_ context.Context, _ []agent.Turn, _ string, _ agent.StreamHooks) (agent.AnswerResult, error) {
	if r.hit {
		hits := []index.Hit{{Chunk: index.Chunk{Source: "retry.md"}, Rank: 1}}
		r.result.Hits = hits
		if r.onEvidence != nil {
			r.onEvidence(hits)
		}
	}
	return r.result, nil
}

func withGoldenRunner(t *testing.T, runner goldenRunner) {
	t.Helper()
	original := newAnswerRunner
	newAnswerRunner = func(opts agent.AnswerOptions) (agent.AnswerRunner, error) {
		runner.onEvidence = opts.OnEvidence
		return runner, nil
	}
	t.Cleanup(func() { newAnswerRunner = original })
}

func TestOutcomeGolden(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	refusal := "I don't know. No relevant passages were found in the knowledge base."

	t.Run("answered", func(t *testing.T) {
		withGoldenRunner(t, goldenRunner{result: agent.AnswerResult{
			Answer:     "A grounded answer [1].",
			Intent:     retrieval.Run{Name: "intent", Configured: "off", Ran: "off"},
			Generation: retrieval.Run{Name: "generation", Configured: "always", Ran: "model"},
			Meta:       agent.AnswerMeta{Intent: "rag", IntentEngine: "off", IntentReason: "disabled"},
			ActiveLang: "en",
		}, hit: true})
		checkGolden(t, e, kb, PolicyLenient, "answered", goldenOutcome{
			Status:     "answered",
			Answer:     "A grounded answer [1].",
			Hits:       []string{kb.ID + "/retry.md#1"},
			Stages:     goldenStages("index/host-managed/ready", "intent/off/off", "generation/always/model"),
			ActiveLang: "en",
			Meta:       agent.AnswerMeta{Intent: "rag", IntentEngine: "off", IntentReason: "disabled"},
		})
	})

	t.Run("degraded", func(t *testing.T) {
		withGoldenRunner(t, goldenRunner{result: agent.AnswerResult{
			Answer:     "A grounded answer [1].",
			Intent:     retrieval.Run{Name: "intent", Configured: "adaptive", Ran: "rule"},
			Generation: retrieval.Run{Name: "generation", Configured: "always", Ran: "model"},
			ActiveLang: "en",
		}, hit: true})
		checkGolden(t, e, kb, PolicyLenient, "degraded", goldenOutcome{
			Status:     "degraded",
			Answer:     "A grounded answer [1].",
			Hits:       []string{kb.ID + "/retry.md#1"},
			Stages:     goldenStages("index/host-managed/ready", "intent/adaptive/rule", "generation/always/model"),
			ActiveLang: "en",
		})
	})

	t.Run("extractive", func(t *testing.T) {
		withGoldenRunner(t, goldenRunner{result: agent.AnswerResult{
			Answer:     "An extractive answer [1].",
			Intent:     retrieval.Run{Name: "intent", Configured: "off", Ran: "off"},
			Generation: retrieval.Run{Name: "generation", Configured: "always", Ran: "extractive"},
			ActiveLang: "en",
		}, hit: true})
		checkGolden(t, e, kb, PolicyLenient, "extractive", goldenOutcome{
			Status:     "extractive",
			Answer:     "An extractive answer [1].",
			Hits:       []string{kb.ID + "/retry.md#1"},
			Stages:     goldenStages("index/host-managed/ready", "intent/off/off", "generation/always/extractive"),
			ActiveLang: "en",
		})
	})

	t.Run("refused", func(t *testing.T) {
		withGoldenRunner(t, goldenRunner{result: agent.AnswerResult{
			Answer:     refusal,
			Intent:     retrieval.Run{Name: "intent", Configured: "off", Ran: "off"},
			ActiveLang: "en",
		}})
		checkGolden(t, e, kb, PolicyStrict, "refused", goldenOutcome{
			Status:     "refused",
			Answer:     refusal,
			Stages:     goldenStages("index/host-managed/ready", "intent/off/off"),
			ActiveLang: "en",
		})
	})

	t.Run("failed", func(t *testing.T) {
		withGoldenRunner(t, goldenRunner{result: agent.AnswerResult{
			Intent:     retrieval.Run{Name: "intent", Configured: "off", Ran: "off"},
			Generation: retrieval.Run{Name: "generation", Configured: "always", Ran: "extractive"},
		}})
		req := askRequest(kb, enginetestEmptyModel())
		req.Policy = PolicyStrict
		out, err := e.Ask(context.Background(), req, Hooks{})
		assertNoOutcome(t, out, err)
		got := assertError(t, err, CodeStageFailed, "")
		if got.Stage != StageGeneration {
			t.Fatalf("Ask returned %v, want the generation stage named", err)
		}
		data, readErr := os.ReadFile(goldenPath("failed"))
		if readErr != nil {
			t.Fatalf("read golden failed: %v", readErr)
		}
		var want struct {
			Code  Code      `json:"code"`
			Stage StageName `json:"stage"`
		}
		if err := json.Unmarshal(data, &want); err != nil {
			t.Fatalf("parse golden failed: %v", err)
		}
		if want.Code != got.Code || want.Stage != got.Stage {
			t.Errorf("failed outcome = %s/%s, want %s/%s", got.Code, got.Stage, want.Code, want.Stage)
		}
	})
}

func goldenStages(rows ...string) []goldenStage {
	out := make([]goldenStage, 0, len(rows))
	for _, row := range rows {
		parts := strings.Split(row, "/")
		out = append(out, goldenStage{Name: parts[0], Configured: parts[1], Ran: parts[2]})
	}
	return out
}

func goldenPath(name string) string {
	return filepath.Join("testdata", "outcomes", name+".json")
}

func checkGolden(t *testing.T, e *Engine, kb KB, policy Policy, name string, want goldenOutcome) {
	t.Helper()
	req := askRequest(kb, enginetestEmptyModel())
	req.Policy = policy
	out := mustAsk(t, e, req, Hooks{})
	got := snapshotOutcome(out)
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s outcome = %s, want %+v", name, gotJSON, want)
	}
	data, err := os.ReadFile(goldenPath(name))
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	var fromFile goldenOutcome
	if err := json.Unmarshal(data, &fromFile); err != nil {
		t.Fatalf("parse golden %s: %v", name, err)
	}
	if !reflect.DeepEqual(got, fromFile) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s outcome = %s, want the golden file %s", name, gotJSON, data)
	}
}
