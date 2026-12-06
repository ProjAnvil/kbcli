package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

func writeRerankFixture(t *testing.T, dir string) {
	t.Helper()
	for _, f := range []struct {
		name string
		size int64
	}{
		{"config.json", 794},
		{"model.safetensors", 90870598},
		{"tokenizer.json", 711396},
		{"tokenizer_config.json", 1330},
		{"vocab.txt", 231508},
	} {
		p := filepath.Join(dir, f.name)
		file, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(f.size); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		_ = file.Close()
	}
}

func TestModelSpecsLite(t *testing.T) {
	opts := Options{CacheDir: "/models"}
	got := opts.ModelSpecs(IndexOptions{Profile: ProfileLite}, QueryOptions{})
	if len(got) != 0 {
		t.Fatalf("lite specs = %+v, want none", got)
	}
}

func TestModelSpecsPro(t *testing.T) {
	opts := Options{CacheDir: "/models"}
	got := opts.ModelSpecs(IndexOptions{Profile: ProfilePro}, QueryOptions{})
	if len(got) != 1 {
		t.Fatalf("pro specs = %+v, want one", got)
	}
	if got[0].Kind != model.Embedder || got[0].Ref != embed.DefaultRembedRef ||
		got[0].Dir != "/models/intfloat--multilingual-e5-small" {
		t.Fatalf("embedder spec = %+v", got[0])
	}
}

func TestModelSpecsAikitReranker(t *testing.T) {
	opts := Options{CacheDir: "/models"}
	q := QueryOptions{RerankEnabled: true, RerankType: "aikit"}
	got := opts.ModelSpecs(IndexOptions{Profile: ProfilePro}, q)
	if len(got) != 2 {
		t.Fatalf("specs = %+v, want two", got)
	}
	if got[1].Kind != model.Reranker || got[1].Ref != model.DefaultRef(model.Reranker) || got[1].Dir != "" {
		t.Fatalf("reranker spec = %+v", got[1])
	}
}

func TestModelSpecsExplicitRerankDirExcluded(t *testing.T) {
	opts := Options{CacheDir: "/models"}
	q := QueryOptions{RerankEnabled: true, RerankType: "aikit", RerankModelDir: "/models/custom"}
	got := opts.ModelSpecs(IndexOptions{Profile: ProfilePro}, q)
	if len(got) != 1 || got[0].Kind != model.Embedder {
		t.Fatalf("specs = %+v, want the embedder only", got)
	}
}

func TestModelSpecsOrder(t *testing.T) {
	opts := Options{CacheDir: "/models"}
	got := opts.ModelSpecs(IndexOptions{Profile: ProfilePro}, QueryOptions{RerankEnabled: true, RerankType: "aikit"})
	if len(got) != 2 || got[0].Kind != model.Embedder || got[1].Kind != model.Reranker {
		t.Fatalf("spec order = %+v", got)
	}
}

func TestEnsureModelsRefusesWithoutAllowDownload(t *testing.T) {
	specs := []model.Spec{{Kind: model.Embedder, Ref: "x", Dir: t.TempDir()}}
	_, err := EnsureModels(context.Background(), Options{}, specs, nil)
	var ee *Error
	if !errors.As(err, &ee) || ee.Code != CodeProfileUnsupported {
		t.Fatalf("EnsureModels error = %v, want PROFILE_UNSUPPORTED", err)
	}
}

func TestEnsureModelsUsesBuiltInFetch(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "model", model.DefaultRef(model.Reranker))
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "rerank")
	spec := model.Spec{Kind: model.Reranker, Ref: model.DefaultRef(model.Reranker), Dir: dir, BundleRoot: root}
	writeRerankFixture(t, src)
	var reports []model.Progress
	statuses, err := EnsureModels(context.Background(), Options{AllowDownload: true}, []model.Spec{spec}, func(p model.Progress) {
		reports = append(reports, p)
	})
	if err != nil {
		t.Fatalf("EnsureModels: %v", err)
	}
	if len(statuses) != 1 || statuses[0].State != "installed" {
		t.Fatalf("statuses = %+v", statuses)
	}
	if len(reports) == 0 {
		t.Fatal("no progress reported")
	}
}

func TestEnsureModelsDownloadFailureCode(t *testing.T) {
	specs := []model.Spec{{Kind: model.Reranker, Ref: "cross-encoder/unknown", Dir: t.TempDir()}}
	_, err := EnsureModels(context.Background(), Options{AllowDownload: true}, specs, nil)
	var ee *Error
	if !errors.As(err, &ee) || ee.Code != CodeDownloadFailed {
		t.Fatalf("EnsureModels error = %v, want DOWNLOAD_FAILED", err)
	}
}

func TestEnsureModelsNilSpecDir(t *testing.T) {
	specs := []model.Spec{{Kind: model.Reranker, Ref: model.DefaultRef(model.Reranker)}}
	_, err := EnsureModels(context.Background(), Options{AllowDownload: true}, specs, nil)
	var ee *Error
	if !errors.As(err, &ee) || ee.Code != CodeInvalidArgument {
		t.Fatalf("EnsureModels error = %v, want INVALID_ARGUMENT", err)
	}
}

func TestEnsureModelsSkipsComplete(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "model", model.DefaultRef(model.Reranker))
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRerankFixture(t, src)
	dir := filepath.Join(t.TempDir(), "rerank")
	if err := model.Fetch(context.Background(), model.Spec{Kind: model.Reranker, Ref: model.DefaultRef(model.Reranker), Dir: dir, BundleRoot: root}, nil); err != nil {
		t.Fatal(err)
	}
	spec := model.Spec{Kind: model.Reranker, Ref: model.DefaultRef(model.Reranker), Dir: dir, BundleRoot: root}
	statuses, err := EnsureModels(context.Background(), Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		t.Fatal("complete model must not be fetched")
		return nil
	}}, []model.Spec{spec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if statuses[0].State != "installed" {
		t.Fatalf("status = %+v", statuses[0])
	}
}

func TestEngineModelStatusNoDownload(t *testing.T) {
	e := mustOpen(t, Options{ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		t.Fatal("ModelStatus must not download")
		return nil
	}})
	specs := []model.Spec{{Kind: model.Embedder, Ref: "x", Dir: t.TempDir()}}
	got := e.ModelStatus(specs)
	if len(got) != 1 || got[0].State != "missing" {
		t.Fatalf("status = %+v", got)
	}
}

func TestEngineModelStatusOverlay(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "state.json")
	if err := model.WriteState(stateFile, model.State{Kind: model.Embedder, Model: "x", State: "downloading", Downloaded: 5, Total: 10}); err != nil {
		t.Fatal(err)
	}
	e := mustOpen(t, Options{ModelStateFile: stateFile})
	got := e.ModelStatus([]model.Spec{{Kind: model.Embedder, Ref: "x", Dir: filepath.Join(dir, "embed")}})
	if got[0].State != "downloading" || got[0].Percent != 50 {
		t.Fatalf("status = %+v", got[0])
	}
}

func TestEngineModelStatusAfterClose(t *testing.T) {
	e := mustOpen(t, Options{})
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	got := e.ModelStatus([]model.Spec{{Kind: model.Embedder, Ref: "x", Dir: t.TempDir()}})
	if len(got) != 0 {
		t.Fatalf("closed engine returned %d statuses", len(got))
	}
}
