package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/embed"
)

// errModelMissingHint is the one hint commands give when a model is absent.
const errModelMissingHint = "run 'kbcli model download'"

const (
	// errManyDirs is the refusal for commands that stay on one directory.
	errManyDirs = `--dir may be given more than once only for "kbcli search", "kbcli ask" and "kbcli reindex"`
	// errIndexOutManyDirs is the refusal for a caller-chosen file path with
	// several knowledge bases: each directory owns its own index file.
	errIndexOutManyDirs = "--index and --out cannot be combined with more than one --dir"
)

// modelMissing is the exit-code-2 failure for a command that needs a model
// which has not been downloaded. No command downloads on demand.
func modelMissing(cfg *config.Config) error {
	ref := strings.TrimSpace(cfg.EmbedModel)
	if ref == "" {
		ref = embed.DefaultRembedRef
	}
	return exitError(2, fmt.Errorf("model %s is not downloaded; %s", ref, errModelMissingHint))
}

// modelError maps the engine's missing-model codes onto the same hint. The
// pre-check in each command normally catches this first; a host can still
// change the profile while a command is running.
func modelError(cfg *config.Config, err error) error {
	var engineErr *engine.Error
	if errors.As(err, &engineErr) && engineErr != nil &&
		(engineErr.Code == engine.CodeProfileUnsupported || engineErr.Code == engine.CodeModelUnavailable) {
		return modelMissing(cfg)
	}
	return err
}

// ExitError carries a stable process exit code for headless callers.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

func exitError(code int, err error) error {
	return &ExitError{Code: code, Err: err}
}

// ExitCode maps an error to the CLI contract:
// 0 success, 2 config, 3 no index, 4 LLM, 5 retrieval, 1 other.
// A failed remote model probe is a retrieval failure (5) whatever its finer
// classification: the frozen Code set distinguishes causes, the exit code
// distinguishes the failing subsystem.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Code
	}
	if errors.Is(err, errNoIndex) || strings.Contains(err.Error(), "no kbcli index found") {
		return 3
	}
	var engineErr *engine.Error
	if errors.As(err, &engineErr) && engineErr != nil {
		switch engineErr.Code {
		case engine.CodeIndexNotFound:
			return 3
		case engine.CodeRetrievalFailed, engine.CodeModelUnavailable, engine.CodeModelUnsupported:
			return 5
		}
		switch {
		case engineErr.Stage == engine.StageRerank:
			return 5
		case engineErr.Code == engine.CodeStageFailed && engineErr.Stage == engine.StageRetrieval:
			return 5
		}
	}
	return 1
}
