package engine

import (
	"context"
	"runtime"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func TestEmbedderIsLoadedOnce(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	rootA := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	rootB := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	for _, root := range []string{rootA, rootB} {
		if _, err := e.Index(context.Background(), KB{ID: "kb", Root: root}, IndexOptions{}, nil); err != nil {
			t.Fatalf("Index: %v", err)
		}
	}
	if got := loader.count(); got != 1 {
		t.Fatalf("two knowledge bases on one profile loaded %d embedders, want 1", got)
	}
	if got := len(e.Models()); got != 1 {
		t.Fatalf("Models has %d entries, want 1", got)
	}
}

func TestCloseClosesModels(t *testing.T) {
	local, neural := newTrackedEmbedder(), newTrackedEmbedder()
	stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.provider == embed.ProviderRembed {
			return &testEmbedder{version: embed.DomainVersion(call.provider, call.model), trackedEmbedder: neural}, nil
		}
		return local, nil
	})
	e := mustOpen(t, Options{})
	rootA := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	rootB := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	if _, err := e.Index(context.Background(), KB{ID: "a", Root: rootA}, IndexOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Index(context.Background(), KB{ID: "b", Root: rootB}, IndexOptions{Profile: ProfilePro}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if local.closes != 1 || neural.closes != 1 {
		t.Fatalf("Close called local %d times and neural %d times, want once each", local.closes, neural.closes)
	}
}

func TestWorkersCapReachesTheLoader(t *testing.T) {
	for _, tt := range []struct {
		name    string
		opts    Options
		workers int
	}{
		{"explicit", Options{Workers: 3}, 3},
		{"default", Options{}, runtime.GOMAXPROCS(0)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loader := stubLoader(t, nil)
			e := mustOpen(t, tt.opts)
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
			if _, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{}, nil); err != nil {
				t.Fatal(err)
			}
			if got := loader.call(t, 0).opts.Workers; got != tt.workers {
				t.Fatalf("the loader received Workers %d, want %d", got, tt.workers)
			}
		})
	}
}
