package engine

import "github.com/ProjAnvil/kbcli/engine/retrieval"

// outcomeStatus derives the status of an Outcome from the stage reports, not
// from the answer's own diagnostics. The answer object says what happened;
// the engine says what that means to a host.
//
// No generation report means no answer was made: retrieval found nothing and
// the model was not called, so the outcome is refused. That is a normal
// return under either policy. The other statuses are only reachable under
// lenient: strict fails the call instead of returning a degraded or an
// extractive answer.
func outcomeStatus(gen, intent retrieval.Run, runs []retrieval.Run, lenient bool) Status {
	if gen.Ran == "" {
		return StatusRefused
	}
	if lenient {
		if gen.Ran == "extractive" {
			return StatusExtractive
		}
		if stageFellBack(intent, runs) {
			return StatusDegraded
		}
	}
	return StatusAnswered
}

// stageFellBack says whether any stage that was asked to do something did
// something else. off and deep_rag are configured intent values, not
// fallbacks; so are not_needed, same_language, disabled and a transform whose
// configured value is none.
func stageFellBack(intent retrieval.Run, runs []retrieval.Run) bool {
	if intent.Ran == "rule" {
		return true
	}
	for _, run := range runs {
		switch run.Name {
		case "condense":
			if run.Ran == "rule" {
				return true
			}
		case "translation":
			if run.Ran == "skipped" {
				return true
			}
		case "transform":
			if run.Configured != "none" && run.Ran == "none" {
				return true
			}
		case "retrieval", "rerank":
			if run.Err != nil {
				return true
			}
		}
	}
	return false
}
