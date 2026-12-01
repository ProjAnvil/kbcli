package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

// engineError is a failed stage's error in the tests below.
var statusBoom = errors.New("stage failed")

func TestStatusLinesFromReports(t *testing.T) {
	cases := []struct {
		name string
		view StatusView
		want []string
	}{
		{
			name: "intent from its report",
			view: StatusView{
				Intent: "deep_rag", IntentReason: "pinned",
				Stages: []engine.StageReport{{Name: engine.StageIntent, Ran: "deep_rag"}},
			},
			want: []string{"intent: deep_rag/deep_rag · pinned"},
		},
		{
			name: "intent off shows nothing",
			view: StatusView{
				Intent: "rag", IntentReason: "disabled",
				Stages: []engine.StageReport{{Name: engine.StageIntent, Ran: "off"}},
			},
			want: nil,
		},
		{
			name: "intent without a report shows nothing",
			view: StatusView{Intent: "rag", IntentReason: "default"},
			want: nil,
		},
		{
			name: "translated applied",
			view: StatusView{
				QueryLang: "en", KBLang: "zh", SearchQuery: "retry policy",
				Stages: []engine.StageReport{{Name: engine.StageTranslation, Ran: "applied"}},
			},
			want: []string{"query translated en→zh: retry policy"},
		},
		{
			name: "translation same language shows nothing",
			view: StatusView{
				QueryLang: "en", KBLang: "en", SearchQuery: "retry policy",
				Stages: []engine.StageReport{{Name: engine.StageTranslation, Ran: "same_language"}},
			},
			want: nil,
		},
		{
			name: "condensed by the model",
			view: StatusView{
				Original: "does it work?", Rewritten: "retry policy",
				Stages: []engine.StageReport{{Name: engine.StageCondense, Ran: "llm"}},
			},
			want: []string{"condensed (llm): does it work? → retry policy"},
		},
		{
			name: "condensed by rule shows the method",
			view: StatusView{
				Original: "does it work?", Rewritten: "retry policy",
				Stages: []engine.StageReport{{Name: engine.StageCondense, Ran: "rule"}},
			},
			want: []string{"condensed (rule): does it work? → retry policy"},
		},
		{
			name: "condense not needed shows nothing",
			view: StatusView{
				Original: "retry policy", Rewritten: "retry policy",
				Stages: []engine.StageReport{{Name: engine.StageCondense, Ran: "not_needed"}},
			},
			want: nil,
		},
		{
			name: "session facts",
			view: StatusView{FactsCount: 2},
			want: []string{"SESSION · 2 facts"},
		},
		{
			name: "session summary alone",
			view: StatusView{HasSummary: true},
			want: []string{"SESSION · 0 facts"},
		},
		{
			name: "refused",
			view: StatusView{Status: engine.StatusRefused},
			want: []string{"degraded: no_evidence"},
		},
		{
			name: "extractive after a model failure",
			view: StatusView{
				Status: engine.StatusExtractive,
				Stages: []engine.StageReport{{Name: engine.StageGeneration, Ran: "extractive", Err: &engine.Error{Code: engine.CodeStageFailed, Cause: statusBoom}}},
			},
			want: []string{"degraded: llm_failed"},
		},
		{
			name: "extractive without a generation error shows nothing",
			view: StatusView{
				Status: engine.StatusExtractive,
				Stages: []engine.StageReport{{Name: engine.StageGeneration, Ran: "extractive"}},
			},
			want: nil,
		},
		{
			name: "retrieval failure",
			view: StatusView{
				Status: engine.StatusExtractive,
				Stages: []engine.StageReport{{Name: engine.StageRetrieval, Ran: "hybrid", Err: &engine.Error{Code: engine.CodeRetrievalFailed, Cause: statusBoom}}},
			},
			want: []string{"degraded: retrieval_failed"},
		},
		{
			name: "other fallbacks have only their own line",
			view: StatusView{
				Status:   engine.StatusDegraded,
				Original: "does it work?", Rewritten: "retry policy",
				Stages: []engine.StageReport{
					{Name: engine.StageCondense, Ran: "rule"},
					{Name: engine.StageRerank, Ran: "aikit", Err: &engine.Error{Code: engine.CodeStageFailed}},
				},
			},
			want: []string{"condensed (rule): does it work? → retry policy"},
		},
		{
			name: "all five lines in display order",
			view: StatusView{
				Status: engine.StatusRefused, FactsCount: 1,
				Intent: "deep_rag", IntentReason: "pinned",
				QueryLang: "en", KBLang: "zh", SearchQuery: "retry",
				Original: "it?", Rewritten: "retry",
				Stages: []engine.StageReport{
					{Name: engine.StageIntent, Ran: "deep_rag"},
					{Name: engine.StageTranslation, Ran: "applied"},
					{Name: engine.StageCondense, Ran: "llm"},
				},
			},
			want: []string{
				"intent: deep_rag/deep_rag · pinned",
				"query translated en→zh: retry",
				"condensed (llm): it? → retry",
				"SESSION · 1 facts",
				"degraded: no_evidence",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusLines(tc.view, i18n.LangEn); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("statusLines = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStatusLinesLongText pins that a very long report is wrapped by the
// chat pane and does not hide the lines that follow it.
func TestStatusLinesLongText(t *testing.T) {
	long := strings.Repeat("重试", 1000) // 2,000 runes
	view := StatusView{
		Original: "it?", Rewritten: long,
		Stages: []engine.StageReport{{Name: engine.StageCondense, Ran: "llm"}},
	}
	lines := statusLines(view, i18n.LangEn)
	if len(lines) != 1 {
		t.Fatalf("statusLines returned %d lines, want 1", len(lines))
	}
	m := testModel(t, baseOpts())
	resized, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	m = resized.(*model)
	wrapped := wrapChatLine(chatLine{text: lines[0], kind: lineStatus}, m.leftInner)
	if len(wrapped) < 2 {
		t.Fatalf("the long status line was not wrapped in an 80-column model: %q", wrapped)
	}
	if joined := strings.Join(wrapped, ""); !strings.Contains(joined, long) {
		t.Error("wrapping dropped part of the long status line")
	}
	m.appendChat(lines[0], lineStatus)
	m.appendChat("SESSION · 1 facts", lineStatus)
	if !chatHas(m, long) || !chatHas(m, "SESSION · 1 facts") {
		t.Error("the long line or the line after it is missing from chat")
	}
}

// TestStatusLinesManyReports pins the five-line bound and that the last
// report of a stage decides how that stage is shown.
func TestStatusLinesManyReports(t *testing.T) {
	view := StatusView{
		Status: engine.StatusAnswered, Intent: "deep_rag", IntentReason: "pinned", FactsCount: 2,
		QueryLang: "en", KBLang: "zh", SearchQuery: "retry",
		Original: "it?", Rewritten: "retry",
	}
	names := []engine.StageName{
		engine.StageIndex, engine.StageIntent, engine.StageCondense,
		engine.StageTranslation, engine.StageRetrieval, engine.StageRerank,
		engine.StageGeneration, "memory",
	}
	for round := 0; round < 5; round++ {
		for _, name := range names {
			view.Stages = append(view.Stages, engine.StageReport{Name: name, Ran: "llm"})
		}
	}
	// The last condense report decides: rule, not the earlier llm ones.
	view.Stages = append(view.Stages, engine.StageReport{Name: engine.StageCondense, Ran: "rule"})

	lines := statusLines(view, i18n.LangEn)
	if len(lines) > 5 {
		t.Fatalf("statusLines returned %d lines, want at most 5: %q", len(lines), lines)
	}
	found := false
	for _, line := range lines {
		if strings.Contains(line, "condensed (rule)") {
			found = true
		}
		if strings.Contains(line, "condensed (llm)") {
			t.Errorf("an earlier condense report decided the line: %q", line)
		}
	}
	if !found {
		t.Errorf("the last condense report did not decide the line: %q", lines)
	}
}

func TestStatusLinesUnknownStage(t *testing.T) {
	view := StatusView{
		Intent: "rag", IntentReason: "default", Status: engine.StatusAnswered,
		Stages: []engine.StageReport{{Name: "memory", Ran: "applied", Err: &engine.Error{Code: engine.CodeStageFailed}}},
	}
	if got := statusLines(view, i18n.LangEn); len(got) != 0 {
		t.Errorf("statusLines with an unknown stage returned %q, want none", got)
	}
}

// TestStatusLinesWithoutReporter pins that a runner that does not implement
// StatusReporter still renders its answer and produces no status lines.
func TestStatusLinesWithoutReporter(t *testing.T) {
	opts := baseOpts()
	opts.Runner = &stubAnswerer{answer: "an answer"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	msg := askWithContext(opts, ctx, cancel, nil, "question", 0, 0, nil)()
	answer, ok := msg.(answerMsg)
	if !ok {
		t.Fatalf("askWithContext produced %T, want answerMsg", msg)
	}
	if !reflect.DeepEqual(answer.meta, StatusView{}) {
		t.Errorf("answer carried the status %+v, want the zero view without a reporter", answer.meta)
	}
	m := testModel(t, opts)
	statusBefore := 0
	for _, line := range m.chatLines {
		if line.kind == lineStatus {
			statusBefore++
		}
	}
	updated, _ := m.Update(answer)
	got := updated.(*model)
	if !chatHas(got, "an answer") {
		t.Error("the answer was not rendered without a reporter")
	}
	statusAfter := 0
	for _, line := range got.chatLines {
		if line.kind == lineStatus {
			statusAfter++
		}
	}
	if statusAfter != statusBefore {
		t.Errorf("the answer added %d status lines without a reporter, want none", statusAfter-statusBefore)
	}
}
