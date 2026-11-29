package index

import (
	"sort"
	"strconv"
	"strings"

	"github.com/ProjAnvil/kbcli/internal/embed"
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
// ok is false when the settings cannot be read: an empty signature, which a
// version-1 file carries; one without a chunk_size that is a number; or one
// whose chunk_overlap or section_size, where it has them, is no number. A
// caller then falls back to its defaults.
func ParseSignature(stored string) (SignatureInput, bool) {
	parts := parseSignature(stored)
	size, err := strconv.Atoi(parts["chunk_size"])
	if err != nil {
		return SignatureInput{}, false
	}
	in := SignatureInput{
		ChunkSize:     size,
		ChunkStrategy: parts["chunk_strategy"],
		ExcludeHidden: parts["exclude_hidden"] == "true",
		Embedder:      parts["embedder"],
		EmbedModel:    parts["embed_model"],
	}
	for _, key := range []struct {
		name string
		to   *int
	}{
		{"chunk_overlap", &in.ChunkOverlap},
		{"section_size", &in.SectionSize},
	} {
		raw, present := parts[key.name]
		if !present {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return SignatureInput{}, false
		}
		*key.to = n
	}
	return in, true
}
