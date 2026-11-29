package intent

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/i18n"
)

// New takes the mode and the language as plain values, so a classifier is
// built without reading the user's configuration. An off classifier never
// routes: every message stays on the knowledge base path.
func TestNewTakesModeAndLanguage(t *testing.T) {
	got := New(ModeOff, "en", nil).Classify(context.Background(), "hello")
	want := Decision{Intent: RAG, Engine: EngineOff, Reason: "disabled"}
	if got != want {
		t.Fatalf("New(ModeOff, \"en\", nil).Classify(\"hello\") = %+v, want %+v", got, want)
	}
}

// The language given to New is the language the prompt is written in. The
// other tests in this package build their classifiers in English, which is
// also what i18n.Parse falls back to, so a dropped lang argument would
// otherwise go unnoticed.
func TestNewPassesTheLanguageToThePrompt(t *testing.T) {
	cases := []struct {
		lang string
		task string
	}{
		{"zh", i18n.LangZh.T("intent.task")},
		{"en", i18n.LangEn.T("intent.task")},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			var prompt string
			// The reply is not JSON, so the classifier falls back to its rules
			// and only the prompt is under test.
			complete := func(_ context.Context, system, _ string) (string, error) {
				prompt = system
				return "not json", nil
			}
			New(ModeAdaptive, tc.lang, complete).Classify(context.Background(), "design a new pipeline")
			if !strings.HasPrefix(prompt, tc.task) {
				t.Fatalf("New(ModeAdaptive, %q, ...): system prompt = %q, want it to start with %q", tc.lang, prompt, tc.task)
			}
		})
	}
}
