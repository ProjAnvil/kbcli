package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/messages"
)

func TestOnStageHookMayCallTheEngine(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	done := make(chan struct{})
	go func() {
		defer close(done)
		req := lenient(kb, "retry policy")
		req.OnStage = func(StageReport) {
			_ = e.Models()
			if _, err := e.Status(context.Background(), []KB{kb}, StatusRequest{}); err != nil {
				t.Errorf("Status from the OnStage hook: %v", err)
			}
		}
		if _, err := e.Search(context.Background(), req); err != nil {
			t.Errorf("Search with a re-entrant hook: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the OnStage hook deadlocked when it called back into the engine")
	}
}

func TestHooksAreNeverConcurrent(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	var mu sync.Mutex
	inside := false
	overlapped := false
	hook := func() {
		mu.Lock()
		if inside {
			overlapped = true
		}
		inside = true
		time.Sleep(time.Millisecond)
		inside = false
		mu.Unlock()
	}

	model := &askModel{rounds: []askRound{
		{text: "", toolCalls: []messages.ToolCall{askToolCall(ToolLS, ".")}, stream: []string{"let me "}},
		streamSay("done [1]", "done "),
	}}
	req := askRequest(kb, model)
	req.Options = QueryOptions{Agent: AgentReact, IntentMode: IntentOff}
	out, err := e.Ask(context.Background(), req, Hooks{
		OnStage:    func(StageReport) { hook() },
		OnEvidence: func([]Hit) { hook() },
		OnTool:     func(ToolEvent) { hook() },
		OnDelta:    func(string) { hook() },
		OnReset:    func() { hook() },
	})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if out.Answer == "" {
		t.Fatal("Ask returned no answer")
	}
	mu.Lock()
	defer mu.Unlock()
	if overlapped {
		t.Error("two hooks ran at once")
	}
}
