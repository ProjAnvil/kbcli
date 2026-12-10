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
)

// chunkStream is a ChatModel stream of text deltas. failAt makes Next fail
// after that many deltas, so a caller can exercise a mid-stream fallback.
type chunkStream struct {
	deltas []string
	failAt int
	i      int
}

func (s *chunkStream) Next(context.Context) (messages.Message, bool, error) {
	if s.failAt >= 0 && s.i == s.failAt {
		return messages.Message{}, false, errors.New("stream broke mid-flight")
	}
	if s.i >= len(s.deltas) {
		return messages.Message{}, false, nil
	}
	d := s.deltas[s.i]
	s.i++
	return messages.AI(d), true, nil
}

func (s *chunkStream) Close() error { return nil }

// streamCompletionModel is a completionModel that streams its answer in
// deltas. It records the call, so a fallback to Invoke stays visible.
type streamCompletionModel struct {
	*completionModel
	deltas []string
	failAt int
}

func newStreamCompletionModel(complete func(context.Context, string, string) (string, error), deltas []string, failAt int) *streamCompletionModel {
	return &streamCompletionModel{
		completionModel: newCompletionModel(complete),
		deltas:          deltas,
		failAt:          failAt,
	}
}

func (m *streamCompletionModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	system, user := chatSystemAndUser(input)
	m.completionModel.mu.Lock()
	m.completionModel.calls = append(m.completionModel.calls, [2]string{system, user})
	m.completionModel.mu.Unlock()
	return &chunkStream{deltas: m.deltas, failAt: m.failAt}, nil
}

// streamCapture records what a consumer of the stream sees: every delta and
// the text left after the resets.
type streamCapture struct {
	text   strings.Builder
	parts  []string
	resets int
}

func (c *streamCapture) hooks() StreamHooks {
	return StreamHooks{
		OnDelta: func(d string) {
			c.parts = append(c.parts, d)
			c.text.WriteString(d)
		},
		OnReset: func() {
			c.resets++
			c.text.Reset()
		},
	}
}

// classifierJSON is the completion of a classifier that routes to intent.
func classifierJSON(choice string) func(context.Context, string, string) (string, error) {
	return func(ctx context.Context, system, user string) (string, error) {
		if strings.Contains(system, "Classify the user message") {
			return `{"intent":"` + choice + `","reason":"test"}`, nil
		}
		return "direct answer", nil
	}
}

// TestEveryIntentDeliversAnswerThroughOnDelta pins the engine contract: a
// host that renders OnDelta sees one stream for the whole answer, whatever
// route the classifier chose. The text after the resets rebuilds Answer.
func TestEveryIntentDeliversAnswerThroughOnDelta(t *testing.T) {
	cases := []struct {
		name   string
		mode   string
		choice string
	}{
		{"direct", intent.ModeAdaptive, intent.Direct},
		{"quick_rag", intent.ModeAdaptive, intent.QuickRAG},
		{"deep_rag", intent.ModeAdaptive, intent.DeepRAG},
		{"rag_with_routing_off", intent.ModeOff, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model := newStreamCompletionModel(classifierJSON(tc.choice), []string{"direct ", "answer"}, -1)
			stub := &streamStub{
				events:     deltaEvents("grounded ", "[1]"),
				invokeMsgs: []messages.Message{messages.AI("grounded [1]")},
			}
			a := stubAnswer(t, &fakeRetriever{hits: makeHits(2)}, stub, stub, func(o *AnswerOptions) {
				o.Model = model
				o.IntentMode = tc.mode
				o.RetryStream = true
				o.Classifier = intent.New(tc.mode, "en", intent.CompleteFunc(CompleteWith(model)))
			})

			cap := &streamCapture{}
			res, err := a.Run(context.Background(), nil, "what is it?", cap.hooks())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(cap.parts) == 0 {
				t.Fatal("no answer delta was delivered")
			}
			if cap.text.String() != res.Answer {
				t.Fatalf("delivered text = %q, Answer = %q", cap.text.String(), res.Answer)
			}
		})
	}
}

// TestDirectAnswerStreamsModelDeltas checks the direct route uses the model's
// Stream rather than one Invoke, so a long greeting arrives incrementally.
func TestDirectAnswerStreamsModelDeltas(t *testing.T) {
	model := newStreamCompletionModel(classifierJSON(intent.Direct), []string{"Hel", "lo ", "there"}, -1)
	stub := &streamStub{}
	a := stubAnswer(t, &fakeRetriever{}, stub, stub, func(o *AnswerOptions) {
		o.Model = model
		o.Classifier = intent.New(intent.ModeAdaptive, "en", intent.CompleteFunc(CompleteWith(model)))
	})

	cap := &streamCapture{}
	res, err := a.Run(context.Background(), nil, "hello", cap.hooks())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if want := []string{"Hel", "lo ", "there"}; !reflect.DeepEqual(cap.parts, want) {
		t.Fatalf("deltas = %q, want %q", cap.parts, want)
	}
	if cap.text.String() != res.Answer {
		t.Fatalf("delivered text = %q, Answer = %q", cap.text.String(), res.Answer)
	}
	if stub.streamCalls != 0 || stub.invokeCalls != 0 {
		t.Fatal("the direct route started the agent's own stream or invoke")
	}
}

// TestDirectAnswerResetsPartialStreamBeforeFallback checks a stream that
// breaks after some deltas does not leave those deltas in the answer the
// consumer sees.
func TestDirectAnswerResetsPartialStreamBeforeFallback(t *testing.T) {
	model := newStreamCompletionModel(classifierJSON(intent.Direct), []string{"Hel", "lo"}, 1)
	a := stubAnswer(t, &fakeRetriever{}, &streamStub{}, &streamStub{}, func(o *AnswerOptions) {
		o.Model = model
		o.Classifier = intent.New(intent.ModeAdaptive, "en", intent.CompleteFunc(CompleteWith(model)))
	})

	cap := &streamCapture{}
	res, err := a.Run(context.Background(), nil, "hello", cap.hooks())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if cap.resets != 1 {
		t.Fatalf("resets = %d, want 1", cap.resets)
	}
	if cap.text.String() != res.Answer {
		t.Fatalf("delivered text = %q, Answer = %q", cap.text.String(), res.Answer)
	}
}

// TestFallbackPathsDeliverTheirAnswer checks the refusal and the extractive
// fallbacks stream their whole text, so no intent route leaves a blank live
// answer.
func TestFallbackPathsDeliverTheirAnswer(t *testing.T) {
	cases := []struct {
		name string
		ret  *fakeRetriever
		stub *streamStub
	}{
		{
			name: "no evidence",
			ret:  &fakeRetriever{},
			stub: &streamStub{invokeMsgs: []messages.Message{messages.AI("unused")}},
		},
		{
			name: "retrieval failed",
			ret:  &fakeRetriever{hits: makeHits(2), err: errors.New("index unavailable")},
			stub: &streamStub{invokeMsgs: []messages.Message{messages.AI("unused")}},
		},
		{
			name: "generation failed",
			ret:  &fakeRetriever{hits: makeHits(2)},
			stub: &streamStub{streamErr: errors.New("model unavailable")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := stubAnswer(t, tc.ret, tc.stub, tc.stub, func(o *AnswerOptions) {
				o.IntentMode = intent.ModeOff
				o.RetryStream = false
			})
			cap := &streamCapture{}
			res, err := a.Run(context.Background(), nil, "q", cap.hooks())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(cap.parts) == 0 {
				t.Fatal("the fallback delivered no delta")
			}
			if cap.text.String() != res.Answer {
				t.Fatalf("delivered text = %q, Answer = %q", cap.text.String(), res.Answer)
			}
		})
	}
}

func TestStreamWithRejectsNilModel(t *testing.T) {
	if StreamWith(nil) != nil {
		t.Fatal("StreamWith(nil) must be nil")
	}
}

func TestStreamWithRejectsEmptyStream(t *testing.T) {
	model := newStreamCompletionModel(classifierJSON(intent.Direct), nil, -1)
	if _, err := StreamWith(model)(context.Background(), "system", "user", StreamHooks{}); err == nil {
		t.Fatal("an empty stream must fail so the caller falls back to Invoke")
	}
}

func TestStreamWithResetsPartialTextOnFailure(t *testing.T) {
	model := newStreamCompletionModel(classifierJSON(intent.Direct), []string{"a", "b"}, 1)
	resets := 0
	_, err := StreamWith(model)(context.Background(), "system", "user", StreamHooks{
		OnDelta: func(string) {},
		OnReset: func() { resets++ },
	})
	if err == nil {
		t.Fatal("a broken stream must return an error")
	}
	if resets != 1 {
		t.Fatalf("resets = %d, want 1", resets)
	}
}
