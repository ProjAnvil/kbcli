package intent

import (
	"context"
	"testing"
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
