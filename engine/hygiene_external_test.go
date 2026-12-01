package engine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
)

// exerciseHome runs every operation over one knowledge base, as a host would.
// It lives in the external test package so it can use the public scripted
// model without forming an import cycle with enginetest.
func exerciseHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	e, err := engine.Open(engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n\nSome evidence about retries.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kb := engine.KB{ID: "docs", Root: root}
	model := enginetest.NewModel().Default("an answer")
	ctx := context.Background()
	if _, err := e.Index(ctx, kb, engine.IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if _, err := e.Status(ctx, []engine.KB{kb}, engine.StatusRequest{}); err != nil {
		t.Fatalf("Status: %v", err)
	}
	if _, err := e.Search(ctx, engine.SearchRequest{KBs: []engine.KB{kb}, Query: "retries", Profile: engine.ProfileLite}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if _, err := e.Ask(ctx, engine.AskRequest{KBs: []engine.KB{kb}, Question: "retries", Model: model, Profile: engine.ProfileLite}, engine.Hooks{}); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if _, err := e.Update(ctx, kb, "", "v2", nil); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

func TestHomeIsUntouched(t *testing.T) {
	home := t.TempDir()
	exerciseHome(t, home)
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the engine wrote %d entries into HOME: %v", len(entries), entries)
	}
}

func TestEnvironmentIsUnchanged(t *testing.T) {
	// HOME is set by the test fixture, not by the engine: snapshot after it.
	home := t.TempDir()
	t.Setenv("HOME", home)
	before := os.Environ()
	exerciseHome(t, home)
	after := os.Environ()
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		var changed []string
		for i := 0; i < len(before) || i < len(after); i++ {
			var b, a string
			if i < len(before) {
				b = before[i]
			}
			if i < len(after) {
				a = after[i]
			}
			if b != a {
				changed = append(changed, fmt.Sprintf("before %q after %q", b, a))
			}
		}
		t.Fatalf("the engine changed the environment: %v", changed)
	}
}
