// Package agent answers a question from a knowledge base with a ReAct (or
// Deep) agent over retrieved evidence. The TUI consumes its interfaces; a
// host builds one answer per question with NewAnswer.
package agent

import (
	"context"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// Turn is one chat message. Role is "user" or "assistant".
type Turn struct {
	Role    string
	Content string
}

// Sink carries the latest retrieval evidence from the agent to the TUI.
// Implementations must be safe for concurrent use.
type Sink interface {
	Set(hits []index.Hit)
	Get() []index.Hit
}

// Answerer produces grounded answers from the indexed knowledge base.
type Answerer interface {
	// Ask retrieves evidence for question, publishes it to the sink, then
	// runs the agent. It returns the answer and the ranked hits.
	Ask(ctx context.Context, history []Turn, question string) (string, []index.Hit, error)
}

// AnswerMeta is diagnostic context for one answer. The TUI shows it as a
// status line so users can see whether anaphora resolution and session memory
// actually ran.
type AnswerMeta struct {
	Intent        string
	IntentReason  string
	IntentEngine  string
	Condensed     bool
	Original      string
	Rewritten     string
	Method        string
	SearchQuery   string
	QueryLang     string
	KBLang        string
	Translated    bool
	TranslateFrom string
	TranslateTo   string
	FactsCount    int
	SessionTitle  string
	HasSummary    bool
	// Degraded is true when retrieval, the LLM, or grounding fell back to a
	// reduced path. Reason is a short machine-facing code shown in the TUI so
	// a silent degradation never looks like a normal grounded answer.
	Degraded bool
	Reason   string
}

// MetaAnswerer is an optional Answerer extension.
type MetaAnswerer interface {
	Answerer
	LastMeta() AnswerMeta
}

// StreamAnswerer is an optional Answerer extension that delivers answer text
// incrementally. onDelta is called once per text delta, in order, from the
// caller's goroutine. It returns the full assembled answer, the ranked hits
// and any error. Implementations must fail open like Ask.
type StreamAnswerer interface {
	Answerer
	AskStream(ctx context.Context, history []Turn, question string, onDelta func(string)) (string, []index.Hit, error)
}

// StreamHooks carries the delivery callbacks for one streamed answer.
// OnReset asks the consumer to discard text already delivered for a model
// round that turned out to be a tool-call round. It is optional.
//
// OnDelta is not limited to the agent's generation. When it is set, every
// intent route and every fallback delivers its answer text through it, so a
// host sees one stream for the whole answer.
type StreamHooks struct {
	OnDelta func(string)
	OnReset func()
}

// HookedStreamAnswerer is an optional extension of StreamAnswerer. Callers
// that can render a live transcript prefer it so tool-round preambles never
// leak into the answer. Implementations must behave like AskStream otherwise.
type HookedStreamAnswerer interface {
	StreamAnswerer
	AskStreamHooked(ctx context.Context, history []Turn, question string, hooks StreamHooks) (string, []index.Hit, error)
}

// NewSink creates an empty evidence sink. Implemented in evidence.go.
func NewSink() Sink {
	return newSink()
}
