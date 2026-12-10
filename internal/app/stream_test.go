package app

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
)

// plainRunner implements only agent.Answerer, so the App must deliver its
// answer as one delta when no streaming extension is available.
type plainRunner struct{ answer string }

func (r *plainRunner) Ask(ctx context.Context, history []agent.Turn, question string) (string, []index.Hit, error) {
	return r.answer, nil, nil
}

func TestAppAskStreamHookedDeliversWholeAnswerWithoutStreamSupport(t *testing.T) {
	a := &App{runner: &plainRunner{answer: "one shot answer"}}
	var got []string
	answer, _, err := a.AskStreamHooked(context.Background(), nil, "q", agent.StreamHooks{
		OnDelta: func(d string) { got = append(got, d) },
	})
	if err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	if answer != "one shot answer" || len(got) != 1 || got[0] != answer {
		t.Fatalf("answer = %q, deltas = %q, want the answer delivered as one delta", answer, got)
	}
}

func TestAppAskStreamHookedWithoutRunnerFails(t *testing.T) {
	a := &App{}
	if _, _, err := a.AskStreamHooked(context.Background(), nil, "q", agent.StreamHooks{}); err == nil {
		t.Fatal("AskStreamHooked without a runner must fail")
	}
}

// hookedRunner implements agent.HookedStreamAnswerer and delivers its answer
// as two deltas.
type hookedRunner struct {
	answer string
	got    agent.StreamHooks
}

func (r *hookedRunner) Ask(ctx context.Context, history []agent.Turn, question string) (string, []index.Hit, error) {
	return r.answer, nil, nil
}

func (r *hookedRunner) AskStream(ctx context.Context, history []agent.Turn, question string, onDelta func(string)) (string, []index.Hit, error) {
	return r.answer, nil, nil
}

func (r *hookedRunner) AskStreamHooked(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (string, []index.Hit, error) {
	r.got = hooks
	if hooks.OnDelta != nil {
		hooks.OnDelta("delta-1")
		hooks.OnDelta("delta-2")
	}
	return r.answer, nil, nil
}

// streamOnlyRunner implements agent.StreamAnswerer without the hooked
// extension.
type streamOnlyRunner struct{ answer string }

func (r *streamOnlyRunner) Ask(ctx context.Context, history []agent.Turn, question string) (string, []index.Hit, error) {
	return r.answer, nil, nil
}

func (r *streamOnlyRunner) AskStream(ctx context.Context, history []agent.Turn, question string, onDelta func(string)) (string, []index.Hit, error) {
	if onDelta != nil {
		onDelta(r.answer)
	}
	return r.answer, nil, nil
}

func TestAppAskStreamHookedUsesHookedExtension(t *testing.T) {
	r := &hookedRunner{answer: "delta-1delta-2"}
	a := &App{runner: r}
	var live strings.Builder
	answer, _, err := a.AskStreamHooked(context.Background(), nil, "q", agent.StreamHooks{
		OnDelta: func(d string) { live.WriteString(d) },
		OnReset: func() {},
	})
	if err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	if answer != "delta-1delta-2" || live.String() != answer {
		t.Fatalf("answer = %q, live = %q", answer, live.String())
	}
	if r.got.OnDelta == nil || r.got.OnReset == nil {
		t.Fatal("the hooks did not reach the hooked runner")
	}
}

func TestAppAskStreamHookedUsesStreamExtension(t *testing.T) {
	r := &streamOnlyRunner{answer: "stream answer"}
	a := &App{runner: r}
	var live strings.Builder
	answer, _, err := a.AskStreamHooked(context.Background(), nil, "q", agent.StreamHooks{
		OnDelta: func(d string) { live.WriteString(d) },
	})
	if err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	if answer != "stream answer" || live.String() != answer {
		t.Fatalf("answer = %q, live = %q", answer, live.String())
	}
}

func TestKBNamesDeduplicates(t *testing.T) {
	got := KBNames([]string{"/a/docs", "/b/docs", "/c/code"})
	want := []string{"docs", "docs-2", "code"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("KBNames = %q, want %q", got, want)
	}
}

// indexedDir builds one knowledge base under a throwaway HOME and returns its
// root and the config that resolves it.
func indexedDir(t *testing.T) (*config.Config, string) {
	t.Helper()
	t.Setenv("KBCLI_INDEX", "")
	dir := filepath.Join(t.TempDir(), "docs")
	writeFile(t, filepath.Join(dir, "README.md"), "# Retry\n\nThe retry policy waits 200 milliseconds.\n")
	a := openForBuild(t, dir)
	if _, err := a.Build(context.Background(), dir, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}
	return testConfig(t), dir
}

// TestAskManyWithHooksDeliversTheOutcome exercises the headless multi-KB path
// with streaming hooks attached. The engine decides whether the selected route
// streams; when it does, the deltas must reconstruct the final answer. The
// engine module owns the all-routes streaming contract, see
// engine/ask_stream_test.go. A published engine older than v0.8.2 does not
// stream this fallback route, so this host-level test accepts that case too.
func TestAskManyWithHooksDeliversTheOutcome(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	cfg, dir := indexedDir(t)

	var live strings.Builder
	var delivered int
	out, err := AskManyWithHooks(context.Background(), cfg, []string{dir}, "what is the retry policy?", engine.Hooks{
		OnDelta: func(d string) { delivered++; live.WriteString(d) },
		OnReset: func() { live.Reset(); delivered = 0 },
	})
	if err != nil {
		t.Fatalf("AskManyWithHooks: %v", err)
	}
	if out.Answer == "" {
		t.Fatal("AskManyWithHooks returned an empty answer")
	}
	if delivered == 0 {
		return // an older engine does not stream this fallback route
	}
	if live.String() != out.Answer {
		t.Fatalf("live = %q, Answer = %q", live.String(), out.Answer)
	}
}

func TestAskManyUsesTheNonStreamingPath(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	cfg, dir := indexedDir(t)

	out, err := AskMany(context.Background(), cfg, []string{dir}, "what is the retry policy?")
	if err != nil {
		t.Fatalf("AskMany: %v", err)
	}
	if out.Answer == "" {
		t.Fatal("AskMany returned an empty answer")
	}
}

func TestAskManyWithHooksWithoutIndexFails(t *testing.T) {
	cfg := testConfig(t)
	if _, err := AskManyWithHooks(context.Background(), cfg, []string{t.TempDir()}, "q", engine.Hooks{}); err == nil {
		t.Fatal("AskManyWithHooks accepted a directory without an index")
	}
}
