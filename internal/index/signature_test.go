package index_test

// These tests are external (package index_test) because they need both index
// and config, and config imports index: an internal test would close an import
// cycle (ruling P43).

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/ingest"
)

// The signatures v0.4.1 wrote for config.Default(), captured from v0.4.1's own
// code before index.Signature existed (ruling P48). config.IndexSignature now
// delegates to index.Signature, so comparing the two alone proves nothing:
// these literals are what keeps a v0.4.1 index from turning stale.
const (
	v041LiteSignature = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model="
	v041ProSignature  = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=rembed|embed_model=|embed_domain=v2"
)

// inputFor fills a SignatureInput from the index-affecting fields of cfg.
// ExcludeHidden stays off: no config field controls it yet (decision A6).
func inputFor(cfg *config.Config) index.SignatureInput {
	return index.SignatureInput{
		ChunkSize:     cfg.ChunkSize,
		ChunkOverlap:  cfg.ChunkOverlap,
		SectionSize:   cfg.SectionSize,
		ChunkStrategy: cfg.ChunkStrategy,
		Embedder:      cfg.Embedder,
		EmbedModel:    cfg.EmbedModel,
	}
}

func TestSignatureMatchesConfigSignature(t *testing.T) {
	t.Run("v0.4.1 literals", func(t *testing.T) {
		if got := index.Signature(inputFor(config.Default())); got != v041LiteSignature {
			t.Errorf("lite signature:\n want %s\n got  %s", v041LiteSignature, got)
		}
		// The rembed row pins the embed_domain tail (ruling P46).
		pro := config.Default()
		pro.Embedder = config.ProviderRembed
		if got := index.Signature(inputFor(pro)); got != v041ProSignature {
			t.Errorf("pro signature:\n want %s\n got  %s", v041ProSignature, got)
		}
	})

	// A 3x2x3 matrix of chunk sizes, strategies and embedders against the
	// signature config computes for the same settings.
	sizes := []struct{ chunk, overlap, section int }{
		{4000, 200, 1000},
		{1200, 50, 700},
		{8000, 100, 8000},
	}
	strategies := []string{config.ChunkStrategyAuto, config.ChunkStrategyFixed}
	embedders := []struct{ provider, model string }{
		{config.ProviderLocal, ""},
		{config.ProviderRembed, ""},
		{config.ProviderRembed, "acme/x"},
	}
	for _, sz := range sizes {
		for _, strategy := range strategies {
			for _, e := range embedders {
				// A slash in a subtest name reads as a nesting level, so the
				// model ref is spelled with a dash here.
				name := fmt.Sprintf("%d-%d-%d/%s/%s@%s", sz.chunk, sz.overlap, sz.section, strategy, e.provider, strings.ReplaceAll(e.model, "/", "-"))
				t.Run(name, func(t *testing.T) {
					cfg := config.Default()
					cfg.ChunkSize, cfg.ChunkOverlap, cfg.SectionSize = sz.chunk, sz.overlap, sz.section
					cfg.ChunkStrategy, cfg.Embedder, cfg.EmbedModel = strategy, e.provider, e.model
					want := cfg.IndexSignature()

					in := inputFor(cfg)
					if got := index.Signature(in); got != want {
						t.Errorf("Signature:\n want %s\n got  %s", want, got)
					}
					// The one key v0.4.1 never wrote is appended, and only
					// when the option is on.
					in.ExcludeHidden = true
					if got, wantOn := index.Signature(in), want+"|exclude_hidden=true"; got != wantOn {
						t.Errorf("Signature with ExcludeHidden:\n want %s\n got  %s", wantOn, got)
					}
				})
			}
		}
	}
}

// TestChunkerVersionHasOneDefinition: ruling P49 rejected a second copy of the
// chunker version, so ingest and config must both alias the one in index.
func TestChunkerVersionHasOneDefinition(t *testing.T) {
	if index.ChunkerVersion != "per-ext-v1" {
		t.Errorf("index.ChunkerVersion = %q, want per-ext-v1", index.ChunkerVersion)
	}
	if ingest.ChunkerVersion != index.ChunkerVersion || config.ChunkerVersion != index.ChunkerVersion {
		t.Errorf("chunker version is defined more than once: index %q, ingest %q, config %q",
			index.ChunkerVersion, ingest.ChunkerVersion, config.ChunkerVersion)
	}
}

func TestSignatureAbsentExcludeHiddenIsFalse(t *testing.T) {
	// v2.kbvec carries exactly this signature: v0.4.1 never wrote an
	// exclude_hidden key, and the index it built must not be reported stale.
	off := inputFor(config.Default())
	if got := index.SignatureChanges(v041LiteSignature, off); got != nil {
		t.Fatalf("a v0.4.1 index with hidden files still indexed: want no change, got %v", got)
	}

	on := off
	on.ExcludeHidden = true
	if got := index.SignatureChanges(v041LiteSignature, on); !slices.Equal(got, []string{"exclude_hidden"}) {
		t.Fatalf("hidden files now excluded: want [exclude_hidden], got %v", got)
	}

	// The other direction: an index built with the option on is stale once
	// it is off, and an explicit false reads the same as a missing key.
	if got := index.SignatureChanges(v041LiteSignature+"|exclude_hidden=true", off); !slices.Equal(got, []string{"exclude_hidden"}) {
		t.Errorf("index built with hidden files excluded, now indexed: want [exclude_hidden], got %v", got)
	}
	if got := index.SignatureChanges(v041LiteSignature+"|exclude_hidden=false", off); got != nil {
		t.Errorf("explicit exclude_hidden=false against a missing key: want no change, got %v", got)
	}
}

func TestSignatureChangesReportsSortedFieldNames(t *testing.T) {
	current := inputFor(config.Default())

	// Every drifted key is named, in path order regardless of where it sits
	// in the signature, including keys no setting edits directly.
	stored := "chunk_size=300|chunk_overlap=200|section_size=1000|chunk_strategy=fixed|chunker=per-ext-v1|embedder=local|embed_model=x-large"
	if got, want := index.SignatureChanges(stored, current), []string{"chunk_size", "chunk_strategy", "embed_model"}; !slices.Equal(got, want) {
		t.Errorf("drifted fields: want %v, got %v", want, got)
	}
	// A chunker bump alone must surface, because that is what tells a host to
	// rebuild after a chunker change.
	stored = strings.Replace(v041LiteSignature, "chunker=per-ext-v1", "chunker=per-ext-v2", 1)
	if got, want := index.SignatureChanges(stored, current), []string{"chunker"}; !slices.Equal(got, want) {
		t.Errorf("chunker bump: want %v, got %v", want, got)
	}

	// An identical signature and a legacy empty one report nothing.
	if got := index.SignatureChanges(v041LiteSignature, current); got != nil {
		t.Errorf("unchanged signature: want no change, got %v", got)
	}
	if got := index.SignatureChanges("", current); got != nil {
		t.Errorf("legacy empty signature: want no change, got %v", got)
	}
}
