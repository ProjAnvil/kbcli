package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/projanvil/langchain-golang/core/messages"
	graphtypes "github.com/projanvil/langchain-golang/langgraph/types"
)

// TestStreamStateHooks pins every branch of the tracker that makes OnDelta
// the one delivery channel of the answer text.
func TestStreamStateHooks(t *testing.T) {
	t.Run("empty delta is ignored", func(t *testing.T) {
		called := 0
		s := &streamState{inner: StreamHooks{OnDelta: func(string) { called++ }}}
		s.hooks().OnDelta("")
		if called != 0 || s.delivered || s.text.Len() != 0 {
			t.Fatalf("empty delta reached the consumer: called=%d delivered=%t text=%q", called, s.delivered, s.text.String())
		}
	})

	t.Run("delta and reset update the state", func(t *testing.T) {
		var got []string
		resets := 0
		s := &streamState{inner: StreamHooks{
			OnDelta: func(d string) { got = append(got, d) },
			OnReset: func() { resets++ },
		}}
		h := s.hooks()
		h.OnDelta("one ")
		h.OnDelta("two")
		h.OnReset()
		h.OnDelta("final")
		if len(got) != 3 || got[2] != "final" || resets != 1 {
			t.Fatalf("got = %q, resets = %d", got, resets)
		}
		if s.text.String() != "final" || !s.delivered {
			t.Fatalf("text = %q, delivered = %t", s.text.String(), s.delivered)
		}
	})

	t.Run("reset without a consumer is safe", func(t *testing.T) {
		s := &streamState{delivered: true}
		s.text.WriteString("preamble")
		s.hooks().OnReset()
		if s.delivered || s.text.Len() != 0 {
			t.Fatal("a reset without OnReset must still clear the state")
		}
	})
}

func TestStreamStateResetDropsDeliveredText(t *testing.T) {
	resets := 0
	s := &streamState{
		inner:     StreamHooks{OnReset: func() { resets++ }},
		delivered: true,
	}
	s.text.WriteString("preamble")
	s.reset()
	if resets != 1 || s.delivered || s.text.Len() != 0 {
		t.Fatalf("resets=%d delivered=%t text=%q", resets, s.delivered, s.text.String())
	}
	// A second reset is a no-op: nothing is left to drop.
	s.reset()
	if resets != 1 {
		t.Fatalf("resets = %d after a second no-op reset, want 1", resets)
	}
}

func TestStreamStateEmitAndStreaming(t *testing.T) {
	s := &streamState{}
	if s.streaming() {
		t.Fatal("an empty StreamHooks must not request a stream")
	}
	s.emit("ignored") // no OnDelta: no-op
	if s.delivered {
		t.Fatal("emit without OnDelta must not mark text delivered")
	}

	var got []string
	s.inner = StreamHooks{OnDelta: func(d string) { got = append(got, d) }}
	s.emit("")
	s.emit("answer")
	if !s.streaming() || len(got) != 1 || got[0] != "answer" || s.text.String() != "answer" {
		t.Fatalf("streaming=%t got=%q text=%q", s.streaming(), got, s.text.String())
	}
}

func TestStreamStateReconcile(t *testing.T) {
	t.Run("no stream is a no-op", func(t *testing.T) {
		s := &streamState{}
		s.text.WriteString("stale")
		s.reconcile("final")
		if s.text.String() != "stale" {
			t.Fatal("reconcile changed the text of a non-streamed answer")
		}
	})

	t.Run("matching text is a no-op", func(t *testing.T) {
		resets := 0
		s := &streamState{inner: StreamHooks{OnReset: func() { resets++ }}, delivered: true}
		s.text.WriteString("final")
		s.reconcile("final")
		if resets != 0 || s.text.String() != "final" {
			t.Fatalf("resets=%d text=%q", resets, s.text.String())
		}
	})

	t.Run("different text is replaced", func(t *testing.T) {
		var got []string
		resets := 0
		s := &streamState{inner: StreamHooks{
			OnDelta: func(d string) { got = append(got, d) },
			OnReset: func() { resets++ },
		}, delivered: true}
		s.text.WriteString("stale")
		s.reconcile("final")
		if resets != 1 || len(got) != 1 || got[0] != "final" || s.text.String() != "final" {
			t.Fatalf("resets=%d got=%q text=%q", resets, got, s.text.String())
		}
	})
}

// TestDirectAnswerBranches covers the non-model and Chinese paths of the
// direct route, which must stream their text like the model path does.
func TestDirectAnswerBranches(t *testing.T) {
	t.Run("no model delivers the fallback greeting", func(t *testing.T) {
		a := stubAnswer(t, &fakeRetriever{}, &stubInvoker{}, nil, func(o *AnswerOptions) {
			o.Model = nil
			o.IntentMode = "adaptive"
			o.Classifier = intent.New("adaptive", "en", nil)
		})
		cap := &streamCapture{}
		res, err := a.Run(context.Background(), nil, "hello", cap.hooks())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(cap.parts) != 1 || cap.text.String() != res.Answer {
			t.Fatalf("answer = %q, deltas = %q", res.Answer, cap.parts)
		}
	})

	t.Run("Chinese fallback is delivered", func(t *testing.T) {
		model := newCompletionModel(func(ctx context.Context, system, user string) (string, error) {
			if strings.Contains(system, "Classify the user message") {
				return `{"intent":"direct","reason":"test"}`, nil
			}
			return "", context.DeadlineExceeded
		})
		a := stubAnswer(t, &fakeRetriever{}, &stubInvoker{}, nil, func(o *AnswerOptions) {
			o.Model = model
			o.Lang = "zh"
			o.Classifier = intent.New("adaptive", "zh", intent.CompleteFunc(CompleteWith(model)))
		})
		cap := &streamCapture{}
		res, err := a.Run(context.Background(), nil, "你好", cap.hooks())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(cap.parts) != 1 || cap.text.String() != res.Answer {
			t.Fatalf("answer = %q, deltas = %q", res.Answer, cap.parts)
		}
	})
}

// TestRunLimitReachedAndNoEvidenceZh covers two branches of run that deliver
// their answer through the stream.
func TestRunLimitReachedAndNoEvidenceZh(t *testing.T) {
	t.Run("graph recursion is reported", func(t *testing.T) {
		stub := &stubInvoker{err: &graphtypes.GraphRecursionError{Limit: 3}}
		a := stubAnswer(t, &fakeRetriever{hits: makeHits(2)}, stub, nil, func(o *AnswerOptions) {
			o.IntentMode = intent.ModeOff
		})
		cap := &streamCapture{}
		res, err := a.Run(context.Background(), nil, "q", cap.hooks())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if !res.LimitReached {
			t.Fatal("LimitReached must be true for a graph recursion error")
		}
		if cap.text.String() != res.Answer {
			t.Fatalf("delivered %q, Answer %q", cap.text.String(), res.Answer)
		}
	})

	t.Run("Chinese refusal is streamed", func(t *testing.T) {
		a := stubAnswer(t, &fakeRetriever{}, &stubInvoker{msgs: []messages.Message{messages.AI("unused")}}, nil, func(o *AnswerOptions) {
			o.IntentMode = intent.ModeOff
			o.Lang = "zh"
		})
		cap := &streamCapture{}
		res, err := a.Run(context.Background(), nil, "这个策略是什么", cap.hooks())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(cap.parts) != 1 || cap.text.String() != res.Answer {
			t.Fatalf("answer = %q, deltas = %q", res.Answer, cap.parts)
		}
	})
}

// TestStreamWithSkipsEmptyChunks covers the usage-only chunk that carries no
// text.
func TestStreamWithSkipsEmptyChunks(t *testing.T) {
	model := newStreamCompletionModel(classifierJSON(intent.Direct), []string{"a", "", "b"}, -1)
	var got []string
	text, err := StreamWith(model)(context.Background(), "system", "user", StreamHooks{
		OnDelta: func(d string) { got = append(got, d) },
	})
	if err != nil {
		t.Fatalf("StreamWith: %v", err)
	}
	if text != "ab" || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("text = %q, deltas = %q", text, got)
	}
}
