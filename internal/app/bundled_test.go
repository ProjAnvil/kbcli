package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
	"github.com/ProjAnvil/kbcli/internal/config"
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

func plantRerankerModel(t *testing.T, dir string) {
	t.Helper()
	files := []struct {
		name string
		size int64
	}{
		{"config.json", 794},
		{"model.safetensors", 90870598},
		{"tokenizer.json", 711396},
		{"tokenizer_config.json", 1330},
		{"vocab.txt", 231508},
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		file, err := os.Create(filepath.Join(dir, f.name))
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(f.size); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBundledCacheDirFindsCompleteArchive(t *testing.T) {
	root := t.TempDir()
	useBundledExecutable(t, root)
	leaf := filepath.Join(root, "model", "rembed", "intfloat--multilingual-e5-small")
	plantEmbedModel(t, leaf)
	want := filepath.Join(root, "model", "rembed")
	if got := bundledCacheDir(); got != want {
		t.Fatalf("bundledCacheDir() = %q, want %q", got, want)
	}
	a := &App{}
	opts := a.engineOptions()
	if opts.CacheDir != want {
		t.Fatalf("engineOptions().CacheDir = %q, want %q", opts.CacheDir, want)
	}
	if opts.ModelBundleRoot != root {
		t.Fatalf("engineOptions().ModelBundleRoot = %q, want %q", opts.ModelBundleRoot, root)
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

func TestBundledRerankerModelDirFindsCompleteArchive(t *testing.T) {
	root := t.TempDir()
	useBundledExecutable(t, root)
	dir := filepath.Join(root, "model", model.DefaultRef(model.Reranker))
	plantRerankerModel(t, dir)

	if got := bundledRerankerModelDir(model.DefaultRef(model.Reranker)); got != dir {
		t.Fatalf("bundledRerankerModelDir() = %q, want %q", got, dir)
	}
	cfg := testConfig(t)
	cfg.RerankEnabled = true
	cfg.RerankType = config.RerankAikit
	if got := rerankModelDir(cfg); got != dir {
		t.Fatalf("rerankModelDir() = %q, want %q", got, dir)
	}
	name, got := managedRerankModelFor(cfg)
	if name != model.DefaultRef(model.Reranker) || got != dir {
		t.Fatalf("managedRerankModelFor() = (%q, %q), want (%q, %q)", name, got, model.DefaultRef(model.Reranker), dir)
	}
	a := &App{cfg: cfg}
	if a.NeedsRerankModel() {
		t.Fatal("a complete bundled reranker must not need a download")
	}
	worked, err := a.EnsureRerankModel(t.Context(), nil)
	if err != nil || worked {
		t.Fatalf("EnsureRerankModel = %t, %v; want false, nil for a bundled model", worked, err)
	}
	statuses, err := a.ModelStatus(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 1 || statuses[0].Kind != "reranker" || statuses[0].State != "installed" {
		t.Fatalf("ModelStatus = %+v, want one installed reranker", statuses)
	}
	if size, ok := ModelDownloadBytes(cfg, "rerank_model"); ok {
		t.Fatalf("ModelDownloadBytes = %d, true; want false for a bundled model", size)
	}
}

func TestBundledRerankerModelDirRejectsIncompleteAndUnsafeRefs(t *testing.T) {
	root := t.TempDir()
	useBundledExecutable(t, root)
	dir := filepath.Join(root, "model", model.DefaultRef(model.Reranker))
	plantModelFiles(t, dir, "config.json")
	if got := bundledRerankerModelDir(model.DefaultRef(model.Reranker)); got != "" {
		t.Fatalf("incomplete archive = %q, want empty", got)
	}
	for _, ref := range []string{"/absolute/model", "../escape", "org/../name", "bad:name"} {
		if got := bundledRerankerModelDir(ref); got != "" {
			t.Errorf("bundledRerankerModelDir(%q) = %q, want empty", ref, got)
		}
	}
}
