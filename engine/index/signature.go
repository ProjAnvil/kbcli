package index

import (
	"sort"
	"strconv"
	"strings"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// ChunkerVersion is the Porto SPLITTER_VERSION equivalent for the
// per-extension chunker registry. Bump it whenever an ingest Strategy's
// output changes, so every existing .kbvec built with an older chunker is
// reported stale.
//
// It is defined here and re-exported by internal/ingest, not the other way
// round: the build signature seals it into the vector file, and ingest
// imports this package.
const ChunkerVersion = "per-ext-v1"

// SignatureInput is every setting that changes the bytes fed to the embedder,
// and with them the content of an index.
type SignatureInput struct {
	ChunkSize, ChunkOverlap, SectionSize int
	ChunkStrategy                        string
	ExcludeHidden                        bool
	Embedder, EmbedModel                 string
	// Remote model attributes are not part of the persisted signature. The
	// header's embedder domain records the provider, model reference, width
	// and domain version, and staleDescriptorFields compares those values with
	// the descriptor a host configures. The engine that writes a header has no
	// descriptor to put here, so writing these keys made every remote index
	// disagree with its host. The fields remain for source compatibility with
	// hosts that build a SignatureInput themselves.
	EmbedDim                                            int
	EmbedDialect, EmbedPrefixQuery, EmbedPrefixDocument string
}

// Signature is the Porto SPLITTER_VERSION equivalent: a stable, readable
// encoding of the index-affecting settings in in. It is stored in the vector
// file header so a stale index can be detected on load, and so the UI can
// name the exact fields that drifted.
//
// The keys and their order are a persisted contract. An index built by v0.4.1
// carries the first seven keys and, for rembed, embed_domain. Every key added
// since is appended, and only when it is not at its default.
func Signature(in SignatureInput) string {
	parts := []string{
		"chunk_size=" + strconv.Itoa(in.ChunkSize),
		"chunk_overlap=" + strconv.Itoa(in.ChunkOverlap),
		"section_size=" + strconv.Itoa(in.SectionSize),
		"chunk_strategy=" + in.ChunkStrategy,
		"chunker=" + ChunkerVersion,
		"embedder=" + in.Embedder,
		"embed_model=" + in.EmbedModel,
	}
	// The neural embedding domain changes with prefixes and quantization,
	// neither of which is a user setting. Record it only for rembed so local
	// hashing indexes keep their existing signature and are not reported stale.
	if in.Embedder == embed.ProviderRembed {
		parts = append(parts, "embed_domain="+embed.RembedDomainVersion)
	}
	// Remote-only keys are deliberately absent. The header's embedder domain
	// already seals the provider, model reference, width and domain version.
	// Recording them here would make the engine writer (which has no remote
	// descriptor) and the host reader produce different signatures forever.
	// Hidden files were always indexed before this option existed, so an
	// index built without the key means off and must not be reported stale.
	if in.ExcludeHidden {
		parts = append(parts, "exclude_hidden=true")
	}
	return strings.Join(parts, "|")
}

// SignatureChanges compares a stored signature with the settings in in and
// returns the names of the fields that differ, sorted. A legacy empty
// signature reports no change so old index files stay usable. A missing
// exclude_hidden key on either side reads as false.
func SignatureChanges(stored string, in SignatureInput) []string {
	if stored == "" || stored == Signature(in) {
		return nil
	}
	old := parseSignature(stored)
	now := parseSignature(Signature(in))
	// exclude_hidden is written only when it is on, so a missing key means
	// the same as an explicit false.
	for _, sig := range []map[string]string{old, now} {
		if sig["exclude_hidden"] != "true" {
			sig["exclude_hidden"] = "false"
		}
	}
	// Report every differing key, including derived keys such as chunker and
	// embed_domain that have no editable setting. A silent signature change
	// would otherwise leave the TUI unable to name the reason for a rebuild.
	// v0.8.2 and earlier wrote remote-only keys into the header. None of them
	// describes how the index was chunked or embedded: the embedder domain
	// carries that. Drop them from both sides so an old header is not reported
	// stale, and a stale header does not name a field that needs no rebuild.
	for _, key := range []string{"embed_dim", "embed_dialect", "embed_prefix_query", "embed_prefix_document"} {
		delete(old, key)
		delete(now, key)
	}
	keys := make(map[string]struct{}, len(old)+len(now))
	for k := range old {
		keys[k] = struct{}{}
	}
	for k := range now {
		keys[k] = struct{}{}
	}
	var out []string
	for k := range keys {
		if old[k] != now[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// parseSignature splits a signature into its key=value pairs.
func parseSignature(sig string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(sig, "|") {
		k, v, ok := strings.Cut(part, "=")
		if ok {
			out[k] = v
		}
	}
	return out
}

// ParseSignature reads a stored signature back into the settings that
// produced it, for a caller that must chunk the way an index was chunked. It
// is the inverse of Signature for the keys that are settings. The derived
// keys, chunker and embed_domain, are not returned, and neither is a key this
// version does not know, so a signature a later kbcli wrote still reads.
//
// ok is false when the sizes cannot be read, and a caller then falls back to
// its defaults. The three sizes are required, each as a whole number, and each
// must be in the range kbcli's own configuration validation allows the setting
// it records: a chunk_size or section_size of 0 or below is no size, and so is
// an overlap below 0. An overlap of 0 is a value, the one kbcli writes for a
// user who set it to 0. chunk_strategy and exclude_hidden may be absent, as
// both have a default.
func ParseSignature(stored string) (SignatureInput, bool) {
	parts := parseSignature(stored)
	var in SignatureInput
	for _, size := range []struct {
		key string
		to  *int
		min int // the smallest value the setting can take
	}{
		{"chunk_size", &in.ChunkSize, 1},
		{"chunk_overlap", &in.ChunkOverlap, 0},
		{"section_size", &in.SectionSize, 1},
	} {
		raw, present := parts[size.key]
		if !present {
			return SignatureInput{}, false
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < size.min {
			return SignatureInput{}, false
		}
		*size.to = n
	}
	in.ChunkStrategy = parts["chunk_strategy"]
	in.ExcludeHidden = parts["exclude_hidden"] == "true"
	in.Embedder = parts["embedder"]
	in.EmbedModel = parts["embed_model"]
	return in, true
}
