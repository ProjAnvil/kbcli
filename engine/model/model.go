// Package model provisions the two local models kbcli uses: the sentence-
// transformer embedder and the aikit cross-encoder reranker. It owns the
// download, integrity and progress code so both the CLI and an engine-only
// host get the same behaviour.
//
// The file layout follows github.com/rostamlabs/rembed/internal/hub
// (Apache-2.0); kbcli is MIT. This is an independent implementation of that
// layout, not a copy of rembed source, and it never uses rembed's Hub path.
package model

import (
	"context"
	"net/http"
	"strings"
)

// Kind selects which downloader layout a Spec uses.
type Kind string

const (
	// Embedder selects a sentence-transformers model.
	Embedder Kind = "embedder"
	// Reranker selects an aikit cross-encoder model.
	Reranker Kind = "reranker"
)

const (
	defaultBaseURL  = "https://huggingface.co"
	defaultEmbedder = "intfloat/multilingual-e5-small"
	defaultReranker = "ms-marco-MiniLM-L-6-v2"
)

// Spec names one model and where it lands. BundleRoot is an optional root of
// bundled offline models; the downloader looks under <BundleRoot>/model/<name>.
type Spec struct {
	Kind       Kind
	Ref        string
	Dir        string
	BundleRoot string
}

// Progress is one checkpoint. Phase is checking, downloading, copying or done.
// Downloaded and Total are per file for the embedder layout and cumulative
// across files for the reranker layout. FilesDone and FilesTotal are set for
// both.
type Progress struct {
	Kind                  Kind
	Phase                 string
	File                  string
	Downloaded, Total     int64
	FilesDone, FilesTotal int
}

// FetchFunc downloads one model. It is the host override seam; nil means the
// built-in Fetch is used.
type FetchFunc func(ctx context.Context, spec Spec, progress func(Progress)) error

type fetchOptions struct {
	baseURL string
	client  *http.Client
}

// Option configures Fetch.
type Option func(*fetchOptions)

// WithBaseURL replaces the Hub host. Tests use it to serve a local fixture.
func WithBaseURL(url string) Option {
	return func(o *fetchOptions) { o.baseURL = strings.TrimRight(strings.TrimSpace(url), "/") }
}

// WithClient replaces the HTTP client. Tests use it to inspect redirects.
func WithClient(c *http.Client) Option {
	return func(o *fetchOptions) { o.client = c }
}

// DefaultRef returns the built-in reference of a kind, or "" for an unknown
// kind.
func DefaultRef(kind Kind) string {
	switch kind {
	case Embedder:
		return defaultEmbedder
	case Reranker:
		return defaultReranker
	}
	return ""
}
