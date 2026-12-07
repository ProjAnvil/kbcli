package index

import (
	"context"
	"sync"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// QueryCache shares query vectors across the lanes of one search. Its key is
// the embedder's retrieval domain plus the query text: a domain with several
// knowledge bases embeds one query once, while a different query or a different
// domain stays independent. One search creates one cache. Never share a cache
// between searches, because a query vector is only valid for the descriptors
// that search resolved.
type QueryCache struct {
	mu      sync.Mutex
	vectors map[string][]float32
}

// NewQueryCache returns an empty request-scoped cache.
func NewQueryCache() *QueryCache {
	return &QueryCache{vectors: make(map[string][]float32)}
}

func queryCacheKey(emb embed.Embedder, query string) string {
	return emb.Version() + "\x00" + query
}

// QueryVector embeds query once per (domain, text) pair within cache. A nil
// cache disables sharing and encodes on every call. It prefers the
// context-aware capability, so a remote embedder can be cancelled and given a
// deadline. The lock spans the encode: concurrent lanes of one search wait and
// then read the one vector, so a remote endpoint is called exactly once.
func QueryVector(ctx context.Context, emb embed.Embedder, cache *QueryCache, query string) ([]float32, error) {
	if cache == nil {
		return embed.EmbedQueryCtx(ctx, emb, query)
	}
	key := queryCacheKey(emb, query)
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if v, ok := cache.vectors[key]; ok {
		return append([]float32(nil), v...), nil
	}
	v, err := embed.EmbedQueryCtx(ctx, emb, query)
	if err != nil {
		return nil, err
	}
	cache.vectors[key] = append([]float32(nil), v...)
	return append([]float32(nil), v...), nil
}
