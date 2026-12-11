package index

import (
	"slices"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func remoteSignatureInput() SignatureInput {
	return SignatureInput{
		ChunkSize: 4000, ChunkOverlap: 200, SectionSize: 1000,
		ChunkStrategy:       "auto",
		Embedder:            embed.ProviderRemote,
		EmbedModel:          "bge-m3",
		EmbedDim:            1024,
		EmbedDialect:        "openai",
		EmbedPrefixQuery:    "query: ",
		EmbedPrefixDocument: "passage: ",
	}
}

// Remote model attributes never enter the build signature. The header's
// embedder domain records the provider, model reference, width and domain
// version, and staleDescriptorFields compares them with the descriptor a host
// configures. Writing them here would make the engine writer, which has no
// descriptor, disagree with the host reader forever.
func TestSignatureHasNoRemoteOnlyKeys(t *testing.T) {
	for _, provider := range []string{embed.ProviderLocal, embed.ProviderRembed, embed.ProviderRemote} {
		in := remoteSignatureInput()
		in.Embedder = provider
		got := Signature(in)
		for _, forbidden := range []string{"embed_dim=", "embed_dialect=", "embed_prefix_query=", "embed_prefix_document="} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("%s signature %q gained %q", provider, got, forbidden)
			}
		}
	}
	remote := Signature(remoteSignatureInput())
	for _, want := range []string{"embedder=remote", "embed_model=bge-m3"} {
		if !strings.Contains(remote, want) {
			t.Fatalf("remote signature %q is missing %q", remote, want)
		}
	}
}

// A remote-only attribute never asks for a rebuild through the signature;
// the embedder domain is the authority for those values.
func TestSignatureChangesIgnoresRemoteModelAttributes(t *testing.T) {
	base := remoteSignatureInput()
	stored := Signature(base)
	for name, change := range map[string]func(*SignatureInput){
		"dimension":       func(in *SignatureInput) { in.EmbedDim = 768 },
		"dialect":         func(in *SignatureInput) { in.EmbedDialect = "cohere" },
		"query prefix":    func(in *SignatureInput) { in.EmbedPrefixQuery = "" },
		"document prefix": func(in *SignatureInput) { in.EmbedPrefixDocument = "" },
	} {
		changed := base
		change(&changed)
		if got := SignatureChanges(stored, changed); len(got) != 0 {
			t.Fatalf("a %s change reports %v", name, got)
		}
	}
	if got := SignatureChanges(stored, base); len(got) != 0 {
		t.Fatalf("an unchanged remote signature reports %v", got)
	}
}

// v0.8.2 and earlier wrote four remote-only keys into the header. Those
// headers must still read as current, and a real drift in a chunking setting
// must still be named.
func TestSignatureChangesIgnoresLegacyRemoteKeys(t *testing.T) {
	base := remoteSignatureInput()
	legacy := Signature(base) +
		"|embed_dim=0|embed_dialect=|embed_prefix_query=|embed_prefix_document="
	if got := SignatureChanges(legacy, base); len(got) != 0 {
		t.Fatalf("a legacy remote signature reports %v", got)
	}
	changed := base
	changed.ChunkSize = 1200
	if got, want := SignatureChanges(legacy, changed), []string{"chunk_size"}; !slices.Equal(got, want) {
		t.Fatalf("a chunk_size drift on a legacy header reports %v, want %v", got, want)
	}
}
