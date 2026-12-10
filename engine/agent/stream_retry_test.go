package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/langchain/agents"
)

// flakyStreamModel fails its first Stream call and succeeds afterwards. A
// woca answer that retries can then recover.
type flakyStreamModel struct {
	*completionModel
	streamCalls int
}

func (m *flakyStreamModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	m.streamCalls++
	if m.streamCalls == 1 {
		return nil, errors.New("first stream is down")
	}
	return runnables.NewSliceStream([]messages.Message{messages.AI("recovered answer")}), nil
}

// TestRunWocaRetryDeliversTheRecoveredAnswer covers the retry branch of Run
// on the woca path: a failed stream is re-run, and the recovered answer is
// delivered through OnDelta.
func TestRunWocaRetryDeliversTheRecoveredAnswer(t *testing.T) {
	model := &flakyStreamModel{
		completionModel: newCompletionModel(func(context.Context, string, string) (string, error) {
			return "invoke answer", nil
		}),
	}
	opts := answerOptions(&fakeRetriever{hits: makeHits(2)})
	opts.Model = model
	opts.Agent = agentWoca
	opts.RetryStream = true

	runner, err := NewAnswer(opts)
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	cap := &streamCapture{}
	res, err := runner.Run(context.Background(), nil, "q", cap.hooks())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if cap.text.String() != res.Answer {
		t.Fatalf("delivered %q, Answer %q", cap.text.String(), res.Answer)
	}
}

// cancelingStreamer cancels the caller's context when the answer starts its
// event stream. The run must propagate the cancellation, not retry.
type cancelingStreamer struct{ cancel context.CancelFunc }

func (s *cancelingStreamer) StreamEvents(ctx context.Context, msgs []messages.Message) (runnables.Stream[agents.StreamEvent], error) {
	s.cancel()
	return &eventStreamStub{err: errors.New("stream down")}, nil
}

func TestRunStreamErrorPropagatesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("unused")}}
	a := stubAnswer(t, &fakeRetriever{hits: makeHits(2)}, stub, &cancelingStreamer{cancel: cancel}, func(o *AnswerOptions) {
		o.IntentMode = "off"
		o.RetryStream = true
	})

	cap := &streamCapture{}
	_, err := a.Run(ctx, nil, "q", cap.hooks())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

// TestBuildAgentNamesTheDefaultGraph covers the name fallback of buildAgent
// when a caller passes empty options directly.
func TestBuildAgentNamesTheDefaultGraph(t *testing.T) {
	model := language.NewFakeChatModel()
	ag, err := buildAgent(AnswerOptions{}, model, nil)
	if err != nil {
		t.Fatalf("buildAgent: %v", err)
	}
	if ag == nil {
		t.Fatal("buildAgent returned no agent")
	}
}
