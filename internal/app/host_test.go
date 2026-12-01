package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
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
