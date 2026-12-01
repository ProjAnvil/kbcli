package engine_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
)

// stageRow is one row of spec §6's stage table: what a stage is configured
// with and what it runs as.
type stageRow struct {
	configured []engine.StageConfigured
	ran        []engine.StageRan
}

// stageRows is spec §6's stage table, read without its memory row: the Ran
// column, then the fallback column where it adds a value. The values are
// written out from the table, not taken from the package, so that a changed
// constant or a reordered enumeration fails the tests that read this.
var stageRows = map[engine.StageName]stageRow{
	"index": {
		configured: []engine.StageConfigured{"host-managed"},
		ran:        []engine.StageRan{"ready", "refused"},
	},
	"intent": {
		configured: []engine.StageConfigured{"off", "binary", "adaptive", "deep_rag"},
		ran:        []engine.StageRan{"off", "llm", "rule", "deep_rag"},
	},
	"condense": {
		configured: []engine.StageConfigured{"on", "off"},
		ran:        []engine.StageRan{"not_needed", "llm", "rule"},
	},
	"translation": {
		configured: []engine.StageConfigured{"auto", "on", "off"},
		ran:        []engine.StageRan{"same_language", "applied", "disabled", "skipped"},
	},
	"transform": {
		configured: []engine.StageConfigured{"none", "hyde", "multi_query", "decomposition", "step_back"},
		ran:        []engine.StageRan{"none", "hyde", "multi_query", "decomposition", "step_back"},
	},
	"retrieval": {
		configured: []engine.StageConfigured{"vector", "bm25", "hybrid"},
		ran:        []engine.StageRan{"vector", "bm25", "hybrid"},
	},
	"rerank": {
		configured: []engine.StageConfigured{"off", "aikit", "cross_encoder", "llm", "local_maxsim"},
		ran:        []engine.StageRan{"off", "aikit", "cross_encoder", "llm", "local_maxsim"},
	},
	"generation": {
		configured: []engine.StageConfigured{"always"},
		ran:        []engine.StageRan{"model", "extractive"},
	},
}

func TestCodesAreUnique(t *testing.T) {
	codes := engine.Codes()
	if len(codes) != 17 {
		t.Fatalf("Codes() lists %d codes, want 17: %q", len(codes), codes)
	}
	seen := make(map[engine.Code]bool, len(codes))
	for _, code := range codes {
		if seen[code] {
			t.Errorf("Codes() lists %q more than once: %q", code, codes)
		}
		seen[code] = true
	}
}

func TestVocabulariesAreStable(t *testing.T) {
	t.Run("stage names", func(t *testing.T) {
		assertVocabulary(t, "StageNames", engine.StageNames, []engine.StageName{
			"index", "intent", "condense", "translation", "transform", "retrieval", "rerank", "generation",
		})
	})
	for name, row := range stageRows {
		t.Run(string(name), func(t *testing.T) {
			assertVocabulary(t, "ConfiguredValues", name.ConfiguredValues, row.configured)
			assertVocabulary(t, "RanValues", name.RanValues, row.ran)
		})
	}
	t.Run("a name that is not a stage", func(t *testing.T) {
		// The spec's memory stage is not an engine stage: the host keeps the
		// conversation memory.
		const name = engine.StageName("memory")
		if got := name.ConfiguredValues(); got != nil {
			t.Errorf("StageName(%q).ConfiguredValues() = %q, want nil", name, got)
		}
		if got := name.RanValues(); got != nil {
			t.Errorf("StageName(%q).RanValues() = %q, want nil", name, got)
		}
	})
	t.Run("warning kinds", func(t *testing.T) {
		assertVocabulary(t, "WarningKinds", engine.WarningKinds, []engine.WarningKind{"stale_index"})
	})
	t.Run("codes", func(t *testing.T) {
		assertVocabulary(t, "Codes", engine.Codes, []engine.Code{
			"INVALID_ARGUMENT",
			"ENGINE_CLOSED",
			"KB_ROOT_INVALID",
			"KB_DUPLICATE_ID",
			"KB_OVERLAP",
			"INDEX_NOT_FOUND",
			"INDEX_INCOMPATIBLE",
			"INDEX_FAILED",
			"PROFILE_UNSUPPORTED",
			"MODEL_REQUIRED",
			"MODEL_UNSUPPORTED",
			"MODEL_UNAVAILABLE",
			"STAGE_FAILED",
			"RETRIEVAL_FAILED",
			"LIMIT_REACHED",
			"CANCELED",
			"CLOSE_FAILED",
		})
	})
	t.Run("intent modes", func(t *testing.T) {
		assertVocabulary(t, "IntentModes", engine.IntentModes, []engine.IntentMode{
			"off", "binary", "adaptive", "deep_rag",
		})
	})
}

func TestEveryStageRanValueIsKnown(t *testing.T) {
	for _, name := range engine.StageNames() {
		row, ok := stageRows[name]
		if !ok {
			t.Fatalf("StageNames() lists %q, which has no row in the stage table", name)
		}
		for _, ran := range name.RanValues() {
			if !slices.Contains(row.ran, ran) {
				t.Errorf("StageName(%q).RanValues() lists %q, which is not one of %q", name, ran, row.ran)
			}
		}
	}
}

func TestErrorUnwrapAndIs(t *testing.T) {
	cause := errors.New("built with another embedder")
	err := &engine.Error{Code: engine.CodeIndexIncompatible, Stage: engine.StageIndex, KB: "docs", Cause: cause}
	if !errors.Is(err, cause) {
		t.Errorf("errors.Is(err, cause) = false, want true; Unwrap() = %v", errors.Unwrap(err))
	}
	if got := errors.Unwrap(err); got != cause {
		t.Errorf("Unwrap() = %v, want the cause", got)
	}
	if got := errors.Unwrap(&engine.Error{Code: engine.CodeKBRootInvalid}); got != nil {
		t.Errorf("Unwrap() of an error without a cause = %v, want nil", got)
	}

	if !errors.Is(&engine.Error{Code: engine.CodeCanceled}, engine.ErrCanceled) {
		t.Errorf("errors.Is(&Error{Code: CodeCanceled}, ErrCanceled) = false, want true")
	}
	for _, code := range engine.Codes() {
		if code == engine.CodeCanceled {
			continue
		}
		if errors.Is(&engine.Error{Code: code}, engine.ErrCanceled) {
			t.Errorf("errors.Is(&Error{Code: %s}, ErrCanceled) = true, want false", code)
		}
	}
}

func TestErrorMessage(t *testing.T) {
	cause := errors.New("built with another embedder")
	tests := []struct {
		name string
		err  *engine.Error
		want string
	}{
		{
			name: "code, stage, knowledge base and cause",
			err:  &engine.Error{Code: engine.CodeIndexIncompatible, Stage: engine.StageIndex, KB: "docs", Cause: cause},
			want: "engine: INDEX_INCOMPATIBLE in index (docs): built with another embedder",
		},
		{
			name: "no cause",
			err:  &engine.Error{Code: engine.CodeIndexIncompatible, Stage: engine.StageIndex, KB: "docs"},
			want: "engine: INDEX_INCOMPATIBLE in index (docs)",
		},
		{
			name: "no knowledge base",
			err:  &engine.Error{Code: engine.CodeStageFailed, Stage: engine.StageRerank, Cause: cause},
			want: "engine: STAGE_FAILED in rerank: built with another embedder",
		},
		{
			name: "no stage",
			err:  &engine.Error{Code: engine.CodeIndexNotFound, KB: "docs"},
			want: "engine: INDEX_NOT_FOUND (docs)",
		},
		{
			name: "code only",
			err:  &engine.Error{Code: engine.CodeCanceled},
			want: "engine: CANCELED",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNilErrorIsSafe(t *testing.T) {
	// StageReport.Err is this for a stage that did not fail. Inside an error
	// value the nil pointer is not a nil error, so every method must take it.
	var e *engine.Error
	var err error = e
	if err == nil {
		t.Fatal("a nil *Error passed as an error is not a nil error; the checks below would test nothing")
	}

	if got := resultOf(t, "Error()", func() string { return err.Error() }); got != "engine: <nil>" {
		t.Errorf("Error() of a nil *Error = %q, want %q", got, "engine: <nil>")
	}
	if got := resultOf(t, "fmt.Sprint", func() string { return fmt.Sprint(err) }); got != "engine: <nil>" {
		t.Errorf("fmt.Sprint of a nil *Error = %q, want %q", got, "engine: <nil>")
	}
	if got := resultOf(t, "Unwrap()", func() error { return errors.Unwrap(err) }); got != nil {
		t.Errorf("Unwrap() of a nil *Error = %v, want nil", got)
	}
	if resultOf(t, "Is(ErrCanceled)", func() bool { return e.Is(engine.ErrCanceled) }) {
		t.Errorf("Is(ErrCanceled) of a nil *Error = true, want false")
	}
	if resultOf(t, "errors.Is(err, ErrCanceled)", func() bool { return errors.Is(err, engine.ErrCanceled) }) {
		t.Errorf("errors.Is of a nil *Error and ErrCanceled = true, want false")
	}
	if resultOf(t, `errors.Is(err, errors.New("x"))`, func() bool { return errors.Is(err, errors.New("x")) }) {
		t.Errorf("errors.Is of a nil *Error and another error = true, want false")
	}

	// errors.As asks whether the chain holds a value of the target's type, and
	// it does: the nil *Error itself. So it reports true and leaves that nil
	// pointer in target. A host that goes on to read target compares it with
	// nil first.
	var target *engine.Error
	if !resultOf(t, "errors.As", func() bool { return errors.As(err, &target) }) {
		t.Errorf("errors.As of a nil *Error into a **Error = false, want true: the chain holds a *Error")
	}
	if target != nil {
		t.Errorf("errors.As left %v in target, want the nil *Error", target)
	}
}

// assertVocabulary fails when enum does not return want, in that order. It
// fails as well when a caller's write into an earlier result reaches a later
// call.
func assertVocabulary[T ~string](t *testing.T, what string, enum func() []T, want []T) {
	t.Helper()
	if got := enum(); !slices.Equal(got, want) {
		t.Errorf("%s() = %q, want %q", what, got, want)
		return
	}
	if len(want) == 0 {
		return
	}
	got := enum()
	got[0] = "written by a caller"
	if again := enum(); !slices.Equal(again, want) {
		t.Errorf("%s() = %q after a caller wrote into an earlier result, want %q", what, again, want)
	}
}

// resultOf returns what call returns. A panic in call fails the test, named,
// instead of ending the whole test binary.
func resultOf[T any](t *testing.T, what string, call func() T) (got T) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s panicked: %v", what, r)
		}
	}()
	return call()
}
