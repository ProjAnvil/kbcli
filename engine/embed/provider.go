package embed

import "strings"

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
