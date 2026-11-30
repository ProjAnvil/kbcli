package enginetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	coretools "github.com/projanvil/langchain-golang/core/tools"
)

// The scripted model is the ChatModel a host hands the engine, so it carries
// every method of the interface.
var _ language.ChatModel = enginetest.NewModel()

// ask is the message list of one completion: a system prompt and a user text.
func ask(system, user string) []messages.Message {
	return []messages.Message{messages.System(system), messages.Human(user)}
}

// reply invokes m once and returns the content of its reply.
func reply(t *testing.T, m language.ChatModel, system, user string) string {
	t.Helper()
	out, err := m.Invoke(context.Background(), ask(system, user))
	if err != nil {
		t.Fatalf("Invoke(%q): %v", system, err)
	}
	return out.Content
}

// drained returns the contents of a model's stream, in order.
func drained(t *testing.T, m language.ChatModel, system, user string) []string {
	t.Helper()
	stream, err := m.Stream(context.Background(), ask(system, user))
	if err != nil {
		t.Fatalf("Stream(%q): %v", system, err)
	}
	defer stream.Close()
	var got []string
	for {
		chunk, ok, err := stream.Next(context.Background())
		if err != nil {
			t.Fatalf("Stream(%q).Next: %v", system, err)
		}
		if !ok {
			return got
		}
		got = append(got, chunk.Content)
	}
}

func TestModelScriptsBySystemPrompt(t *testing.T) {
	m := enginetest.NewModel().
		Default("the default reply").
		On("condense", enginetest.Script{Content: "a standalone question"}).
		On("translate", enginetest.Script{Content: "重试策略"}).
		On("condensed query", enginetest.Script{Content: "a later match must not answer"})
	cases := []struct {
		name   string
		system string
		want   string
	}{
		{"a script answers the prompt it is named by", "Porto condense gate:", "a standalone question"},
		{"each script answers its own prompt", "translate the query:", "重试策略"},
		// "the condensed query" holds "condense", so two scripts match; the
		// one registered first answers.
		{"the first matching script answers", "the condensed query:", "a standalone question"},
		{"a prompt no script names gets the default", "anything at all:", "the default reply"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reply(t, m, c.system, "a user text"); got != c.want {
				t.Fatalf("Invoke for %q answered %q, want %q", c.system, got, c.want)
			}
		})
	}

	t.Run("no default and no script is an empty reply", func(t *testing.T) {
		if got := reply(t, enginetest.NewModel(), "anything", "a user text"); got != "" {
			t.Fatalf("a model with neither default nor script answered %q, want an empty reply", got)
		}
	})
}

func TestModelStreamDeltas(t *testing.T) {
	t.Run("a script's deltas arrive in order", func(t *testing.T) {
		m := enginetest.NewModel().On("stream me", enginetest.Script{Stream: []string{"Hel", "lo ", "world"}})
		want := []string{"Hel", "lo ", "world"}
		if got := drained(t, m, "please stream me", "a user text"); !slices.Equal(got, want) {
			t.Fatalf("Stream delivered %q, want %q", got, want)
		}
		if calls := m.Calls(); len(calls) != 1 || !calls[0].Streamed {
			t.Fatalf("after Stream the calls are %+v, want one streamed call", calls)
		}
	})

	t.Run("a script's Content stays the reply to Invoke", func(t *testing.T) {
		m := enginetest.NewModel().On("both", enginetest.Script{Content: "whole", Stream: []string{"wh", "ole"}})
		if got := reply(t, m, "both", "a user text"); got != "whole" {
			t.Fatalf("Invoke answered %q, want the Content", got)
		}
	})

	t.Run("a call with no script streams the default", func(t *testing.T) {
		m := enginetest.NewModel().Default("the default reply")
		if got := drained(t, m, "anything at all", "a user text"); !slices.Equal(got, []string{"the default reply"}) {
			t.Fatalf("Stream delivered %q, want the default as one delta", got)
		}
	})

	t.Run("a nil Stream fails Stream and leaves Invoke alone", func(t *testing.T) {
		m := enginetest.NewModel().On("invoke only", enginetest.Script{Content: "by invoke"})
		if _, err := m.Stream(context.Background(), ask("invoke only", "a user text")); err == nil {
			t.Fatal("Stream succeeded for a script with no deltas, want a failure")
		}
		if got := reply(t, m, "invoke only", "a user text"); got != "by invoke" {
			t.Fatalf("Invoke answered %q after Stream failed, want the script's Content", got)
		}
	})

	t.Run("a stream can be stopped early", func(t *testing.T) {
		m := enginetest.NewModel().On("long", enginetest.Script{Stream: []string{"one", "two", "three"}})
		stream, err := m.Stream(context.Background(), ask("a long stream", "a user text"))
		if err != nil {
			t.Fatalf("Stream: %v", err)
		}
		if _, _, err := stream.Next(context.Background()); err != nil {
			t.Fatalf("first Next: %v", err)
		}
		if err := stream.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestModelRecordsCalls(t *testing.T) {
	m := enginetest.NewModel().Default("ok").
		On("streamed", enginetest.Script{Stream: []string{"a", "b"}})
	ctx := context.Background()

	if _, err := m.Invoke(ctx, ask("first system", "first user")); err != nil {
		t.Fatalf("first Invoke: %v", err)
	}
	stream, err := m.Stream(ctx, ask("second system", "second user"))
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if _, _, err := stream.Next(ctx); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := m.Invoke(ctx, []messages.Message{messages.Human("no system here")}); err != nil {
		t.Fatalf("third Invoke: %v", err)
	}

	want := []enginetest.Call{
		{System: "first system", User: "first user", Streamed: false},
		{System: "second system", User: "second user", Streamed: true},
		// A list with no system message leaves System empty.
		{System: "", User: "no system here", Streamed: false},
	}
	if got := m.Calls(); !slices.Equal(got, want) {
		t.Fatalf("Calls() = %+v, want %+v", got, want)
	}

	// The slice is the caller's: changing it changes no later answer.
	calls := m.Calls()
	calls[0].User = "changed"
	if got := m.Calls(); !slices.Equal(got, want) {
		t.Fatalf("after the caller changed its copy Calls() = %+v, want the calls as made: %+v", got, want)
	}
}

func TestModelScriptErrorFailsInvokeAndStream(t *testing.T) {
	boom := errors.New("the endpoint is down")
	m := enginetest.NewModel().On("fails", enginetest.Script{Err: boom, Content: "never sent", Stream: []string{"never", "sent"}})

	_, err := m.Invoke(context.Background(), ask("this fails", "a user text"))
	if !errors.Is(err, boom) {
		t.Fatalf("Invoke error = %v, want one that wraps the script's", err)
	}
	_, err = m.Stream(context.Background(), ask("this fails", "a user text"))
	if !errors.Is(err, boom) {
		t.Fatalf("Stream error = %v, want one that wraps the script's", err)
	}
	// The failing call is still a call the host made.
	if got := len(m.Calls()); got != 2 {
		t.Fatalf("the model recorded %d calls, want 2: the failed ones count", got)
	}
}

func TestModelBindToolsKeepsTheScript(t *testing.T) {
	// An agent binds its tools before each model call and talks to the model
	// that comes back, so the bound model must answer as the script says and
	// record on the same log.
	tool, err := coretools.NewSimple("kb_search", "search", func(context.Context, string) (coretools.Result, error) {
		return coretools.Result{}, errors.New("not called from here")
	})
	if err != nil {
		t.Fatalf("build a tool: %v", err)
	}
	m := enginetest.NewModel().Default("the default reply")
	bound, err := m.BindTools([]coretools.Tool{tool})
	if err != nil {
		t.Fatalf("BindTools: %v", err)
	}
	if got, err := bound.Invoke(context.Background(), ask("anything", "a user text")); err != nil || got.Content != "the default reply" {
		t.Fatalf("the bound model answered %q, %v, want the default and no error", got.Content, err)
	}
	if calls := m.Calls(); len(calls) != 1 || calls[0].User != "a user text" {
		t.Fatalf("after the bound model answered, Calls() = %+v, want the call on the model that was bound", calls)
	}
	if got := m.Capabilities(); !got.Streaming {
		t.Errorf("Capabilities().Streaming = false, want true: the model streams its scripts")
	}
}

// TestModelDrivesAnEngineAsk runs the public scripted model against the real
// engine: a host writes a test this way.
func TestModelDrivesAnEngineAsk(t *testing.T) {
	e, err := engine.Open(engine.Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "retry.md"), []byte("# Retry\n\nThe retry policy waits 200 milliseconds between two attempts.\n"), 0o600); err != nil {
		t.Fatalf("write the document: %v", err)
	}
	kb := engine.KB{ID: "docs", Root: root}
	if _, err := e.Index(context.Background(), kb, engine.IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}

	const answer = "The retry policy waits 200 milliseconds between two attempts [1]."
	m := enginetest.NewModel().
		Default(answer).
		On("Classify the user message", enginetest.Script{Content: `{"intent":"deep_rag","reason":"test"}`})
	out, err := e.Ask(context.Background(), engine.AskRequest{
		KBs:      []engine.KB{kb},
		Question: "what is the retry policy?",
		Model:    m,
		Policy:   engine.PolicyLenient,
	}, engine.Hooks{})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if out.Status != engine.StatusAnswered || out.Answer != answer {
		t.Errorf("Ask returned status %s with answer %q, want %s with the scripted answer", out.Status, out.Answer, engine.StatusAnswered)
	}
	if len(out.Hits) == 0 || out.Hits[0].Source != "retry.md" {
		t.Errorf("the first hit is %+v over %d hits, want retry.md first", out.Hits[0], len(out.Hits))
	}
	calls := m.Calls()
	if len(calls) != 2 {
		t.Fatalf("the model was called %d times, want 2: the classifier's call, then the answer", len(calls))
	}
	if !strings.Contains(calls[0].System, "Classify the user message") || !strings.Contains(calls[0].User, "what is the retry policy?") {
		t.Errorf("the first call is %+v, want the classification of the question", calls[0])
	}
	if !strings.HasPrefix(calls[1].System, "You are kbcli") || !strings.Contains(calls[1].User, "what is the retry policy?") {
		t.Errorf("the second call is {%q %q}, want kbcli's system prompt and the question", calls[1].System, calls[1].User)
	}
}
