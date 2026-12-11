package config_test

// These tests are external (package config_test) because they need both index
// and config, and config imports index: an internal test would close an import
// cycle (ruling P43).

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/ingest"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// The signatures v0.4.1 wrote for config.Default(), captured from v0.4.1's own
// code before index.Signature existed (ruling P48). config.IndexSignature now
// delegates to index.Signature, so comparing the two alone proves nothing:
// these literals are what keeps a v0.4.1 index from turning stale.
const (
	v041LiteSignature = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model="
	v041ProSignature  = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=rembed|embed_model=|embed_domain=v2"

	// The same two settings with hidden files excluded. exclude_hidden is the
	// one key added since v0.4.1, and it comes last, after embed_domain.
	liteExcludeHiddenSignature = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model=|exclude_hidden=true"
	proExcludeHiddenSignature  = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=rembed|embed_model=|embed_domain=v2|exclude_hidden=true"
)

// defaultInput is the default index-affecting settings as Signature takes
// them: the values of config.Default(), written out here so that no mapper of
// this file's own stands between the literals and the code under test.
func defaultInput() index.SignatureInput {
	return index.SignatureInput{
		ChunkSize:     4000,
		ChunkOverlap:  200,
		SectionSize:   1000,
		ChunkStrategy: "auto",
		Embedder:      "local",
	}
}

// TestSignatureMatchesConfigSignature checks two things. Signature turns the
// default settings into the signatures v0.4.1 wrote, and into those plus
// exclude_hidden=true when hidden files are excluded. And across varied
// settings, config.IndexSignature carries every config field into the
// signature: each cell of the matrix compares it with a string this file
// writes out key by key (ruling P50).
func TestSignatureMatchesConfigSignature(t *testing.T) {
	t.Run("literals", func(t *testing.T) {
		if got := index.Signature(defaultInput()); got != v041LiteSignature {
			t.Errorf("lite signature:\n want %s\n got  %s", v041LiteSignature, got)
		}
		// The rembed rows pin the embed_domain tail (ruling P46).
		pro := defaultInput()
		pro.Embedder = "rembed"
		if got := index.Signature(pro); got != v041ProSignature {
			t.Errorf("pro signature:\n want %s\n got  %s", v041ProSignature, got)
		}
		liteOn := defaultInput()
		liteOn.ExcludeHidden = true
		if got := index.Signature(liteOn); got != liteExcludeHiddenSignature {
			t.Errorf("lite signature with ExcludeHidden:\n want %s\n got  %s", liteExcludeHiddenSignature, got)
		}
		pro.ExcludeHidden = true
		if got := index.Signature(pro); got != proExcludeHiddenSignature {
			t.Errorf("pro signature with ExcludeHidden:\n want %s\n got  %s", proExcludeHiddenSignature, got)
		}
	})

	// A 3x2x3 matrix of chunk sizes, strategies and embedders.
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

					// The signature of these settings, written out key by key
					// from the config's fields. chunker and embed_domain are
					// not settings: their values are the code's own.
					want := "chunk_size=" + strconv.Itoa(cfg.ChunkSize) +
						"|chunk_overlap=" + strconv.Itoa(cfg.ChunkOverlap) +
						"|section_size=" + strconv.Itoa(cfg.SectionSize) +
						"|chunk_strategy=" + cfg.ChunkStrategy +
						"|chunker=per-ext-v1" +
						"|embedder=" + cfg.Embedder +
						"|embed_model=" + cfg.EmbedModel
					if e.provider == config.ProviderRembed {
						want += "|embed_domain=v2"
					}
					// With hidden files still indexed there is no exclude_hidden
					// key at all.
					if got := cfg.IndexSignature(); got != want {
						t.Errorf("config.IndexSignature:\n want %s\n got  %s", want, got)
					}

					// With them excluded, exclude_hidden=true is appended
					// last, after embed_domain.
					in := index.SignatureInput{
						ChunkSize:     sz.chunk,
						ChunkOverlap:  sz.overlap,
						SectionSize:   sz.section,
						ChunkStrategy: strategy,
						Embedder:      e.provider,
						EmbedModel:    e.model,
					}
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
	// v0.4.1 never wrote an exclude_hidden key, and the index it built must
	// not be reported stale.
	off := defaultInput()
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

// TestParseSignature: Update chunks with the ingest options a file records, so
// a stored signature must read back into the settings that produced it
// (ruling P60). The wanted value is written out by hand, key for key.
func TestParseSignature(t *testing.T) {
	t.Run("every key", func(t *testing.T) {
		stored := "chunk_size=1200|chunk_overlap=50|section_size=700|chunk_strategy=fixed" +
			"|chunker=per-ext-v1|embedder=rembed|embed_model=acme/x|embed_domain=v2|exclude_hidden=true"
		want := index.SignatureInput{
			ChunkSize:     1200,
			ChunkOverlap:  50,
			SectionSize:   700,
			ChunkStrategy: "fixed",
			ExcludeHidden: true,
			Embedder:      "rembed",
			EmbedModel:    "acme/x",
		}
		got, ok := index.ParseSignature(stored)
		if !ok || got != want {
			t.Errorf("ParseSignature(every key) = %+v, %v, want %+v, true", got, ok, want)
		}
	})

	t.Run("a signature without exclude_hidden reads as off", func(t *testing.T) {
		got, ok := index.ParseSignature(v041LiteSignature)
		want := defaultInput()
		if !ok || got != want {
			t.Errorf("ParseSignature(a v0.4.1 signature) = %+v, %v, want %+v, true", got, ok, want)
		}
	})

	t.Run("a key that is no setting is not read", func(t *testing.T) {
		// chunker and embed_domain are derived keys; an unknown key may be one
		// a later kbcli wrote. Neither changes the settings that come back.
		got, ok := index.ParseSignature(v041LiteSignature + "|chunker=per-ext-v9|future_key=1")
		if want := defaultInput(); !ok || got != want {
			t.Errorf("ParseSignature(with derived and unknown keys) = %+v, %v, want %+v, true", got, ok, want)
		}
	})

	t.Run("chunk_strategy and exclude_hidden may be absent", func(t *testing.T) {
		// Both have a default, so the three sizes alone are a signature that
		// reads. This must survive the three sizes becoming required.
		got, ok := index.ParseSignature("chunk_size=1200|chunk_overlap=50|section_size=700")
		want := index.SignatureInput{ChunkSize: 1200, ChunkOverlap: 50, SectionSize: 700}
		if !ok || got != want {
			t.Errorf("ParseSignature(only the three sizes) = %+v, %v, want %+v, true", got, ok, want)
		}
	})

	t.Run("a recorded overlap of 0 is a value", func(t *testing.T) {
		// kbcli's own index command writes chunk_overlap=0 for a user who set
		// it to 0: config.Validate allows 0..chunk_size-1. An Update must then
		// chunk with no overlap, so the 0 has to read back as 0.
		got, ok := index.ParseSignature("chunk_size=4000|chunk_overlap=0|section_size=1000|chunk_strategy=fixed|chunker=per-ext-v1|embedder=local|embed_model=")
		want := index.SignatureInput{ChunkSize: 4000, SectionSize: 1000, ChunkStrategy: "fixed", Embedder: "local"}
		if !ok || got != want {
			t.Errorf("ParseSignature(overlap 0) = %+v, %v, want %+v, true", got, ok, want)
		}
	})

	t.Run("a signature that cannot be read", func(t *testing.T) {
		// The three sizes are required, each as a whole number, in the range
		// config.Validate allows the setting it records: chunk_size above 0,
		// chunk_overlap 0..chunk_size-1, section_size 1..8000
		// (internal/config/config.go). So a size of 0 is no size for chunk_size
		// and section_size, while the overlap may be 0 (see above), never
		// below it.
		unreadable := map[string]string{
			"empty":                                   "",
			"no chunk_size":                           "chunk_overlap=200|section_size=1000|chunk_strategy=auto",
			"no chunk_overlap":                        "chunk_size=4000|section_size=1000|chunk_strategy=auto",
			"no section_size":                         "chunk_size=4000|chunk_overlap=200|chunk_strategy=auto",
			"a chunk_size that is not a number":       "chunk_size=big|chunk_overlap=200|section_size=1000|chunk_strategy=auto",
			"a chunk_overlap that is not a number":    "chunk_size=4000|chunk_overlap=many|section_size=1000|chunk_strategy=auto",
			"a section_size that is not a number":     "chunk_size=4000|chunk_overlap=200|section_size=wide|chunk_strategy=auto",
			"a chunk_overlap that is empty":           "chunk_size=4000|chunk_overlap=|section_size=1000|chunk_strategy=auto",
			"a chunk_size that is not a whole number": "chunk_size=4000.5|chunk_overlap=200|section_size=1000|chunk_strategy=auto",
			"a chunk_size of 0":                       "chunk_size=0|chunk_overlap=200|section_size=1000|chunk_strategy=auto",
			"a section_size of 0":                     "chunk_size=4000|chunk_overlap=200|section_size=0|chunk_strategy=auto",
			"a chunk_size below 0":                    "chunk_size=-4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto",
			"a chunk_overlap below 0":                 "chunk_size=4000|chunk_overlap=-1|section_size=1000|chunk_strategy=auto",
			"a section_size below 0":                  "chunk_size=4000|chunk_overlap=200|section_size=-1|chunk_strategy=auto",
		}
		for name, stored := range unreadable {
			if got, ok := index.ParseSignature(stored); ok || got != (index.SignatureInput{}) {
				t.Errorf("ParseSignature(%s) = %+v, %v, want the zero SignatureInput, false", name, got, ok)
			}
		}
	})
}

func TestSignatureChangesReportsSortedFieldNames(t *testing.T) {
	current := defaultInput()

	// Every drifted key is named, sorted, regardless of where it sits in the
	// signature, including keys no setting edits directly.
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

// remoteSignatureConfig is a valid custom-tier remote configuration. Its
// transport values are set so the test can prove they never reach a signature.
func remoteSignatureConfig() *config.Config {
	c := config.Default()
	c.Profile = config.ProfileCustom
	c.Embedder = config.ProviderRemote
	c.EmbedModel = "bge-m3"
	c.EmbedDim = 1024
	c.EmbedDialect = config.EmbedDialectOpenAI
	c.EmbedPrefixQuery = "query: "
	c.EmbedPrefixDocument = "passage: "
	c.EmbedBaseURL = "http://127.0.0.1:1"
	c.EmbedAPIKey = "secret-key"
	return c
}

// A remote model's width and document prefix index-affect the file. Its
// credentials, request dialect and query prefix do not. SaveSettings uses
// this list to decide whether a rebuild is needed.
func TestIndexAffectingChangesCoversRemoteModelAttributes(t *testing.T) {
	before := remoteSignatureConfig()
	cases := []struct {
		name   string
		change func(*config.Config)
		want   string
	}{
		{"dimension", func(c *config.Config) { c.EmbedDim = 768 }, "embed_dim"},
		{"document prefix", func(c *config.Config) { c.EmbedPrefixDocument = "" }, "embed_prefix_document"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			after := before.Clone()
			tc.change(after)
			if got := config.IndexAffectingChanges(before, after); !slices.Contains(got, tc.want) {
				t.Fatalf("IndexAffectingChanges = %v, want %q", got, tc.want)
			}
		})
	}

	// The dialect and the query prefix are request-shape and query-time
	// values. Changing them must not ask for a rebuild.
	dialect := before.Clone()
	dialect.EmbedDialect = config.EmbedDialectCohere
	prefix := before.Clone()
	prefix.EmbedPrefixQuery = ""
	creds := before.Clone()
	creds.EmbedBaseURL = "http://127.0.0.1:2"
	creds.EmbedAPIKey = "another-key"
	for name, after := range map[string]*config.Config{
		"dialect":      dialect,
		"query prefix": prefix,
		"transport":    creds,
	} {
		if got := config.IndexAffectingChanges(before, after); len(got) != 0 {
			t.Fatalf("%s changes were reported as index-affecting: %v", name, got)
		}
	}
}

// The persisted build signature names no remote-only key and never the
// endpoint or the key. Remote model identity lives in the header's embedder
// domain instead, so the engine writer and the host reader always agree.
func TestRemoteIndexSignatureHasNoTransportValues(t *testing.T) {
	cfg := remoteSignatureConfig()
	sig := cfg.IndexSignature()
	for _, want := range []string{"embedder=remote", "embed_model=bge-m3"} {
		if !strings.Contains(sig, want) {
			t.Fatalf("signature %q is missing %q", sig, want)
		}
	}
	for _, forbidden := range []string{
		"embed_dim=", "embed_dialect=", "embed_prefix_query=", "embed_prefix_document=",
		cfg.EmbedBaseURL, cfg.EmbedAPIKey,
	} {
		if strings.Contains(sig, forbidden) {
			t.Fatalf("signature %q contains %q", sig, forbidden)
		}
	}
	// A v0.8.2 header carried the remote-only keys. It must read as current.
	legacy := sig + "|embed_dim=0|embed_dialect=|embed_prefix_query=|embed_prefix_document="
	if got := config.IndexSignatureChanges(legacy, cfg); len(got) != 0 {
		t.Fatalf("a legacy remote header reports %v", got)
	}
}

// The host owns exclude_hidden. It reaches the settings catalog, the build
// signature and the list of fields that ask for a rebuild.
func TestExcludeHiddenIsAHostIndexField(t *testing.T) {
	before, after := config.Default(), config.Default()
	if before.ExcludeHidden {
		t.Fatal("exclude_hidden must default to off")
	}
	if err := after.SetField("exclude_hidden", "on"); err != nil {
		t.Fatalf("SetField: %v", err)
	}
	got, err := after.GetField("exclude_hidden")
	if err != nil || got != true {
		t.Fatalf("GetField = %v, %v, want true", got, err)
	}
	if !slices.Contains(config.IndexAffectingKeys(), "exclude_hidden") {
		t.Fatalf("IndexAffectingKeys = %v, want exclude_hidden", config.IndexAffectingKeys())
	}
	if got := config.IndexAffectingChanges(before, after); !slices.Equal(got, []string{"exclude_hidden"}) {
		t.Fatalf("IndexAffectingChanges = %v, want [exclude_hidden]", got)
	}
	if got := config.IndexSignatureChanges(before.IndexSignature(), after); !slices.Equal(got, []string{"exclude_hidden"}) {
		t.Fatalf("IndexSignatureChanges = %v, want [exclude_hidden]", got)
	}
	if !strings.Contains(after.IndexSignature(), "exclude_hidden=true") {
		t.Fatalf("signature %q is missing exclude_hidden=true", after.IndexSignature())
	}
}
