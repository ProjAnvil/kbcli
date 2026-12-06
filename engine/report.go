package engine

import (
	"errors"
	"time"
)

// StageName is one stage of a search or an ask, as a StageReport names it.
type StageName string

const (
	StageIndex       StageName = "index"
	StageIntent      StageName = "intent"
	StageCondense    StageName = "condense"
	StageTranslation StageName = "translation"
	StageTransform   StageName = "transform"
	StageRetrieval   StageName = "retrieval"
	StageRerank      StageName = "rerank"
	StageGeneration  StageName = "generation"
)

// StageConfigured is what a stage was configured to do.
type StageConfigured string

// StageRan is what a stage ran as.
type StageRan string

// StageReport describes one stage of a search or an ask: what it was
// configured to do, what it ran as, how long it took, and its error if it
// failed.
type StageReport struct {
	Name       StageName
	Configured StageConfigured
	Ran        StageRan
	Duration   time.Duration
	Err        *Error
}

// WarningKind is the kind of a Warning.
type WarningKind string

const WarningStaleIndex WarningKind = "stale_index" // Lenient only

// Warning reports something that went wrong without failing the call.
type Warning struct {
	Kind WarningKind
	KB   string
	Err  *Error
}

// Code says why an engine call failed. It is what a host branches on; the
// message of an Error is for a person.
type Code string

const (
	CodeInvalidArgument    Code = "INVALID_ARGUMENT"
	CodeEngineClosed       Code = "ENGINE_CLOSED"
	CodeKBRootInvalid      Code = "KB_ROOT_INVALID"
	CodeKBDuplicateID      Code = "KB_DUPLICATE_ID"
	CodeKBOverlap          Code = "KB_OVERLAP"
	CodeIndexNotFound      Code = "INDEX_NOT_FOUND"
	CodeIndexIncompatible  Code = "INDEX_INCOMPATIBLE"
	CodeIndexFailed        Code = "INDEX_FAILED"
	CodeProfileUnsupported Code = "PROFILE_UNSUPPORTED"
	CodeModelRequired      Code = "MODEL_REQUIRED"
	CodeModelUnsupported   Code = "MODEL_UNSUPPORTED"
	CodeModelUnavailable   Code = "MODEL_UNAVAILABLE"
	CodeDownloadFailed     Code = "DOWNLOAD_FAILED"
	CodeStageFailed        Code = "STAGE_FAILED"
	CodeRetrievalFailed    Code = "RETRIEVAL_FAILED"
	CodeLimitReached       Code = "LIMIT_REACHED"
	CodeCanceled           Code = "CANCELED"
	CodeCloseFailed        Code = "CLOSE_FAILED" // Engine.Close, when a loaded model fails to release (spec §19 ruling 15)
)

// ErrCanceled is matched by every Error whose Code is CodeCanceled.
var ErrCanceled = errors.New("engine: canceled")

// Error is what a failed call returns.
type Error struct {
	Code  Code
	Stage StageName // "" when no stage applies
	KB    string    // KB.ID when the error is about one knowledge base
	Cause error
}

// Error returns "engine: " and the Code, then " in " and the Stage when one is
// set, then " (" and the KB and ")" when one is set, then ": " and the cause
// when one is set. A nil *Error reads as "engine: <nil>".
func (e *Error) Error() string {
	// A nil *Error, such as StageReport.Err of a stage that did not fail, must read as an engine error, not panic.
	if e == nil {
		return "engine: <nil>"
	}
	msg := "engine: " + string(e.Code)
	if e.Stage != "" {
		msg += " in " + string(e.Stage)
	}
	if e.KB != "" {
		msg += " (" + e.KB + ")"
	}
	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}
	return msg
}

// Unwrap returns the Cause. A nil *Error ends the chain.
func (e *Error) Unwrap() error {
	// A nil *Error inside an error must not panic errors.Is or errors.As; nil ends the chain.
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is reports whether the error matches target: an Error whose Code is
// CodeCanceled matches ErrCanceled. A nil *Error matches nothing.
func (e *Error) Is(target error) bool {
	// A nil *Error inside an error must not panic errors.Is; it matches nothing.
	if e == nil {
		return false
	}
	return target == ErrCanceled && e.Code == CodeCanceled
}

// IntentMode is the mode the intent stage was configured with.
type IntentMode string

const (
	IntentOff      IntentMode = "off"
	IntentBinary   IntentMode = "binary"
	IntentAdaptive IntentMode = "adaptive"
	IntentDeepRAG  IntentMode = "deep_rag"
)

var (
	stageNames = []StageName{
		StageIndex,
		StageIntent,
		StageCondense,
		StageTranslation,
		StageTransform,
		StageRetrieval,
		StageRerank,
		StageGeneration,
	}

	warningKinds = []WarningKind{WarningStaleIndex}

	codes = []Code{
		CodeInvalidArgument,
		CodeEngineClosed,
		CodeKBRootInvalid,
		CodeKBDuplicateID,
		CodeKBOverlap,
		CodeIndexNotFound,
		CodeIndexIncompatible,
		CodeIndexFailed,
		CodeProfileUnsupported,
		CodeModelRequired,
		CodeModelUnsupported,
		CodeModelUnavailable,
		CodeStageFailed,
		CodeRetrievalFailed,
		CodeLimitReached,
		CodeCanceled,
		CodeCloseFailed,
	}

	intentModes = []IntentMode{
		IntentOff,
		IntentBinary,
		IntentAdaptive,
		IntentDeepRAG,
	}
)

// stageValues is what one stage can be configured with and what it can run as.
type stageValues struct {
	configured []StageConfigured
	ran        []StageRan
}

// stages is the stage table: for each stage, what it can be configured with
// and what it can run as, in declared order. Where the spec's lenient fallback
// is a value the Ran column does not list, it is the last value.
var stages = map[StageName]stageValues{
	StageIndex: {
		configured: []StageConfigured{"host-managed"},
		ran:        []StageRan{"ready", "refused"},
	},
	StageIntent: {
		configured: []StageConfigured{"off", "binary", "adaptive", "deep_rag"},
		ran:        []StageRan{"off", "llm", "rule", "deep_rag"},
	},
	StageCondense: {
		configured: []StageConfigured{"on", "off"},
		ran:        []StageRan{"not_needed", "llm", "rule"},
	},
	StageTranslation: {
		configured: []StageConfigured{"auto", "on", "off"},
		ran:        []StageRan{"same_language", "applied", "disabled", "skipped"},
	},
	StageTransform: {
		configured: []StageConfigured{"none", "hyde", "multi_query", "decomposition", "step_back"},
		ran:        []StageRan{"none", "hyde", "multi_query", "decomposition", "step_back"},
	},
	StageRetrieval: {
		configured: []StageConfigured{"vector", "bm25", "hybrid"},
		ran:        []StageRan{"vector", "bm25", "hybrid"},
	},
	StageRerank: {
		configured: []StageConfigured{"off", "aikit", "cross_encoder", "llm", "local_maxsim"},
		ran:        []StageRan{"off", "aikit", "cross_encoder", "llm", "local_maxsim"},
	},
	StageGeneration: {
		configured: []StageConfigured{"always"},
		ran:        []StageRan{"model", "extractive"},
	},
}

// StageNames returns every stage, in declared order and in a new slice.
func StageNames() []StageName { return clone(stageNames) }

// ConfiguredValues returns what the stage can be configured with, in declared
// order and in a new slice, or nil when s is not a stage.
func (s StageName) ConfiguredValues() []StageConfigured { return clone(stages[s].configured) }

// RanValues returns what the stage can run as, in declared order and in a new
// slice, or nil when s is not a stage.
func (s StageName) RanValues() []StageRan { return clone(stages[s].ran) }

// WarningKinds returns every warning kind, in declared order and in a new
// slice.
func WarningKinds() []WarningKind { return clone(warningKinds) }

// Codes returns every Code, in declared order and in a new slice.
func Codes() []Code { return clone(codes) }

// IntentModes returns every IntentMode, in declared order and in a new slice.
func IntentModes() []IntentMode { return clone(intentModes) }

// clone returns a new slice that holds the values of src, so that a caller
// cannot change the package's tables through a slice an enumeration returned.
// An empty src gives nil.
func clone[T any](src []T) []T {
	return append([]T(nil), src...)
}
