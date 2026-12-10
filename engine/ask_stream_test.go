package engine

import (
	"errors"
	"strings"
	"testing"
)

// TestAskStreamsAnswerForEveryIntent pins the public engine contract: the
// caller sees the answer text through Hooks.OnDelta for every intent route.
// The text left after the resets rebuilds Outcome.Answer.
func TestAskStreamsAnswerForEveryIntent(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	cases := []struct {
		name   string
		mode   IntentMode
		rounds []askRound
	}{
		{"rag", IntentOff, []askRound{streamSay("grounded [1]", "grounded ", "[1]")}},
		{"deep_rag", IntentDeepRAG, []askRound{streamSay("grounded [1]", "grounded ", "[1]")}},
		{"direct", IntentAdaptive, []askRound{
			say(`{"intent":"direct","reason":"test"}`),
			say("Hello there"),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := &askModel{rounds: tc.rounds}
			req := askRequest(kb, model)
			req.Options.IntentMode = tc.mode

			var live strings.Builder
			out := mustAsk(t, e, req, Hooks{
				OnDelta: func(d string) { live.WriteString(d) },
				OnReset: func() { live.Reset() },
			})
			if live.Len() == 0 {
				t.Fatal("no answer text was streamed")
			}
			if live.String() != out.Answer {
				t.Fatalf("streamed text = %q, Outcome.Answer = %q", live.String(), out.Answer)
			}
		})
	}
}

// TestAskStreamsRefusalAndFallback checks the deterministic answers reach the
// stream too, so a host never waits for text that never arrives.
func TestAskStreamsRefusalAndFallback(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	cases := []struct {
		name   string
		rounds []askRound
	}{
		{"model failure falls back", []askRound{fail(errors.New("offline"))}},
		{"empty answer falls back", []askRound{say("")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := &askModel{rounds: tc.rounds}
			req := askRequest(kb, model)
			req.Options.IntentMode = IntentOff

			var live strings.Builder
			out := mustAsk(t, e, req, Hooks{
				OnDelta: func(d string) { live.WriteString(d) },
				OnReset: func() { live.Reset() },
			})
			if live.Len() == 0 {
				t.Fatal("the fallback delivered no delta")
			}
			if live.String() != out.Answer {
				t.Fatalf("streamed text = %q, Outcome.Answer = %q", live.String(), out.Answer)
			}
		})
	}
}
