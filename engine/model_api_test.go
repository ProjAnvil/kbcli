package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

func TestEngineOptionsModelFetchKindAware(t *testing.T) {
	var got model.Spec
	opts := Options{
		ModelFetch: func(_ context.Context, spec model.Spec, _ func(model.Progress)) error {
			got = spec
			return nil
		},
		ModelStateFile:  "/models/state.json",
		ModelBundleRoot: "/models",
	}
	if opts.ModelFetch == nil || opts.ModelStateFile != "/models/state.json" || opts.ModelBundleRoot != "/models" {
		t.Fatalf("Options = %+v", opts)
	}
	if err := opts.ModelFetch(context.Background(), model.Spec{Kind: model.Reranker, Ref: "x"}, nil); err != nil {
		t.Fatal(err)
	}
	if got.Kind != model.Reranker || got.Ref != "x" {
		t.Fatalf("fetch spec = %+v", got)
	}
}

func TestFetchForAdaptsEmbedder(t *testing.T) {
	var got model.Spec
	var sawProgress bool
	opts := Options{
		ModelFetch: func(_ context.Context, spec model.Spec, progress func(model.Progress)) error {
			got = spec
			progress(model.Progress{File: "w", Downloaded: 3, Total: 3, FilesDone: 1, FilesTotal: 1})
			return nil
		},
	}
	fetch := opts.fetchFor()
	if fetch == nil {
		t.Fatal("fetchFor returned nil with a ModelFetch")
	}
	err := fetch(context.Background(), embed.DefaultRembedRef, "/models/leaf", func(p embed.Progress) {
		if p.File != "w" || p.Downloaded != 3 {
			t.Errorf("progress = %+v", p)
		}
		sawProgress = true
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != model.Embedder || got.Ref != embed.DefaultRembedRef || got.Dir != "/models/leaf" {
		t.Fatalf("spec = %+v", got)
	}
	if !sawProgress {
		t.Fatal("no progress reached the embed package")
	}
}

func TestFetchForNilWhenNoFetcher(t *testing.T) {
	if (Options{}).fetchFor() != nil {
		t.Fatal("fetchFor should be nil when ModelFetch is nil")
	}
}

func TestModelProgressAlias(t *testing.T) {
	var p ModelProgress = model.Progress{Kind: model.Reranker, Phase: "downloading", File: "x", Downloaded: 1, Total: 2, FilesDone: 1, FilesTotal: 2}
	if p.Kind != model.Reranker || p.Phase != "downloading" || p.File != "x" || p.FilesTotal != 2 {
		t.Fatalf("ModelProgress = %+v", p)
	}
}

func TestCodeDownloadFailed(t *testing.T) {
	err := &Error{Code: CodeDownloadFailed, Cause: errors.New("boom")}
	if err.Code != "DOWNLOAD_FAILED" {
		t.Fatalf("code = %q", err.Code)
	}
}
