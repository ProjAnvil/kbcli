package embed

import "strings"

// newForProvider is the body of New. New predates Load and keeps what it has
// always done: a missing model may be downloaded, and the cache is rembed's
// own. Load takes both decisions as arguments.
func newForProvider(provider, modelRef string) (Embedder, error) {
	return Load(provider, modelRef, LoadOptions{AllowDownload: true})
}

// resolveRembedRef trims the model reference and falls back to the default
// when it is empty. rembed.Load performs the remaining validation of the ref
// shape, so no duplicated validation lives here.
func resolveRembedRef(modelRef string) string {
	ref := strings.TrimSpace(modelRef)
	if ref == "" {
		return DefaultRembedRef
	}
	return ref
}
