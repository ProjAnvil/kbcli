package model

import (
	"context"
	"net/http"
	"strings"
)

// Fetch provisions one model. It dispatches on spec.Kind and applies the
// options before touching the network.
func Fetch(ctx context.Context, spec Spec, progress func(Progress), opts ...Option) error {
	o := &fetchOptions{baseURL: defaultBaseURL}
	for _, apply := range opts {
		apply(o)
	}
	if o.client == nil {
		o.client = &http.Client{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if progress == nil {
		progress = func(Progress) {}
	}
	switch spec.Kind {
	case Embedder:
		return fetchEmbedder(ctx, spec, o, progress)
	case Reranker:
		return fetchReranker(ctx, spec, o, progress)
	default:
		return unsupportedKind(spec.Kind)
	}
}

// Complete reports whether dir holds every file the spec's kind needs.
func Complete(spec Spec) bool {
	if strings.TrimSpace(spec.Dir) == "" {
		return false
	}
	switch spec.Kind {
	case Embedder:
		return completeEmbedder(spec.Dir)
	case Reranker:
		return completeReranker(spec.Dir)
	}
	return false
}
