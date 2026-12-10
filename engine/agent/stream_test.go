package agent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/langchain/agents"
)

// eventStreamStub is a pull-based stream of canned StreamEvents.
type eventStreamStub struct {
	events []agents.StreamEvent
	i      int
	err    error
	closed bool
}

func (s *eventStreamStub) Next(ctx context.Context) (agents.StreamEvent, bool, error) {
	if s.err != nil {
		return agents.StreamEvent{}, false, s.err
	}
	if s.i >= len(s.events) {
		return agents.StreamEvent{}, false, nil
	}
	ev := s.events[s.i]
	s.i++
	return ev, true, nil
}

func (s *eventStreamStub) Close() error {
	s.closed = true
	return nil
}

// streamStub implements both invoker and streamInvoker. It records which path
// the answer took so fallback tests can assert Invoke was used.
type streamStub struct {
	events      []agents.StreamEvent
	streamErr   error
	invokeMsgs  []messages.Message
	invokeErr   error
	streamCalls int
	invokeCalls int
	lastStream  *eventStreamStub
}

func (s *streamStub) Invoke(ctx context.Context, msgs []messages.Message) ([]messages.Message, error) {
	s.invokeCalls++
	return s.invokeMsgs, s.invokeErr
}

func (s *streamStub) StreamEvents(ctx context.Context, msgs []messages.Message) (runnables.Stream[agents.StreamEvent], error) {
	s.streamCalls++
	if s.streamErr != nil {
		return nil, s.streamErr
	}
	s.lastStream = &eventStreamStub{events: s.events}
	return s.lastStream, nil
}

func streamMessagePtr(m messages.Message) *messages.Message { return &m }

// deltaEvents builds a realistic model-node event sequence with one terminal
// event carrying the assembled answer.
func deltaEvents(parts ...string) []agents.StreamEvent {
	full := strings.Join(parts, "")
	evs := []agents.StreamEvent{{Type: agents.StreamNodeStart, Node: "model"}}
	for _, p := range parts {
		evs = append(evs, agents.StreamEvent{Type: agents.StreamModelDelta, Node: "model", Text: p})
	}
	return append(evs,
		agents.StreamEvent{Type: agents.StreamModelEnd, Node: "model", Message: streamMessagePtr(messages.AI(full))},
		agents.StreamEvent{Type: agents.StreamEnd, Message: streamMessagePtr(messages.AI(full))},
	)
}

// streamingAnswer is an answer with two hits that streams and invokes with
// stub.
func streamingAnswer(t *testing.T, stub *streamStub) *answer {
	t.Helper()
	a, err := newAnswerWith(answerOptions(&fakeRetriever{hits: makeHits(2)}), stub, stub)
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}
	return a
}

func TestAskStreamDeliversDeltasInOrder(t *testing.T) {
	stub := &streamStub{events: deltaEvents("Hel", "lo ", "world")}
	r := streamingAnswer(t, stub)

	var got []string
	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(d string) {
		got = append(got, d)
	}})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	want := []string{"Hel", "lo ", "world"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deltas = %q, want %q", got, want)
	}
	if answer != "Hello world" {
		t.Fatalf("answer = %q, want %q", answer, "Hello world")
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %d, want 2", len(hits))
	}
	if stub.invokeCalls != 0 {
		t.Fatalf("Invoke called %d times on the streaming path", stub.invokeCalls)
	}
	if stub.lastStream == nil || !stub.lastStream.closed {
		t.Fatal("stream was not closed after draining")
	}
}

func TestAskStreamFallsBackOnStreamStartError(t *testing.T) {
	stub := &streamStub{
		streamErr:  errors.New("stream down"),
		invokeMsgs: []messages.Message{messages.AI("invoke answer")},
	}
	r := streamingAnswer(t, stub)

	var got []string
	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(d string) {
		got = append(got, d)
	}})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream must fail open: %v", err)
	}
	if answer != "invoke answer" {
		t.Fatalf("answer = %q, want the Invoke fallback", answer)
	}
	if len(got) != 1 || got[0] != "invoke answer" {
		t.Fatalf("deltas on failed stream = %q, want the Invoke answer as one delta", got)
	}
	if len(hits) != 2 || stub.invokeCalls != 1 {
		t.Fatalf("hits=%d invokeCalls=%d, want 2/1", len(hits), stub.invokeCalls)
	}
}

func TestAskStreamFallsBackOnEmptyStream(t *testing.T) {
	stub := &streamStub{
		events:     []agents.StreamEvent{{Type: agents.StreamEnd, Message: streamMessagePtr(messages.AI(""))}},
		invokeMsgs: []messages.Message{messages.AI("recovered")},
	}
	r := streamingAnswer(t, stub)

	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(string) {}})
	answer, _ := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream must fail open: %v", err)
	}
	if answer != "recovered" || stub.invokeCalls != 1 {
		t.Fatalf("answer=%q invokeCalls=%d, want recovered/1", answer, stub.invokeCalls)
	}
}

func TestAskStreamUsesTerminalMessageWithoutDeltas(t *testing.T) {
	stub := &streamStub{events: []agents.StreamEvent{{
		Type:    agents.StreamEnd,
		Message: streamMessagePtr(messages.AI("terminal only")),
	}}}
	r := streamingAnswer(t, stub)

	var got []string
	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(d string) {
		got = append(got, d)
	}})
	answer, _ := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if answer != "terminal only" || len(got) != 1 || got[0] != "terminal only" {
		t.Fatalf("answer=%q deltas=%q, want the terminal answer delivered as one delta", answer, got)
	}
	if stub.invokeCalls != 0 {
		t.Fatal("Invoke must not run when the terminal event carries the answer")
	}
}

func TestAskStreamWithoutStreamerFallsBackToInvoke(t *testing.T) {
	stub := &streamStub{invokeMsgs: []messages.Message{messages.AI("plain invoke")}}
	// The answer can invoke with stub but has no streamer.
	r, err := newAnswerWith(answerOptions(&fakeRetriever{hits: makeHits(1)}), stub, nil)
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}

	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(string) {}})
	answer, _ := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if answer != "plain invoke" || stub.invokeCalls != 1 || stub.streamCalls != 0 {
		t.Fatalf("answer=%q invoke=%d stream=%d", answer, stub.invokeCalls, stub.streamCalls)
	}
}

func TestAskStreamDirectKeepsShortAnswer(t *testing.T) {
	completion := func(ctx context.Context, system, user string) (string, error) {
		if strings.Contains(system, "Classify the user message") {
			return `{"intent":"direct","reason":"test reason"}`, nil
		}
		return "Hello there", nil
	}
	model := newCompletionModel(completion)
	stub := &streamStub{invokeMsgs: []messages.Message{messages.AI("unused")}}
	r := stubAnswer(t, &fakeRetriever{hits: makeHits(1)}, stub, stub, func(o *AnswerOptions) {
		o.Model = model
		o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(CompleteWith(model)))
	})

	var got []string
	res, err := r.Run(context.Background(), nil, "hello", StreamHooks{OnDelta: func(d string) {
		got = append(got, d)
	}})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if answer != "Hello there" || len(hits) != 0 {
		t.Fatalf("direct answer/hits = %q/%d", answer, len(hits))
	}
	if len(got) != 1 || got[0] != "Hello there" {
		t.Fatalf("direct deltas = %q, want the answer as one delta", got)
	}
	if stub.streamCalls != 0 || stub.invokeCalls != 0 {
		t.Fatal("direct route must not start the agent's streaming or invoke path")
	}
}

// toolRoundEvents models a ReAct run: the first model round is a preamble
// that ends in a tool call, then a tools node runs, then the final model
// round produces the answer.
func toolRoundEvents() []agents.StreamEvent {
	preamble := messages.AI("Let me look that up.")
	preamble.ToolCalls = []messages.ToolCall{{Name: "kb_search", Args: map[string]any{"q": "x"}}}
	return []agents.StreamEvent{
		{Type: agents.StreamNodeStart, Node: agents.ModelNodeName},
		{Type: agents.StreamModelDelta, Node: agents.ModelNodeName, Text: "Let me look"},
		{Type: agents.StreamModelDelta, Node: agents.ModelNodeName, Text: " that up."},
		{Type: agents.StreamModelEnd, Node: agents.ModelNodeName, Message: &preamble},
		{Type: agents.StreamNodeStart, Node: agents.ToolsNodeName},
		{Type: agents.StreamToolStart, Node: agents.ToolsNodeName, ToolName: "kb_search"},
		{Type: agents.StreamToolEnd, Node: agents.ToolsNodeName, ToolName: "kb_search"},
		{Type: agents.StreamNodeStart, Node: agents.ModelNodeName},
		{Type: agents.StreamModelDelta, Node: agents.ModelNodeName, Text: "The answer "},
		{Type: agents.StreamModelDelta, Node: agents.ModelNodeName, Text: "is 42."},
		{Type: agents.StreamModelEnd, Node: agents.ModelNodeName, Message: streamMessagePtr(messages.AI("The answer is 42."))},
		{Type: agents.StreamEnd, Message: streamMessagePtr(messages.AI("The answer is 42."))},
	}
}

func TestAskStreamHookedDropsToolRoundPreamble(t *testing.T) {
	stub := &streamStub{events: toolRoundEvents()}
	r := streamingAnswer(t, stub)

	var got []string
	resets := 0
	res, err := r.Run(context.Background(), nil, "q", StreamHooks{
		OnDelta: func(d string) { got = append(got, d) },
		OnReset: func() { resets++ },
	})
	answer, _ := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	if answer != "The answer is 42." {
		t.Fatalf("answer = %q, want only the final round", answer)
	}
	if resets != 1 {
		t.Fatalf("OnReset called %d times, want 1", resets)
	}
	if stub.invokeCalls != 0 {
		t.Fatalf("Invoke called %d times on a healthy stream", stub.invokeCalls)
	}
	// All deltas are still delivered live; OnReset is what tells the UI to
	// clear the preamble before the final round renders.
	want := []string{"Let me look", " that up.", "The answer ", "is 42."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("deltas = %q, want %q", got, want)
	}
}

func TestAskStreamKeepsFinalTextOnUpstreamContextCanceled(t *testing.T) {
	// Some tool-using runs terminate with a wrapped context.Canceled that is
	// NOT a caller cancellation. The collected final answer must win instead
	// of restarting the agent through Invoke.
	stub := &streamStub{
		events: []agents.StreamEvent{
			{Type: agents.StreamNodeStart, Node: agents.ModelNodeName},
			{Type: agents.StreamModelDelta, Node: agents.ModelNodeName, Text: "Done."},
			{Type: agents.StreamModelEnd, Node: agents.ModelNodeName, Message: streamMessagePtr(messages.AI("Done."))},
			{Type: agents.StreamEnd, Err: context.Canceled},
		},
		invokeMsgs: []messages.Message{messages.AI("should not be used")},
	}
	r := streamingAnswer(t, stub)

	res, err := r.Run(context.Background(), nil, "q", StreamHooks{OnDelta: func(string) {}})
	answer, _ := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if answer != "Done." {
		t.Fatalf("answer = %q, want the streamed text", answer)
	}
	if stub.invokeCalls != 0 {
		t.Fatalf("Invoke fell back %d times on an upstream cancel", stub.invokeCalls)
	}
}

func TestAskStreamPropagatesCallerCancellation(t *testing.T) {
	stub := &streamStub{
		events:     []agents.StreamEvent{{Type: agents.StreamEnd, Err: context.Canceled}},
		invokeMsgs: []messages.Message{messages.AI("should not be used")},
	}
	r := streamingAnswer(t, stub)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := r.Run(ctx, nil, "q", StreamHooks{OnDelta: func(string) {}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if stub.invokeCalls != 0 {
		t.Fatalf("Invoke ran %d times on a caller cancellation", stub.invokeCalls)
	}
}

func TestAskStreamAskDoesNotRecordFallbackOnCancel(t *testing.T) {
	stub := &streamStub{
		events:     []agents.StreamEvent{{Type: agents.StreamEnd, Err: context.Canceled}},
		invokeMsgs: []messages.Message{messages.AI("should not be used")},
	}
	r := streamingAnswer(t, stub)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := r.Run(ctx, nil, "q", StreamHooks{OnDelta: func(string) {}})
	answer, _ := res.Answer, res.Hits
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(answer, "LLM unavailable") {
		t.Fatalf("cancelled run fabricated a fallback answer: %q", answer)
	}
	if answer != "" {
		t.Fatalf("cancelled run returned an answer: %q", answer)
	}
}
