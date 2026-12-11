package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/projanvil/langchain-golang/core/language"
)

func TestAppCloseIsSafeTwice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nSome evidence to index.\n")
	a, err := Open(testConfig(t), root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := a.Build(context.Background(), root, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	_, _, err = a.Ask(context.Background(), nil, "a question")
	var engineErr *engine.Error
	if !errors.As(err, &engineErr) || engineErr.Code != engine.CodeEngineClosed {
		t.Fatalf("Ask after Close = %v, want ENGINE_CLOSED", err)
	}
}

// Close must not return while a fire-and-forget session writer is still
// saving to HOME. Otherwise the caller tears down the temporary HOME while
// the writer is creating files in it, and cleanup fails with ENOTEMPTY.
func TestCloseWaitsForSessionBackgroundWriter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KBCLI_INDEX", "")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nSome evidence to index.\n")

	started := make(chan struct{})
	cancelled := make(chan struct{})
	var startOnce, cancelOnce sync.Once
	oldComplete := agent.CompleteWith
	agent.CompleteWith = func(language.ChatModel) retrieval.CompleteFunc {
		return func(ctx context.Context, _, _ string) (string, error) {
			startOnce.Do(func() { close(started) })
			<-ctx.Done()
			cancelOnce.Do(func() { close(cancelled) })
			return "", ctx.Err()
		}
	}
	t.Cleanup(func() { agent.CompleteWith = oldComplete })

	oldAsk := engineAsk
	engineAsk = func(context.Context, *engine.Engine, engine.AskRequest, engine.Hooks) (engine.Outcome, error) {
		return engine.Outcome{}, errors.New("stubbed answer")
	}
	t.Cleanup(func() { engineAsk = oldAsk })

	cfg := testConfig(t)
	cfg.TimeoutSeconds = 30
	a, err := Open(cfg, root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := a.Build(context.Background(), root, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}

	// The answer is stubbed, but Ask still starts the session writer before
	// it reaches the engine. Wait until that writer is inside the LLM call.
	if _, _, err := a.Ask(context.Background(), nil, "a question"); err == nil {
		t.Fatal("stubbed Ask succeeded")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("session background writer did not start")
	}

	closed := make(chan error, 1)
	go func() { closed <- a.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("Close returned before the session writer finished: %v", err)
	case <-cancelled:
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after cancelling the session writer")
	}
}

func TestAskNeverWrites(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# Retry\n\nRetries stop after three attempts.\n")
	a, err := Open(testConfig(t), root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer a.Close()
	if _, err := a.Build(context.Background(), root, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}
	path := a.IndexPath()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	// The answer is scripted, so the ask needs no network. Everything else is
	// the engine's real ask over the index on disk.
	old := engineAsk
	engineAsk = func(ctx context.Context, e *engine.Engine, req engine.AskRequest, hooks engine.Hooks) (engine.Outcome, error) {
		req.Model = enginetest.NewModel().Default("three retries")
		return e.Ask(ctx, req, hooks)
	}
	t.Cleanup(func() { engineAsk = old })

	answer, hits, err := a.Ask(context.Background(), nil, "How many retries?")
	if err != nil || answer != "three retries" || len(hits) == 0 {
		t.Fatalf("Ask = %q, %d hits, %v; want an answer with evidence", answer, len(hits), err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Ask rewrote the index file")
	}
	if !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatalf("Ask touched the index file: %v became %v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
}

// The host must pass exclude_hidden to the engine on both the build and the
// status path, so the recorded signature agrees with the settings screen.
func TestIndexOptionsCarriesExcludeHidden(t *testing.T) {
	cfg := config.Default()
	cfg.ExcludeHidden = true
	opts := indexOptions(cfg)
	if opts.Ingest == nil || !opts.Ingest.ExcludeHidden {
		t.Fatalf("indexOptions dropped exclude_hidden: %+v", opts.Ingest)
	}
	if got := statusRequest(cfg); got.Ingest == nil || !got.Ingest.ExcludeHidden {
		t.Fatalf("statusRequest dropped exclude_hidden: %+v", got.Ingest)
	}
}
