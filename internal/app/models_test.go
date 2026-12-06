package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/tui"
)

func proConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := testConfig(t)
	cfg.Profile = config.ProfilePro
	cfg.ApplyProfile()
	return cfg
}

func plantEmbedModel(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{
		"config.json", "tokenizer_config.json", "sentencepiece.bpe.model",
		filepath.Join("1_Pooling", "config.json"), "modules.json", "model.safetensors",
	} {
		content := "{}"
		switch name {
		case "config.json":
			content = `{"model_type":"xlm-roberta"}`
		case "tokenizer_config.json":
			content = `{"tokenizer_class":"XLMRobertaTokenizer"}`
		}
		writeFile(t, filepath.Join(dir, name), content)
	}
}

func TestEngineOptionsUseTheModelDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useBundledExecutable(t, t.TempDir())
	root := ModelRoot()
	want := filepath.Join(root, "rembed")
	if root != filepath.Join(os.Getenv("HOME"), ".kbcli", "model") {
		t.Fatalf("ModelRoot() = %q, want ~/.kbcli/model", root)
	}
	if got := EmbedCacheDir(); got != want {
		t.Fatalf("EmbedCacheDir() = %q, want %q", got, want)
	}
	a := &App{}
	opts := a.engineOptions()
	if opts.CacheDir != want || !opts.AllowDownload || opts.ModelFetch == nil || opts.Workers != 0 {
		t.Fatalf("engineOptions() = %+v, want %q, downloads allowed and a host fetcher", opts, want)
	}
}

func TestBundledCacheDirBesideTheExecutable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	exe := t.TempDir()
	useBundledExecutable(t, exe)
	leaf := filepath.Join(exe, "model", "rembed", "intfloat--multilingual-e5-small")
	plantEmbedModel(t, leaf)
	want := filepath.Join(exe, "model", "rembed")
	if got := EmbedCacheDir(); got != want {
		t.Fatalf("EmbedCacheDir() = %q, want the complete bundle %q", got, want)
	}
	if got := (&App{}).engineOptions().CacheDir; got != want {
		t.Fatalf("engineOptions().CacheDir = %q, want the complete bundle %q", got, want)
	}
}

func TestNeedsEmbedModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useBundledExecutable(t, t.TempDir())
	if NeedsEmbedModel(testConfig(t)) {
		t.Fatal("the lite profile needs no downloaded model")
	}
	cfg := proConfig(t)
	if !NeedsEmbedModel(cfg) {
		t.Fatal("the pro profile with no model must need one")
	}
	plantEmbedModel(t, filepath.Join(EmbedCacheDir(), "intfloat--multilingual-e5-small"))
	if NeedsEmbedModel(cfg) {
		t.Fatal("a complete model must not be needed again")
	}
}

func TestEnsureEmbedModelDownloads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useBundledExecutable(t, t.TempDir())
	cfg := proConfig(t)
	wantDir := filepath.Join(EmbedCacheDir(), "intfloat--multilingual-e5-small")
	var fetchedID, fetchedDir string
	oldFetch := FetchEmbedModel
	FetchEmbedModel = func(_ context.Context, spec model.Spec, _ func(model.Progress)) error {
		fetchedID, fetchedDir = spec.Ref, spec.Dir
		plantEmbedModel(t, spec.Dir)
		return nil
	}
	t.Cleanup(func() { FetchEmbedModel = oldFetch })
	oldEnsure := ensureEngineModel
	ensureEngineModel = func(ctx context.Context, opts engine.Options, profile engine.Profile, idx engine.IndexOptions, progress func(engine.ModelProgress)) (engine.ModelInfo, error) {
		if err := opts.ModelFetch(ctx, model.Spec{Kind: model.Embedder, Ref: embed.DefaultRembedRef, Dir: wantDir}, progress); err != nil {
			return engine.ModelInfo{}, err
		}
		return engine.ModelInfo{Provider: embed.ProviderRembed, Model: embed.DefaultRembedRef}, nil
	}
	t.Cleanup(func() { ensureEngineModel = oldEnsure })

	a := &App{cfg: cfg}
	worked, err := a.EnsureEmbedModel(context.Background(), nil)
	if err != nil || !worked {
		t.Fatalf("EnsureEmbedModel = %t, %v, want true, nil", worked, err)
	}
	if fetchedID != embed.DefaultRembedRef || fetchedDir != wantDir {
		t.Fatalf("fetch = (%q, %q), want (%q, %q)", fetchedID, fetchedDir, embed.DefaultRembedRef, wantDir)
	}
	if _, err := os.Stat(filepath.Join(wantDir, "model.safetensors")); err != nil {
		t.Fatalf("the model did not land under ~/.kbcli/model: %v", err)
	}
	if a.NeedsEmbedModel() {
		t.Fatal("the model is still missing after provisioning")
	}
}

func TestTUIBootProvisionsBothModels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useBundledExecutable(t, t.TempDir())
	cfg := testConfig(t)
	cfg.Profile = config.ProfileCustom
	cfg.Embedder = config.ProviderRembed
	cfg.RerankEnabled = true
	cfg.RerankType = config.RerankAikit
	var order []string
	oldRun := runTUI
	runTUI = func(opts tui.Options) error {
		if opts.EnsureModel == nil {
			t.Fatal("the boot screen has no model provisioning callback")
		}
		return opts.EnsureModel(func(tui.ModelProgress) {})
	}
	t.Cleanup(func() { runTUI = oldRun })
	oldEnsureEmbed := ensureEngineModel
	ensureEngineModel = func(context.Context, engine.Options, engine.Profile, engine.IndexOptions, func(engine.ModelProgress)) (engine.ModelInfo, error) {
		order = append(order, "embed")
		return engine.ModelInfo{}, nil
	}
	t.Cleanup(func() { ensureEngineModel = oldEnsureEmbed })
	oldEnsureRerank := ensureRerankModel
	ensureRerankModel = func(context.Context, string, string, func(model.Progress)) (bool, error) {
		order = append(order, "rerank")
		return true, nil
	}
	t.Cleanup(func() { ensureRerankModel = oldEnsureRerank })

	a := &App{cfg: cfg}
	if err := a.TUI(); err != nil {
		t.Fatalf("TUI: %v", err)
	}
	if !reflect.DeepEqual(order, []string{"embed", "rerank"}) {
		t.Fatalf("provisioning order = %v, want embed then rerank", order)
	}
}
