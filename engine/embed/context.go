package embed

import "context"

// ContextEmbedder is an optional capability for providers whose encoding
// crosses a network boundary. It lets the caller cancel and set a deadline.
// Providers without it keep using Embed and EmbedBatch.
type ContextEmbedder interface {
	EmbedContext(ctx context.Context, text string) ([]float32, error)
	EmbedBatchContext(ctx context.Context, texts []string) ([][]float32, error)
}

// ContextEmbedderOf reports whether e supports context-aware encoding.
func ContextEmbedderOf(e Embedder) (ContextEmbedder, bool) {
	ce, ok := e.(ContextEmbedder)
	return ce, ok
}

// EmbedQueryCtx encodes one query with the provider's query-side prefix.
func EmbedQueryCtx(ctx context.Context, e Embedder, text string) ([]float32, error) {
	prefixed := prefixFor(e, true) + text
	if ce, ok := ContextEmbedderOf(e); ok {
		return ce.EmbedContext(ctx, prefixed)
	}
	return e.Embed(prefixed)
}

// EmbedDocumentsCtx encodes several chunk texts with the provider's
// document-side prefix, preserving input order.
func EmbedDocumentsCtx(ctx context.Context, e Embedder, texts []string) ([][]float32, error) {
	p := prefixFor(e, false)
	if p == "" {
		if ce, ok := ContextEmbedderOf(e); ok {
			return ce.EmbedBatchContext(ctx, texts)
		}
		return e.EmbedBatch(texts)
	}
	prefixed := make([]string, len(texts))
	for i, text := range texts {
		prefixed[i] = p + text
	}
	if ce, ok := ContextEmbedderOf(e); ok {
		return ce.EmbedBatchContext(ctx, prefixed)
	}
	return e.EmbedBatch(prefixed)
}
