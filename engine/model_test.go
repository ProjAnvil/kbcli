package engine

import (
	"context"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

func TestSearchNeverDownloads(t *testing.T) {
	fetchCalls := 0
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.opts.AllowDownload {
			t.Error("a search allowed a download")
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := mustOpen(t, Options{}).Index(t.Context(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	e := mustOpen(t, Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		fetchCalls++
		return nil
	}})
	if _, err := e.Search(t.Context(), lenient(kb, "retry policy")); err != nil {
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
	if _, err := mustOpen(t, Options{}).Index(t.Context(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	e := mustOpen(t, Options{AllowDownload: true, ModelFetch: func(context.Context, model.Spec, func(model.Progress)) error {
		fetchCalls++
		return nil
	}})
	model := &askModel{rounds: []askRound{say("ok")}}
	if _, err := e.Ask(t.Context(), askRequest(kb, model), Hooks{}); err != nil {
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
	if _, err := e.Index(t.Context(), kb, IndexOptions{}, nil); err != nil {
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
	if _, err := e.Index(t.Context(), kb, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	if call := loader.call(t, 0); call.opts.AllowDownload || call.opts.Fetch != nil {
		t.Fatalf("Index loaded with %+v, want downloads refused", call.opts)
	}
}
