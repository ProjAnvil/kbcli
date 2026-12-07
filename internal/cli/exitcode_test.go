package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
)

func TestExitCodeMapsIndexNotFound(t *testing.T) {
	err := &engine.Error{Code: engine.CodeIndexNotFound, KB: "docs"}
	if got := ExitCode(err); got != 3 {
		t.Fatalf("ExitCode(%v) = %d, want 3", err, got)
	}
	wrapped := fmt.Errorf("ask: %w", err)
	if got := ExitCode(wrapped); got != 3 {
		t.Fatalf("ExitCode(%v) = %d, want 3", wrapped, got)
	}
	if got := ExitCode(&engine.Error{Code: engine.CodeIndexIncompatible}); got != 1 {
		t.Fatalf("another engine error mapped to %d, want 1", got)
	}
}

// The CLI contract promises 5 for retrieval failures. Every remote model
// probe failure must reach that code, whatever its finer classification.
func TestExitCodeMapsRemoteRerankFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"retrieval failed", &engine.Error{Code: engine.CodeRetrievalFailed, Stage: engine.StageRerank}, 5},
		{"rerank invalid argument", &engine.Error{Code: engine.CodeInvalidArgument, Stage: engine.StageRerank}, 5},
		{"rerank model unsupported", &engine.Error{Code: engine.CodeModelUnsupported, Stage: engine.StageRerank}, 5},
		{"rerank canceled", &engine.Error{Code: engine.CodeCanceled, Stage: engine.StageRerank}, 5},
		{"model unavailable", &engine.Error{Code: engine.CodeModelUnavailable}, 5},
		{"model unsupported", &engine.Error{Code: engine.CodeModelUnsupported}, 5},
		{"retrieval stage failed", &engine.Error{Code: engine.CodeStageFailed, Stage: engine.StageRetrieval}, 5},
		{
			"wrapped probe error",
			fmt.Errorf("config test rerank: %w", &engine.Error{Code: engine.CodeRetrievalFailed, Stage: engine.StageRerank}),
			5,
		},
		{"condense stage failure", &engine.Error{Code: engine.CodeStageFailed, Stage: engine.StageCondense}, 1},
		{"index incompatible", &engine.Error{Code: engine.CodeIndexIncompatible}, 1},
		{"plain error", errors.New("boom"), 1},
		{"explicit exit error wins", &ExitError{Code: 2, Err: &engine.Error{Code: engine.CodeRetrievalFailed}}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExitCode(tc.err); got != tc.want {
				t.Fatalf("ExitCode(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}
