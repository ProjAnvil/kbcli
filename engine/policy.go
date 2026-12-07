package engine

import "github.com/ProjAnvil/kbcli/engine/retrieval"

// strictSearchError returns the first stage of a search that did not run as
// configured, or nil. The stages are examined in the order they ran: condense,
// translation, transform, retrieval, rerank. A stage that reported
// not_needed, same_language, disabled, or its own configured value ran as it
// was asked to and never fails.
//
// modelNil says the request carried no Model. A stage that then needed one
// fails with MODEL_REQUIRED instead of STAGE_FAILED; retrieval is the
// exception, because it embeds with the index's own embedder and never asks
// the request for a model.
func strictSearchError(runs []retrieval.Run, modelNil bool) *Error {
	for _, run := range runs {
		switch StageName(run.Name) {
		case StageCondense:
			if run.Ran == "rule" {
				return strictStageError(StageCondense, run.Err, modelNil)
			}
		case StageTranslation:
			if run.Err != nil {
				return strictStageError(StageTranslation, run.Err, modelNil)
			}
		case StageTransform:
			if run.Configured != "none" && run.Ran == "none" {
				return strictStageError(StageTransform, run.Err, modelNil)
			}
		case StageRetrieval:
			if run.Err != nil {
				return &Error{Code: CodeRetrievalFailed, Stage: StageRetrieval, Cause: run.Err}
			}
		case StageRerank:
			if run.Err != nil {
				return strictStageError(StageRerank, run.Err, modelNil)
			}
		}
	}
	return nil
}

// strictIntentError returns the error of an intent stage that routed by rule
// although a model was configured to decide, or nil. Off and deep_rag are
// configured values, not fallbacks: both run as they were asked to.
func strictIntentError(run retrieval.Run, modelNil bool) *Error {
	if StageName(run.Name) != StageIntent || run.Ran != "rule" {
		return nil
	}
	if run.Configured != "binary" && run.Configured != "adaptive" {
		return nil
	}
	return strictStageError(StageIntent, run.Err, modelNil)
}

// strictGenerationError returns the error of a generation stage that did not
// run as configured, or nil. Using all the tool rounds is LIMIT_REACHED; an
// answer that had to be extracted from the evidence instead of written by the
// model is STAGE_FAILED.
func strictGenerationError(gen retrieval.Run, limitReached bool) *Error {
	if limitReached {
		return &Error{Code: CodeLimitReached, Stage: StageGeneration, Cause: gen.Err}
	}
	if gen.Ran == "extractive" {
		return &Error{Code: CodeStageFailed, Stage: StageGeneration, Cause: gen.Err}
	}
	return nil
}

// strictStageError is the error of a stage that fell back. Under strict a
// missing Model is the reason, and otherwise the stage's own failure is.
func strictStageError(stage StageName, cause error, modelNil bool) *Error {
	code := CodeStageFailed
	if modelNil {
		code = CodeModelRequired
	}
	return &Error{Code: code, Stage: stage, Cause: cause}
}

// staleIngestFields says whether stale names a drift in how the index was
// built rather than only in the embedder it recorded. Ruling 3 makes an
// embedder that differs from the request's a warning under either policy, so
// embedder, embed_model and its derived embed_domain never fail a search.
func staleIngestFields(stale []string) bool {
	for _, field := range stale {
		switch field {
		case "embedder", "embed_model", "embed_domain", "embed_dim":
		default:
			return true
		}
	}
	return false
}
