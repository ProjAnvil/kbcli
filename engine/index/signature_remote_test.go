package index

import (
	"slices"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func remoteSignatureInput() SignatureInput {
	in := SignatureInput{
		ChunkSize: 4000, ChunkOverlap: 200, SectionSize: 1000,
		ChunkStrategy:       "auto",
		Embedder:            embed.ProviderRemote,
		EmbedModel:          "bge-m3",
		EmbedDim:            1024,
		EmbedDialect:        "openai",
		EmbedPrefixQuery:    "query: ",
		EmbedPrefixDocument: "passage: ",
	}
	return in
}

// A remote model's width, dialect and prefixes change the stored vectors, so
// they belong in the build signature. Local and rembed indexes keep their
// historical signatures: no old file becomes stale because of this change.
func TestSignatureAddsRemoteModelAttributesOnlyForRemote(t *testing.T) {
	remote := Signature(remoteSignatureInput())
	for _, want := range []string{
		"embedder=remote", "embed_model=bge-m3", "embed_dim=1024",
		"embed_dialect=openai", "embed_prefix_query=query: ",
		"embed_prefix_document=passage: ",
	} {
		if !strings.Contains(remote, want) {
			t.Fatalf("remote signature %q is missing %q", remote, want)
		}
	}

	for _, provider := range []string{embed.ProviderLocal, embed.ProviderRembed} {
		in := remoteSignatureInput()
		in.Embedder = provider
		got := Signature(in)
		for _, forbidden := range []string{"embed_dim=", "embed_dialect=", "embed_prefix_query=", "embed_prefix_document="} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("%s signature %q gained %q", provider, got, forbidden)
			}
		}
	}
}

// A drift in one remote attribute names exactly that key, so the TUI can
// explain why a rebuild is needed.
func TestSignatureChangesReportsRemoteAttributeDrift(t *testing.T) {
	base := remoteSignatureInput()
	stored := Signature(base)

	cases := []struct {
		name   string
		change func(*SignatureInput)
		want   string
	}{
		{"dimension", func(in *SignatureInput) { in.EmbedDim = 768 }, "embed_dim"},
		{"dialect", func(in *SignatureInput) { in.EmbedDialect = "cohere" }, "embed_dialect"},
		{"query prefix", func(in *SignatureInput) { in.EmbedPrefixQuery = "" }, "embed_prefix_query"},
		{"document prefix", func(in *SignatureInput) { in.EmbedPrefixDocument = "" }, "embed_prefix_document"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed := base
			tc.change(&changed)
			got := SignatureChanges(stored, changed)
			if !slices.Contains(got, tc.want) {
				t.Fatalf("SignatureChanges = %v, want %q", got, tc.want)
			}
		})
	}
	if got := SignatureChanges(stored, base); len(got) != 0 {
		t.Fatalf("an unchanged remote signature reports %v", got)
	}
}
