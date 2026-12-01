package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func useBundledExecutable(t *testing.T, root string) {
	t.Helper()
	orig := executableDir
	executableDir = func() string { return root }
	t.Cleanup(func() { executableDir = orig })
}

func plantModelFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBundledCacheDirFindsCompleteArchive(t *testing.T) {
	root := t.TempDir()
	useBundledExecutable(t, root)
	leaf := filepath.Join(root, "model", "rembed", "intfloat--multilingual-e5-small")
	plantModelFiles(t, leaf, "config.json", "model.safetensors")
	want := filepath.Join(root, "model", "rembed")
	if got := bundledCacheDir(); got != want {
		t.Fatalf("bundledCacheDir() = %q, want %q", got, want)
	}
	a := &App{}
	opts := a.engineOptions()
	if opts.CacheDir != want {
		t.Fatalf("engineOptions().CacheDir = %q, want %q", opts.CacheDir, want)
	}
	if !opts.AllowDownload {
		t.Fatal("the host must allow the lazy first pro download when no bundle is guaranteed")
	}
}

func TestBundledCacheDirRejectsIncompleteAndUnsafeRefs(t *testing.T) {
	root := t.TempDir()
	useBundledExecutable(t, root)
	if got := bundledCacheDir(); got != "" {
		t.Fatalf("empty archive = %q, want empty", got)
	}
	dir := filepath.Join(root, "model", "rembed", "intfloat--multilingual-e5-small")
	plantModelFiles(t, dir, "config.json")
	if got := bundledCacheDir(); got != "" {
		t.Fatalf("config-only archive = %q, want empty", got)
	}
	for _, ref := range []string{"/absolute/model", "../escape/model", "no-slash", "org/../name"} {
		if got := bundledModelLeaf(ref); got != "" {
			t.Errorf("bundledModelLeaf(%q) = %q, want empty", ref, got)
		}
	}
	if got := bundledModelLeaf(embed.DefaultRembedRef); got != "intfloat--multilingual-e5-small" {
		t.Errorf("bundledModelLeaf(default) = %q", got)
	}
}
