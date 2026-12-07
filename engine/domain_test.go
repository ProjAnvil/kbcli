package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// withRemoteLoader stands in for the remote loader for one test body.
func withRemoteLoader(t *testing.T, stub func(context.Context, embed.Descriptor) (embed.Embedder, error), body func()) {
	t.Helper()
	previous := loadRemoteEmbedder
	loadRemoteEmbedder = stub
	t.Cleanup(func() { loadRemoteEmbedder = previous })
	body()
}

func remoteTestDescriptor(ref string, dim int, domain string) embed.Descriptor {
	return embed.Descriptor{
		Provider: embed.ProviderRemote, Ref: ref, Dim: dim, Domain: domain,
		Provision: embed.ProvisionRemote,
		BaseURL:   "http://127.0.0.1:1", APIKey: "k", Dialect: "openai",
		Timeout: time.Second,
	}
}

// A descriptor resolved from a header keeps the header's static attributes
// and takes only transport values from the registry. Its Version is the
// header domain verbatim, so a later config change cannot unsearch it.
func TestDescriptorForKeepsTheHeaderAuthority(t *testing.T) {
	registry := map[string]embed.Descriptor{
		"bge-m3": remoteTestDescriptor("bge-m3", 768, "v2"),
	}
	e := mustOpen(t, Options{RemoteEmbedders: registry})

	header := "remote:bge-m3#d1024#v1"
	got, err := e.descriptorFor(header)
	if err != nil {
		t.Fatalf("descriptorFor(%q): %v", header, err)
	}
	if got.Dim != 1024 || got.Domain != "v1" || got.Provider != embed.ProviderRemote || got.Ref != "bge-m3" {
		t.Fatalf("static attributes came from the registry: %+v", got)
	}
	if got.BaseURL != "http://127.0.0.1:1" || got.APIKey != "k" {
		t.Fatalf("transport values did not come from the registry: %+v", got)
	}
	if got.Version() != header {
		t.Fatalf("Version() = %q, want the header domain %q", got.Version(), header)
	}
}

func TestDescriptorForRefusesAMissingRegistryEntry(t *testing.T) {
	e := mustOpen(t, Options{})
	_, err := e.descriptorFor("remote:bge-m3#d1024#v1")
	assertError(t, err, CodeModelUnavailable, "")
	var engineErr *Error
	if errors.As(err, &engineErr) && engineErr.Cause != nil {
		if !contains(engineErr.Cause.Error(), "reindex") {
			t.Fatalf("cause = %v, want a reindex hint", engineErr.Cause)
		}
	}
}

func TestDescriptorForNeedsNoRegistryForBuiltInProviders(t *testing.T) {
	e := mustOpen(t, Options{})
	for _, domain := range []string{"local-v1", "rembed:org/x#v2"} {
		d, err := e.descriptorFor(domain)
		if err != nil {
			t.Fatalf("descriptorFor(%q): %v", domain, err)
		}
		if d.Version() != domain {
			t.Fatalf("Version() = %q, want %q", d.Version(), domain)
		}
	}
}

// A historical header still loads after the host changes Dim, because the
// loaded embedder's Version is the header domain, not the current one.
func TestHistoricalHeaderLoadsAfterADimensionChange(t *testing.T) {
	old := "remote:bge-m3#d1024#v1"
	var loaded []string
	stub := func(ctx context.Context, d embed.Descriptor) (embed.Embedder, error) {
		loaded = append(loaded, d.Version())
		return &domainTestEmbedder{version: d.Version(), dim: d.Dim}, nil
	}
	withRemoteLoader(t, stub, func() {
		e := mustOpen(t, Options{
			RemoteEmbedders: map[string]embed.Descriptor{
				"bge-m3": remoteTestDescriptor("bge-m3", 768, "v2"),
				old:      remoteTestDescriptor("bge-m3", 1024, "v1"),
			},
			CurrentEmbedder: remoteTestDescriptor("bge-m3", 768, "v2"),
		})
		emb, _, err := e.embedderFor(old, false)
		if err != nil {
			t.Fatalf("embedderFor(%q): %v", old, err)
		}
		if emb.Version() != old || emb.Dim() != 1024 {
			t.Fatalf("loaded embedder = %q / %d, want %q / 1024", emb.Version(), emb.Dim(), old)
		}
		if err := embed.DescriptorOf(emb).Validate(1024, old); err != nil {
			t.Fatalf("Validate on the historical header: %v", err)
		}
		if len(loaded) != 1 || loaded[0] != old {
			t.Fatalf("loader saw %v, want one call with %q", loaded, old)
		}
	})
}

// Two descriptors with the same ref but a different dimension must not
// share one cached embedder.
func TestDomainKeyedCacheSeparatesDimensions(t *testing.T) {
	var loaded []string
	withRemoteLoader(t, func(ctx context.Context, d embed.Descriptor) (embed.Embedder, error) {
		loaded = append(loaded, d.Version())
		return &domainTestEmbedder{version: d.Version(), dim: d.Dim}, nil
	}, func() {
		e := mustOpen(t, Options{RemoteEmbedders: map[string]embed.Descriptor{
			"a": remoteTestDescriptor("a", 1024, "v1"),
			"b": remoteTestDescriptor("b", 768, "v1"),
		}})
		for _, domain := range []string{"remote:a#d1024#v1", "remote:b#d768#v1"} {
			if _, _, err := e.embedderFor(domain, false); err != nil {
				t.Fatalf("embedderFor(%q): %v", domain, err)
			}
		}
		if len(loaded) != 2 {
			t.Fatalf("loader saw %v, want two distinct loads", loaded)
		}
	})
}

func TestDomainKeyedCacheHits(t *testing.T) {
	calls := 0
	withRemoteLoader(t, func(ctx context.Context, d embed.Descriptor) (embed.Embedder, error) {
		calls++
		return &domainTestEmbedder{version: d.Version(), dim: d.Dim}, nil
	}, func() {
		e := mustOpen(t, Options{RemoteEmbedders: map[string]embed.Descriptor{
			"a": remoteTestDescriptor("a", 1024, "v1"),
		}})
		for i := 0; i < 3; i++ {
			if _, _, err := e.embedderFor("remote:a#d1024#v1", false); err != nil {
				t.Fatalf("embedderFor: %v", err)
			}
		}
		if calls != 1 {
			t.Fatalf("loaded %d times, want 1", calls)
		}
	})
}

// A stale check sees a dimension or domain drift while the old file stays
// searchable with its recorded model.
func TestStaleDescriptorFields(t *testing.T) {
	current := remoteTestDescriptor("bge-m3", 768, "v2")
	if got := staleDescriptorFields("remote:bge-m3#d1024#v1", current); !containsAll(got, "embed_dim", "embed_domain") {
		t.Fatalf("staleDescriptorFields = %v, want embed_dim and embed_domain", got)
	}
	if got := staleDescriptorFields("remote:bge-m3#d768#v2", current); len(got) != 0 {
		t.Fatalf("staleDescriptorFields = %v, want none", got)
	}
	if got := staleDescriptorFields("local-v1", current); len(got) != 0 {
		t.Fatalf("a local index must not report remote drift: %v", got)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func containsAll(got []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

type domainTestEmbedder struct {
	version string
	dim     int
}

func (e *domainTestEmbedder) Dim() int        { return e.dim }
func (e *domainTestEmbedder) Version() string { return e.version }
func (e *domainTestEmbedder) Embed(string) ([]float32, error) {
	return make([]float32, e.dim), nil
}
func (e *domainTestEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, e.dim)
	}
	return out, nil
}
func (e *domainTestEmbedder) Close() error { return nil }
