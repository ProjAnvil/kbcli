package enginetest

import "errors"

// Faults is the stage fault injector: a Model that fails exactly one stage.
// Failing is the package-level constructor; the type names the machinery a
// host is given.
type Faults struct{ stage string }

// The stages a host can fail, as StageReport names them.
const (
	FaultIntent      = "intent"
	FaultCondense    = "condense"
	FaultTranslation = "translation"
	FaultTransform   = "transform"
	FaultRerank      = "rerank"
	FaultGeneration  = "generation"
	FaultGenStream   = "generation_stream"
)

// stageMatchers is the ordered list of prompts a fault can match. The
// generation matchers come last: the agent's system prompt is long, and a
// narrower stage prompt must win if the two were ever to overlap.
var stageMatchers = []struct{ stage, match string }{
	// engine/i18n/strings_en.go, intent.task.
	{FaultIntent, "Classify the user message by intent"},
	// engine/i18n/strings_en.go, condense.system_en.
	{FaultCondense, "Judge whether the current question can stand alone"},
	// engine/retrieval/translation.go, translateQuery.
	{FaultTranslation, "Translate the retrieval query into"},
	// engine/retrieval/transform.go, hyDE (the transform the matrix uses).
	{FaultTransform, "Write a short passage that would answer the question"},
	// engine/retrieval/rerank.go, llmRerank.
	{FaultRerank, "Rank the numbered passages by relevance to the question"},
	// engine/agent/prompt.go, personaEn: the start of the agent's system prompt.
	{FaultGeneration, "You are kbcli, a read-only research assistant"},
	{FaultGenStream, "You are kbcli, a read-only research assistant"},
}

// Failing returns a Model whose one failing script answers the prompt of
// stage with an error named after the stage. Every other prompt answers "ok",
// so a host can isolate one stage under PolicyStrict: the injected fault is
// the only thing that can make that call fail.
func Failing(stage string) *Model {
	m := NewModel().Default("ok")
	// The two generation faults share one matcher: the stream fault must be
	// the first script Stream finds for the agent prompt, or the plain
	// generation script would answer it and hide the injected error.
	fails := func(candidate string) bool {
		if candidate == stage {
			return true
		}
		return (stage == FaultGenStream && candidate == FaultGeneration) ||
			(stage == FaultGeneration && candidate == FaultGenStream)
	}
	for _, candidate := range stageMatchers {
		script := Script{Content: "ok", Stream: []string{"ok"}}
		if fails(candidate.stage) {
			script = Script{Err: errors.New("enginetest: injected " + stage + " fault")}
		}
		m.On(candidate.match, script)
	}
	return m
}
