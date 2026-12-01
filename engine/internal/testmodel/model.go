// Package testmodel is the scripted chat model used by the engine's own
// tests. It lives under engine/internal so that engine tests can use it
// without importing the public enginetest package, which depends on engine.
package testmodel

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/core/schema"
	"github.com/projanvil/langchain-golang/core/tools"
)

// Model is a scripted language.ChatModel. A script matches a substring of the
// system prompt; the first matching script answers. A call with no script
// returns the Default.
//
// A script is chosen by the system prompt of the call alone. Stream answers
// with the script's deltas and Invoke with its Content; when a script has no
// deltas, Stream fails and Invoke still answers.
//
// The zero Model answers nothing: every reply is empty until Default or On
// says otherwise. A Model is safe for use by several goroutines at once.
type Model struct {
	mu      sync.Mutex
	def     string        // the reply to a call no script matches
	scripts []modelScript // in the order On registered them
	calls   []Call        // every call, in order
}

// modelScript is one registered Script and the text its system prompt holds.
type modelScript struct {
	match  string
	script Script
}

// Script is one scripted reply of a Model.
type Script struct {
	Content string   // the reply to Invoke
	Stream  []string // the deltas Stream delivers; nil = Stream fails
	Err     error    // both Invoke and Stream fail with it
}

// Call is one call a host made on a Model.
type Call struct {
	System, User string // the first message when it is a system message; the last message
	Streamed     bool   // the call came through Stream, not Invoke
}

// NewModel returns a Model that answers nothing until it is given a Default
// or a script.
func NewModel() *Model {
	return &Model{}
}

// Default sets the reply to a call that no script matches.
func (m *Model) Default(content string) *Model {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.def = content
	return m
}

// On registers s as the reply to every call whose system prompt holds
// systemSubstring. Of two scripts that match one call, the one registered
// first answers.
func (m *Model) On(systemSubstring string, s Script) *Model {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scripts = append(m.scripts, modelScript{match: systemSubstring, script: s})
	return m
}

// Calls returns every call made so far, in order. The slice is the caller's:
// changing it changes nothing a later Calls returns.
func (m *Model) Calls() []Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Call(nil), m.calls...)
}

// answer records one call and returns the script that answers it, and whether
// a script did: otherwise the reply is the Default.
func (m *Model) answer(input []messages.Message, streamed bool) (s Script, matched bool) {
	call := Call{User: lastContent(input), Streamed: streamed}
	if len(input) > 0 && input[0].Role == messages.RoleSystem {
		call.System = input[0].Content
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, call)
	for _, candidate := range m.scripts {
		if strings.Contains(call.System, candidate.match) {
			return candidate.script, true
		}
	}
	return Script{Content: m.def}, false
}

// lastContent is the content of the last message, or empty when there is none.
func lastContent(input []messages.Message) string {
	if len(input) == 0 {
		return ""
	}
	return input[len(input)-1].Content
}

// Invoke answers with the script's Content.
func (m *Model) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	s, _ := m.answer(input, false)
	if s.Err != nil {
		return messages.Message{}, s.Err
	}
	return messages.AI(s.Content), nil
}

// Batch invokes the model for every input, one after the other, so that the
// calls are recorded in the order of the inputs.
func (m *Model) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
	out := make([]messages.Message, len(inputs))
	for i, input := range inputs {
		reply, err := m.Invoke(ctx, input, opts...)
		if err != nil {
			return nil, err
		}
		out[i] = reply
	}
	return out, nil
}

// Stream delivers the script's deltas as one message chunk each. A call that
// no script matches streams the Default as one delta, and nothing when the
// Default is empty.
func (m *Model) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	s, matched := m.answer(input, true)
	if s.Err != nil {
		return nil, s.Err
	}
	deltas := s.Stream
	if deltas == nil {
		if matched {
			return nil, errors.New("enginetest: the script that answers this call has no Stream, so Stream fails")
		}
		if s.Content != "" {
			deltas = []string{s.Content}
		}
	}
	chunks := make([]messages.Message, len(deltas))
	for i, delta := range deltas {
		chunks[i] = messages.AI(delta)
	}
	return runnables.NewSliceStream(chunks), nil
}

// BindTools returns the same Model: a script carries no tool call, so the
// tools change nothing it answers.
func (m *Model) BindTools([]tools.Tool) (language.ChatModel, error) {
	return m, nil
}

// Capabilities says the Model streams and does not call tools.
func (m *Model) Capabilities() language.ChatModelCapabilities {
	return language.ChatModelCapabilities{Streaming: true}
}

// InputSchema is the schema of the messages a Model takes.
func (m *Model) InputSchema() schema.Schema {
	return schema.Schema{
		"type":        "array",
		"description": "chat messages",
	}
}

// OutputSchema is the schema of the message a Model returns.
func (m *Model) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{
		"role":    schema.String("message role"),
		"content": schema.String("message content"),
	})
}
