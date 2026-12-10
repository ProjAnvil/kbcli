package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	graphtypes "github.com/projanvil/langchain-golang/langgraph/types"
)

// TestWocaAnswerStream checks that the woca-backed answer keeps the host's
// system prompt, publishes evidence and delivers token deltas.
func TestWocaAnswerStream(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	opts := answerOptions(ret)
	opts.Model = language.NewFakeChatModel()
	opts.Agent = agentWoca

	runner, err := NewAnswer(opts)
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	var streamed strings.Builder
	res, err := runner.Run(context.Background(), nil, "what is this?", StreamHooks{
		OnDelta: func(s string) { streamed.WriteString(s) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.TrimSpace(res.Answer) == "" {
		t.Fatal("empty answer")
	}
	if res.Answer != streamed.String() {
		t.Fatalf("answer %q differs from streamed %q", res.Answer, streamed.String())
	}
	if res.Generation.Ran != "model" {
		t.Fatalf("generation stage = %+v", res.Generation)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("hits = %d, want 2", len(res.Hits))
	}
}

// TestWocaAnswerNoStream checks the zero StreamHooks path.
func TestWocaAnswerNoStream(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(1)}
	opts := answerOptions(ret)
	opts.Model = language.NewFakeChatModel()
	opts.Agent = agentWoca

	runner, err := NewAnswer(opts)
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	res, err := runner.Run(context.Background(), nil, "plain question", StreamHooks{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.TrimSpace(res.Answer) == "" {
		t.Fatal("empty answer")
	}
	if res.Meta.Degraded {
		t.Fatalf("unexpected degradation: %s", res.Meta.Reason)
	}
}

// wocaTestBackend builds a backend with one kb_search tool that counts its
// calls. The host owns the tool, so the test drives the same surface the
// answer uses.
func wocaTestBackend(t *testing.T, model language.ChatModel, rounds int, calls *int) *wocaBackend {
	t.Helper()
	tool, err := coretools.FromFunc("kb_search", "search the knowledge base",
		func(ctx context.Context, args map[string]any) (any, error) {
			if calls != nil {
				*calls = *calls + 1
			}
			return "a hit", nil
		})
	if err != nil {
		t.Fatalf("FromFunc: %v", err)
	}
	return &wocaBackend{model: model, tools: []coretools.Tool{tool}, rounds: rounds}
}

// wocaMessages is the shape Run builds: a grounding system prompt, the
// evidence message and the final question as the last message.
func wocaMessages() []messages.Message {
	return []messages.Message{
		messages.System("grounding prompt"),
		messages.Human("question with evidence"),
		messages.Human("final question"),
	}
}

// wocaToolCallModel emits a tool call in the first model round and a text
// answer in the second. A non-streaming capability makes the fake fall back
// to Invoke, which woca still streams one whole chunk at a time.
func wocaToolCallModel(tool string, tail ...messages.Message) language.ChatModel {
	responses := []messages.Message{
		{Role: messages.RoleAI, Content: "Searching.", ToolCalls: []messages.ToolCall{
			{ID: "call-1", Name: tool, Args: map[string]any{"query": "woca"}},
		}},
	}
	responses = append(responses, tail...)
	return language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(responses...),
	)
}

// TestWocaAnswerRejectsMalformedMessages checks that the host's message
// slice must start with the grounding system prompt.
func TestWocaAnswerRejectsMalformedMessages(t *testing.T) {
	w := wocaTestBackend(t, language.NewFakeChatModel(), 5, nil)
	cases := []struct {
		name string
		msgs []messages.Message
	}{
		{"no messages", nil},
		{"one message", []messages.Message{messages.System("grounding")}},
		{"no system message first", []messages.Message{messages.Human("a"), messages.Human("b")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := w.answer(context.Background(), tc.msgs, StreamHooks{}, nil); err == nil {
				t.Fatal("answer accepted a message slice without a leading system message")
			}
		})
	}
}

// TestWocaAnswerToolRoundResetsStream checks that a tool round discards the
// preamble already streamed and reports the tool lifecycle to the host.
func TestWocaAnswerToolRoundResetsStream(t *testing.T) {
	var calls int
	model := wocaToolCallModel("kb_search", messages.AI("the grounded answer"))
	w := wocaTestBackend(t, model, 5, &calls)
	var resets, deltas, delivered int
	got, err := w.answer(context.Background(), wocaMessages(), StreamHooks{
		OnDelta: func(string) { deltas++ },
		OnReset: func() { resets++ },
	}, func() { delivered++ })
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if calls != 1 {
		t.Fatalf("kb_search invoked %d times, want 1", calls)
	}
	if resets != 1 {
		t.Fatalf("OnReset called %d times, want 1", resets)
	}
	if deltas == 0 {
		t.Fatal("no text delta was delivered")
	}
	if delivered == 0 {
		t.Fatal("tool lifecycle events never called deliver")
	}
	if got != "the grounded answer" {
		t.Fatalf("answer = %q, want %q", got, "the grounded answer")
	}
}

// TestWocaAnswerMaxRoundsIsRecursionError checks that the woca round cap is
// mapped back to the error the answer pipeline uses for LimitReached.
func TestWocaAnswerMaxRoundsIsRecursionError(t *testing.T) {
	model := language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(messages.Message{Role: messages.RoleAI, Content: "loop", ToolCalls: []messages.ToolCall{
			{ID: "call-1", Name: "kb_search", Args: map[string]any{"query": "woca"}},
		}}),
	)
	w := wocaTestBackend(t, model, 1, nil)
	_, err := w.answer(context.Background(), wocaMessages(), StreamHooks{}, nil)
	var recursionErr *graphtypes.GraphRecursionError
	if !errors.As(err, &recursionErr) {
		t.Fatalf("answer error = %v, want a GraphRecursionError", err)
	}
	if recursionErr.Limit != 1 {
		t.Fatalf("recursion limit = %d, want 1", recursionErr.Limit)
	}
}

// TestWocaAnswerErrorResult checks that a model failure reaches the host as
// an error instead of an empty or degraded answer.
func TestWocaAnswerErrorResult(t *testing.T) {
	model := &scriptedChatModel{rounds: []modelRound{
		{stream: []string{}, err: errors.New("model unavailable")},
	}}
	w := wocaTestBackend(t, model, 5, nil)
	_, err := w.answer(context.Background(), wocaMessages(), StreamHooks{}, nil)
	if err == nil {
		t.Fatal("answer accepted a failed model call")
	}
	if !strings.Contains(err.Error(), "model unavailable") {
		t.Fatalf("error = %v, want the model failure", err)
	}
}

// TestWocaAnswerEmptyStream checks that a turn with no text at all is
// rejected instead of returning an empty answer.
func TestWocaAnswerEmptyStream(t *testing.T) {
	model := language.NewFakeChatModel(language.WithResponses(messages.AI("")))
	w := wocaTestBackend(t, model, 5, nil)
	_, err := w.answer(context.Background(), wocaMessages(), StreamHooks{}, nil)
	if err == nil || !strings.Contains(err.Error(), "empty answer stream") {
		t.Fatalf("error = %v, want an empty answer stream error", err)
	}
}

// TestWocaAnswerCanceledContext checks that a cancelled turn does not start
// a session or fabricate an answer.
func TestWocaAnswerCanceledContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cancel()
	w := wocaTestBackend(t, language.NewFakeChatModel(), 5, nil)
	if _, err := w.answer(ctx, wocaMessages(), StreamHooks{}, nil); err == nil {
		t.Fatal("answer accepted a cancelled context")
	}
}

// TestNewAnswerDefaultsToWoca checks that a host that names no agent gets the
// woca backend, matching the engine's zero-value QueryOptions default.
func TestNewAnswerDefaultsToWoca(t *testing.T) {
	opts := answerOptions(&fakeRetriever{hits: makeHits(1)})
	opts.Model = language.NewFakeChatModel()
	opts.Agent = ""

	runner, err := NewAnswer(opts)
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	a, ok := runner.(*answer)
	if !ok {
		t.Fatalf("NewAnswer returned %T, want *answer", runner)
	}
	if a.woca == nil {
		t.Fatal("NewAnswer with an empty Agent built a langchain agent, want the woca backend")
	}
	if a.opts.Agent != agentWoca {
		t.Errorf("Normalized Agent = %q, want %q", a.opts.Agent, agentWoca)
	}
}
