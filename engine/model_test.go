package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

// stubEnsureLoader replaces EnsureModel's loader for one test.
func stubEnsureLoader(t *testing.T, respond func(call loadCall) (embed.Embedder, error)) *fakeLoader {
	t.Helper()
	loader := &fakeLoader{respond: respond}
	loadEmbedderWith = func(_ context.Context, provider, modelRef string, opts embed.LoadOptions, _ func(embed.Progress)) (embed.Embedder, error) {
		return loader.load(provider, modelRef, opts)
	}
	t.Cleanup(func() { loadEmbedderWith = defaultLoadEmbedderWith })
	return loader
}

func TestEnsureModelRefusesWithoutAllowDownload(t *testing.T) {
	loader := stubEnsureLoader(t, func(call loadCall) (embed.Embedder, error) {
		return nil, embed.ErrModelMissing
	})
	_, err := EnsureModel(context.Background(), Options{}, ProfilePro, IndexOptions{}, nil)
	var ee *Error
	if !errors.As(err, &ee) || ee.Code != CodeProfileUnsupported {
		t.Fatalf("EnsureModel error = %v, want PROFILE_UNSUPPORTED", err)
	}
	call := loader.call(t, 0)
	if call.provider != embed.ProviderRembed || call.model != embed.DefaultRembedRef || call.opts.AllowDownload {
		t.Fatalf("EnsureModel loaded %+v, want the pro model with downloads refused", call)
	}
	if call.opts.Fetch != nil {
		t.Fatal("EnsureModel passed a downloader although downloads are refused")
	}
}

func TestEnsureModelDownloadsWhenAllowed(t *testing.T) {
	var reports []embed.Progress
	var fetched int
	opts := Options{AllowDownload: true, ModelFetch: func(_ context.Context, spec model.Spec, progress func(model.Progress)) error {
		fetched++
		if spec.Ref != embed.DefaultRembedRef || spec.Dir != "/models/intfloat--multilingual-e5-small" || spec.Kind != model.Embedder {
			t.Errorf("fetch = %+v, want the pro model under CacheDir", spec)
		}
		progress(model.Progress{Kind: model.Embedder, File: "model.safetensors", Downloaded: 6, Total: 6, FilesDone: 6, FilesTotal: 6})
		return nil
	}}
	opts.CacheDir = "/models"
	tracked := newTrackedEmbedder()
	loader := stubEnsureLoader(t, func(call loadCall) (embed.Embedder, error) {
		if !call.opts.AllowDownload || call.opts.Fetch == nil {
			t.Fatal("EnsureModel did not pass the download permission and the host fetcher")
		}
		if err := call.opts.Fetch(context.Background(), call.model, "/models/intfloat--multilingual-e5-small", func(p embed.Progress) {
			reports = append(reports, p)
		}); err != nil {
			return nil, err
		}
		return tracked, nil
	})

	info, err := EnsureModel(context.Background(), opts, ProfilePro, IndexOptions{}, nil)
	if err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
	if info.Provider != embed.ProviderRembed || info.Model != embed.DefaultRembedRef {
		t.Fatalf("EnsureModel info = %+v, want the pro model", info)
	}
	if fetched != 1 || len(reports) != 1 || reports[0].FilesTotal != 6 {
		t.Fatalf("fetched %d times and saw progress %+v, want one fetch of six files", fetched, reports)
	}
	if tracked.closes != 1 {
		t.Fatalf("EnsureModel closed the embedder %d times, want once", tracked.closes)
	}
	if len(loader.calls) != 1 {
		t.Fatalf("EnsureModel loaded %d times, want once", len(loader.calls))
	}
}

func TestEnsureModelSkipsACompleteModel(t *testing.T) {
	opts := Options{AllowDownload: true, CacheDir: "/models", ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		t.Fatal("EnsureModel downloaded a model that is already present")
		return nil
	}}
	stubEnsureLoader(t, func(call loadCall) (embed.Embedder, error) {
		// A loader that finds a complete model does not need Fetch.
		return newTrackedEmbedder(), nil
	})
	if _, err := EnsureModel(context.Background(), opts, ProfileLite, IndexOptions{}, nil); err != nil {
		t.Fatalf("EnsureModel: %v", err)
	}
}

func TestSearchNeverDownloads(t *testing.T) {
	fetchCalls := 0
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.opts.AllowDownload {
			t.Error("a search allowed a download")
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := mustOpen(t, Options{}).Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	e := mustOpen(t, Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		fetchCalls++
		return nil
	}})
	if _, err := e.Search(context.Background(), lenient(kb, "retry policy")); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if fetchCalls != 0 {
		t.Fatalf("a search called the downloader %d times", fetchCalls)
	}
	if loads := loader.count(); loads == 0 {
		t.Fatal("the search loaded no embedder")
	}
}

func TestAskNeverDownloads(t *testing.T) {
	fetchCalls := 0
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.opts.AllowDownload {
			t.Error("an ask allowed a download")
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := mustOpen(t, Options{}).Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	e := mustOpen(t, Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		fetchCalls++
		return nil
	}})
	model := &askModel{rounds: []askRound{say("ok")}}
	if _, err := e.Ask(context.Background(), askRequest(kb, model), Hooks{}); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if fetchCalls != 0 {
		t.Fatalf("an ask called the downloader %d times", fetchCalls)
	}
	if loads := loader.count(); loads == 0 {
		t.Fatal("the ask loaded no embedder")
	}
}

func TestIndexDownloadsWhenAllowed(t *testing.T) {
	called := false
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.opts.AllowDownload {
			called = true
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	e := mustOpen(t, Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		return nil
	}})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := e.Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if !called {
		t.Fatal("Index did not pass the download permission to the loader")
	}
	if len(loader.calls) == 0 || loader.call(t, 0).opts.Fetch == nil {
		t.Fatal("Index did not pass the host downloader to the loader")
	}
}

func TestIndexDoesNotDownloadWhenRefused(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := e.Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if call := loader.call(t, 0); call.opts.AllowDownload || call.opts.Fetch != nil {
		t.Fatalf("Index loaded with %+v, want downloads refused", call.opts)
	}
}
