package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
)

var stageBoom = errors.New("enginetest: injected generation fault")

func TestStrictGenerationFailureIsNotRerun(t *testing.T) {
	stub := &streamStub{
		streamErr:  stageBoom,
		invokeMsgs: []messages.Message{messages.AI("an answer that must not be used")},
	}
	opts := answerOptions(&fakeRetriever{hits: makeHits(2)})
	opts.RetryStream = false // strict
	a, err := newAnswerWith(opts, stub, stub)
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}
	res, err := a.Run(context.Background(), nil, "what is the retry policy?", StreamHooks{OnDelta: func(string) {}})
	if err != nil {
		t.Fatalf("Run: %v, want the extractive fallback", err)
	}
	if stub.invokeCalls != 0 {
		t.Errorf("Invoke was called %d times after a failed stream, want 0 under strict", stub.invokeCalls)
	}
	if got := res.Generation; got.Name != "generation" || got.Configured != "always" || got.Ran != "extractive" {
		t.Errorf("Generation = %+v, want generation/always/extractive", got)
	}
}

func TestLenientGenerationFailureRerunsOnce(t *testing.T) {
	stub := &streamStub{
		streamErr:  stageBoom,
		invokeMsgs: []messages.Message{messages.AI("the invoked answer")},
	}
	opts := answerOptions(&fakeRetriever{hits: makeHits(2)})
	opts.RetryStream = true // lenient
	a, err := newAnswerWith(opts, stub, stub)
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}
	res, err := a.Run(context.Background(), nil, "what is the retry policy?", StreamHooks{OnDelta: func(string) {}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stub.invokeCalls != 1 {
		t.Errorf("Invoke was called %d times after a failed stream, want exactly 1", stub.invokeCalls)
	}
	if res.Answer != "the invoked answer" {
		t.Errorf("Answer = %q, want the invoked answer", res.Answer)
	}
	if got := res.Generation; got.Ran != "model" {
		t.Errorf("Generation = %+v, want ran model after the Invoke retry", got)
	}
}

func TestGenerationRunValues(t *testing.T) {
	t.Run("model", func(t *testing.T) {
		stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
		a, err := newAnswerWith(answerOptions(&fakeRetriever{hits: makeHits(2)}), stub, nil)
		if err != nil {
			t.Fatalf("build the answer: %v", err)
		}
		res, err := a.Run(context.Background(), nil, "what is the retry policy?", StreamHooks{})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := res.Generation; got.Name != "generation" || got.Configured != "always" || got.Ran != "model" || got.Err != nil {
			t.Errorf("Generation = %+v, want generation/always/model with no error", got)
		}
	})

	t.Run("extractive", func(t *testing.T) {
		stub := &stubInvoker{err: stageBoom}
		a, err := newAnswerWith(answerOptions(&fakeRetriever{hits: makeHits(2)}), stub, nil)
		if err != nil {
			t.Fatalf("build the answer: %v", err)
		}
		res, err := a.Run(context.Background(), nil, "what is the retry policy?", StreamHooks{})
		if err != nil {
			t.Fatalf("Run: %v, want the extractive fallback", err)
		}
		if got := res.Generation; got.Name != "generation" || got.Configured != "always" || got.Ran != "extractive" {
			t.Errorf("Generation = %+v, want generation/always/extractive", got)
		}
		if !errors.Is(res.Generation.Err, stageBoom) {
			t.Errorf("Generation.Err = %v, want one that wraps the model's error", res.Generation.Err)
		}
	})
}
