package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/projanvil/langchain-golang/core/messages"
)

// intentAnswer is an adaptive answer whose classifier's model routes to
// choice and whose direct answer is completeText.
func intentAnswer(t *testing.T, choice string, completeText string) (*answer, *fakeRetriever, *stubInvoker) {
	t.Helper()
	answer := `{"intent":"` + choice + `","reason":"test reason"}`
	completion := func(ctx context.Context, system, user string) (string, error) {
		if strings.Contains(system, "Classify the user message") {
			return answer, nil
		}
		return completeText, nil
	}
	// One model serves the classification and the direct answer, as the one
	// completion function did.
	model := newCompletionModel(completion)
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) {
		o.Sink = newSink()
		o.Model = model
		o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(CompleteWith(model)))
	})
	return a, ret, stub
}

func TestAskDirectSkipsRetrieval(t *testing.T) {
	r, ret, stub := intentAnswer(t, intent.Direct, "Hello there")
	res, err := r.Run(context.Background(), nil, "hello", StreamHooks{})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	answer, hits := res.Answer, res.Hits
	if answer != "Hello there" {
		t.Fatalf("direct answer = %q", answer)
	}
	if len(hits) != 0 || len(r.opts.Sink.Get()) != 0 {
		t.Fatal("direct route must publish empty evidence")
	}
	if ret.withHistoryCalls != 0 || ret.quickCalls != 0 || ret.searchCalls != 0 {
		t.Fatal("direct route must not call the retriever")
	}
	if stub.got != nil {
		t.Fatal("direct route must not invoke the RAG agent")
	}
	if got := res.Meta; got.Intent != intent.Direct || got.IntentEngine != intent.EngineLLM {
		t.Fatalf("meta = %+v", got)
	}
}

func TestAskQuickUsesVerbatimSearch(t *testing.T) {
	r, ret, stub := intentAnswer(t, intent.QuickRAG, "unused")
	res, err := r.Run(context.Background(), nil, "simple fact", StreamHooks{})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	answer, hits := res.Answer, res.Hits
	if answer != "grounded [1]" || len(hits) != 2 {
		t.Fatalf("answer/hits = %q/%d", answer, len(hits))
	}
	if ret.quickCalls != 1 || ret.withHistoryCalls != 0 {
		t.Fatalf("quick route calls: quick=%d history=%d", ret.quickCalls, ret.withHistoryCalls)
	}
	if stub.got == nil {
		t.Fatal("quick route must still invoke the agent")
	}
}

func TestAskDeepUsesFullPipeline(t *testing.T) {
	r, ret, _ := intentAnswer(t, intent.DeepRAG, "unused")
	if _, err := r.Run(context.Background(), nil, "compare architectures", StreamHooks{}); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if ret.withHistoryCalls != 1 || ret.quickCalls != 0 {
		t.Fatalf("deep route calls: history=%d quick=%d", ret.withHistoryCalls, ret.quickCalls)
	}
}

func TestAnswerReportsTheIntentRun(t *testing.T) {
	r, _, _ := intentAnswer(t, intent.QuickRAG, "unused")
	res, err := r.Run(context.Background(), nil, "simple fact", StreamHooks{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := res.Intent; got.Name != "intent" || got.Configured != "adaptive" || got.Ran != "llm" {
		t.Errorf("Intent = %+v, want intent/adaptive/llm", got)
	}
}

func TestDeepRAGAnswerIsPinnedWithoutAClassifier(t *testing.T) {
	model := newCompletionModel(func(context.Context, string, string) (string, error) {
		t.Error("the pinned deep RAG mode called complete")
		return "", nil
	})
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) {
		o.Model = model
		o.IntentMode = intent.ModeDeepRAG
		o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(CompleteWith(model)))
	})
	res, err := a.Run(context.Background(), nil, "compare the two architectures", StreamHooks{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := res.Intent; got.Name != "intent" || got.Configured != "deep_rag" || got.Ran != "deep_rag" {
		t.Errorf("Intent = %+v, want intent/deep_rag/deep_rag", got)
	}
	if ret.withHistoryCalls != 1 || ret.quickCalls != 0 {
		t.Fatalf("deep route calls: history=%d quick=%d, want 1 and 0", ret.withHistoryCalls, ret.quickCalls)
	}
	if got := res.Meta; got.Intent != intent.DeepRAG || got.IntentEngine != intent.EngineDeepRAG || got.IntentReason != "pinned" {
		t.Errorf("Meta = %+v, want the pinned deep RAG decision", got)
	}
}

func TestAskDirectFallsBackWhenClassifierOffline(t *testing.T) {
	offline := func(ctx context.Context, system, user string) (string, error) {
		return "", context.DeadlineExceeded
	}
	// One offline model serves the classification and the direct answer.
	model := newCompletionModel(offline)
	r := stubAnswer(t, &fakeRetriever{}, &stubInvoker{}, nil, func(o *AnswerOptions) {
		o.Model = model
		o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(offline))
	})
	res, err := r.Run(context.Background(), nil, "hello", StreamHooks{})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	answer, hits := res.Answer, res.Hits
	if answer == "" || len(hits) != 0 {
		t.Fatalf("offline direct answer/hits = %q/%d", answer, len(hits))
	}
	if got := res.Meta; got.IntentEngine != intent.EngineRule || !strings.HasPrefix(got.IntentReason, "llm_unavailable:") {
		t.Fatalf("meta = %+v", got)
	}
}
