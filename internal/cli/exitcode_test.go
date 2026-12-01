package cli

import (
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
