package engine

import (
	"context"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// maxsimFake is a described embedder that can also claim token-level
// capability. Making a remote fake token-capable proves the refusal comes
// from the remote provider rule, not merely from a missing TokenEmbedder.
type maxsimFake struct {
	d embed.Descriptor
}

func (f *maxsimFake) Dim() int        { return f.d.Dim }
func (f *maxsimFake) Version() string { return f.d.Version() }
func (f *maxsimFake) Close() error    { return nil }
func (f *maxsimFake) Embed(string) ([]float32, error) {
	return make([]float32, f.d.Dim), nil
}
func (f *maxsimFake) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, f.d.Dim)
	}
	return out, nil
}
func (f *maxsimFake) Descriptor() embed.Descriptor { return f.d }
func (f *maxsimFake) EmbedTokensWithPrefix(context.Context, string, string) (embed.TokenEmbeddings, error) {
	return embed.TokenEmbeddings{}, nil
}

// maxsimPlain has no Descriptor and no TokenEmbedder, like the hash embedder.
type maxsimPlain struct{ dim int }

func (f *maxsimPlain) Dim() int        { return f.dim }
func (f *maxsimPlain) Version() string { return "local-v1" }
func (f *maxsimPlain) Close() error    { return nil }
func (f *maxsimPlain) Embed(string) ([]float32, error) {
	return make([]float32, f.dim), nil
}
func (f *maxsimPlain) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = make([]float32, f.dim)
	}
	return out, nil
}

func TestRefuseLocalMaxSimForRemoteDescriptor(t *testing.T) {
	remote := &maxsimFake{
		d: embed.Descriptor{
			Provider: embed.ProviderRemote, Ref: "bge-m3", Dim: 4, Domain: "v1",
			Provision: embed.ProvisionRemote,
		},
	}
	err := refuseLocalMaxSim(QueryOptions{RerankType: RerankLocalMaxSim}, []embed.Embedder{remote}, "kb")
	assertError(t, err, CodeInvalidArgument, "kb")
}

// A non-remote embedder without token capability keeps the old fail-open
// behaviour. The refusal exists only for the new remote capability.
func TestRefuseLocalMaxSimKeepsNonRemoteEmbedders(t *testing.T) {
	if err := refuseLocalMaxSim(QueryOptions{RerankType: RerankLocalMaxSim}, []embed.Embedder{&maxsimPlain{dim: 384}}, "kb"); err != nil {
		t.Fatalf("a non-remote embedder was refused: %v", err)
	}
}

func TestRefuseLocalMaxSimAllowsATokenEmbedder(t *testing.T) {
	pro := &maxsimFake{
		d: embed.Descriptor{
			Provider: embed.ProviderRembed, Ref: "org/x", Dim: 384, Domain: "v2",
			Provision: embed.ProvisionDownload,
		},
	}
	if err := refuseLocalMaxSim(QueryOptions{RerankType: RerankLocalMaxSim}, []embed.Embedder{pro}, "kb"); err != nil {
		t.Fatalf("a token-capable local embedder was refused: %v", err)
	}
	if err := refuseLocalMaxSim(QueryOptions{RerankType: RerankAikit}, []embed.Embedder{&maxsimPlain{dim: 384}}, "kb"); err != nil {
		t.Fatalf("a non-local_maxsim rerank was refused: %v", err)
	}
}

// The single-KB search path refuses a remote embedder with local_maxsim,
// using the descriptor it actually loaded from the index header.
func TestSearchRefusesRemoteLocalMaxSim(t *testing.T) {
	current := remoteTestDescriptor("bge-m3", 4, "v1")
	withRemoteLoader(t, func(_ context.Context, d embed.Descriptor) (embed.Embedder, error) {
		return &maxsimFake{d: d}, nil
	}, func() {
		e := mustOpen(t, Options{
			RemoteEmbedders: map[string]embed.Descriptor{"bge-m3": current},
			CurrentEmbedder: current,
		})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": "alpha passage"})
		kb := KB{ID: "remote-kb", Root: root}
		if _, err := e.Index(context.Background(), kb, IndexOptions{
			Profile: ProfileCustom, Embedder: embed.ProviderRemote, EmbedModel: "bge-m3",
		}, nil); err != nil {
			t.Fatalf("Index a remote knowledge base: %v", err)
		}
		_, err := e.Search(context.Background(), SearchRequest{
			KBs:     []KB{kb},
			Query:   "alpha",
			Profile: ProfileCustom,
			Options: QueryOptions{RerankEnabled: true, RerankType: RerankLocalMaxSim},
		})
		assertError(t, err, CodeInvalidArgument, "remote-kb")
	})
}

// The multi-KB search path applies the same rule to every loaded descriptor.
func TestSearchManyRefusesMixedDescriptorsWithLocalMaxSim(t *testing.T) {
	current := remoteTestDescriptor("bge-m3", 4, "v1")
	withRemoteLoader(t, func(_ context.Context, d embed.Descriptor) (embed.Embedder, error) {
		return &maxsimFake{d: d}, nil
	}, func() {
		e := mustOpen(t, Options{
			RemoteEmbedders: map[string]embed.Descriptor{"bge-m3": current},
			CurrentEmbedder: current,
		})
		remoteRoot := docsDir(t, t.TempDir(), map[string]string{"a.md": "alpha passage"})
		remoteKB := KB{ID: "first", Root: remoteRoot}
		if _, err := e.Index(context.Background(), remoteKB, IndexOptions{
			Profile: ProfileCustom, Embedder: embed.ProviderRemote, EmbedModel: "bge-m3",
		}, nil); err != nil {
			t.Fatalf("Index the remote knowledge base: %v", err)
		}
		localRoot := docsDir(t, t.TempDir(), map[string]string{"b.md": "beta passage"})
		localKB := KB{ID: "second", Root: localRoot}
		if _, err := e.Index(context.Background(), localKB, IndexOptions{
			Profile: ProfileCustom, Embedder: embed.ProviderLocal,
		}, nil); err != nil {
			t.Fatalf("Index the local knowledge base: %v", err)
		}
		_, err := e.Search(context.Background(), SearchRequest{
			KBs:     []KB{localKB, remoteKB},
			Query:   "alpha",
			Profile: ProfileCustom,
			Options: QueryOptions{RerankEnabled: true, RerankType: RerankLocalMaxSim},
		})
		assertError(t, err, CodeInvalidArgument, "second")
	})
}
