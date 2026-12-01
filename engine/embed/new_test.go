package embed

import "context"

// New is the test-only name for the legacy implicit-download constructor.
// Production callers must use Load with explicit LoadOptions; this helper
// keeps the constructor's old tests checking the same loader behaviour.
func New(provider, modelRef string) (Embedder, error) {
	return Load(context.Background(), provider, modelRef, LoadOptions{AllowDownload: true}, nil)
}
