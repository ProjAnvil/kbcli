package model

import "strings"

// approxEmbedderBytes is the pinned multilingual E5 tree size. The embedder
// layout has no exact size pins, so the hint stays approximate.
const approxEmbedderBytes = 450 << 20

// KnownDownloadBytes reports the download size of a built-in model. It returns
// false for custom references, whose size kbcli does not know in advance.
func KnownDownloadBytes(kind Kind, ref string) (int64, bool) {
	switch kind {
	case Embedder:
		if normalizeRef(ref) == DefaultRef(Embedder) {
			return approxEmbedderBytes, true
		}
	case Reranker:
		if normalizeRef(ref) == DefaultRef(Reranker) {
			return rerankTotalBytes, true
		}
	}
	return 0, false
}

func normalizeRef(ref string) string {
	if ref == "" {
		return ""
	}
	return strings.TrimPrefix(ref, "hf:")
}
