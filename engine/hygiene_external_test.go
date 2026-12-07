package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
)

// exerciseHome runs every operation over one knowledge base, as a host would.
// It lives in the external test package so it can use the public scripted
// model without forming an import cycle with enginetest.
func exerciseHome(t *testing.T, home string) {
	t.Helper()
	exerciseHomeWithOptions(t, home, engine.Options{})
}

func exerciseHomeWithOptions(t *testing.T, home string, opts engine.Options) {
	t.Helper()
	t.Setenv("HOME", home)
	e, err := engine.Open(opts)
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

// A registered remote descriptor must not make the engine touch HOME. The
// descriptor is only used for an index header; the local embedder still runs
// these operations, so no request leaves the machine.
func TestHomeIsUntouchedWithRemoteDescriptor(t *testing.T) {
	home := t.TempDir()
	d := embed.Descriptor{
		Provider: embed.ProviderRemote, Ref: "bge-m3", Dim: 4, Domain: "v1",
		Provision: embed.ProvisionRemote,
		BaseURL:   "http://127.0.0.1:1", APIKey: "k", Dialect: "openai",
	}
	opts := engine.Options{
		RemoteEmbedders: map[string]embed.Descriptor{"bge-m3": d},
		CurrentEmbedder: d,
	}
	exerciseHomeWithOptions(t, home, opts)
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("the engine wrote %d entries into HOME: %v", len(entries), entries)
	}
}

// TestHomeIsUntouched checks the write half only. This case pre-populates the
// host config path with a poisoned file and asserts that a full run leaves its
// bytes and mtime unchanged and creates nothing beside it. The recursive
// static scan in hygiene_remote_test.go enforces the read half: no host-path
// resolution and no credential env reads under engine/*.
func TestPrepopulatedHomeIsUntouched(t *testing.T) {
	home := t.TempDir()
	hostDir := filepath.Join(home, ".kbcli")
	if err := os.MkdirAll(hostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(hostDir, "config.yaml")
	before := []byte("api_key: poison-key\nembed_base_url: http://poison.invalid\n")
	if err := os.WriteFile(marker, before, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}

	exerciseHome(t, home)

	after, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("the engine changed the pre-existing host config: %q", after)
	}
	afterInfo, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(info.ModTime()) {
		t.Fatal("the engine wrote to the pre-existing host config")
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("HOME holds %d entries, want only the pre-populated .kbcli", len(entries))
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
