package intent_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/intent"
)

func TestDeepRAGClassifierIsPinned(t *testing.T) {
	called := false
	classifier := intent.New(intent.ModeDeepRAG, "en", func(context.Context, string, string) (string, error) {
		called = true
		t.Error("the pinned deep RAG classifier called complete")
		return `{"intent":"direct","reason":"wrong"}`, nil
	})

	got := classifier.Classify(context.Background(), "compare the two architectures in detail")
	if got.Intent != intent.DeepRAG || got.Engine != intent.EngineDeepRAG || got.Reason != "pinned" {
		t.Errorf("Classify = %+v, want deep_rag/deep_rag/pinned", got)
	}
	if called {
		t.Error("the pinned deep RAG classifier called complete")
	}
}
