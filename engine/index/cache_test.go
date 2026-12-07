package index

import (
	"context"
	"sync"
	"testing"
)

// countingEmbedder records how many times it encodes. It implements the
// context capability, so the cache path can be exercised end to end.
type countingEmbedder struct {
	mu      sync.Mutex
	dim     int
	version string
	calls   int
	texts   []string
	ctxSeen bool
}

func (c *countingEmbedder) Dim() int        { return c.dim }
func (c *countingEmbedder) Version() string { return c.version }
func (c *countingEmbedder) Close() error    { return nil }

func (c *countingEmbedder) vector() []float32 {
	v := make([]float32, c.dim)
	for i := range v {
		v[i] = float32(i) / float32(c.dim)
	}
	return v
}

func (c *countingEmbedder) Embed(text string) ([]float32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.texts = append(c.texts, text)
	return c.vector(), nil
}

func (c *countingEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		v, err := c.Embed(texts[i])
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (c *countingEmbedder) EmbedContext(ctx context.Context, text string) ([]float32, error) {
	c.mu.Lock()
	if ctx != nil {
		c.ctxSeen = true
	}
	c.mu.Unlock()
	return c.Embed(text)
}

func (c *countingEmbedder) EmbedBatchContext(ctx context.Context, texts []string) ([][]float32, error) {
	return c.EmbedBatch(texts)
}

func (c *countingEmbedder) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *countingEmbedder) sawContext() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ctxSeen
}

// One cache embeds a given (domain, query) pair once. A different query and a
// different domain each take their own embedding. A nil cache shares nothing.
func TestQueryVectorCachesByDomainAndQuery(t *testing.T) {
	emb := &countingEmbedder{dim: 4, version: "remote:bge#d1024#v1"}
	other := &countingEmbedder{dim: 4, version: "remote:bge#d768#v1"}
	cache := NewQueryCache()
	ctx := context.Background()

	if _, err := QueryVector(ctx, emb, cache, "alpha"); err != nil {
		t.Fatalf("first QueryVector: %v", err)
	}
	if _, err := QueryVector(ctx, emb, cache, "alpha"); err != nil {
		t.Fatalf("second QueryVector: %v", err)
	}
	if got := emb.count(); got != 1 {
		t.Fatalf("same domain and query embedded %d times, want 1", got)
	}
	if _, err := QueryVector(ctx, emb, cache, "beta"); err != nil {
		t.Fatalf("different query: %v", err)
	}
	if got := emb.count(); got != 2 {
		t.Fatalf("two queries embedded %d times, want 2", got)
	}
	if _, err := QueryVector(ctx, other, cache, "alpha"); err != nil {
		t.Fatalf("other domain: %v", err)
	}
	if got := other.count(); got != 1 {
		t.Fatalf("other domain embedded %d times, want 1", got)
	}
	if _, err := QueryVector(ctx, emb, nil, "alpha"); err != nil {
		t.Fatalf("nil cache: %v", err)
	}
	if got := emb.count(); got != 3 {
		t.Fatalf("nil cache embedded %d times, want 3", got)
	}
	if !emb.sawContext() {
		t.Fatal("QueryVector did not use the context-aware embedder")
	}
}

// A domain with several knowledge bases embeds the query once: two revisions
// share one request-scoped cache. This is the multi-KB case the cache exists for.
func TestVectorCtxSharesQueryVectorAcrossRevisions(t *testing.T) {
	emb := &countingEmbedder{dim: 4, version: "remote:bge#d1024#v1"}
	revA := NewRevision([]Chunk{{ID: "a", Body: "alpha", Vector: []float32{1, 0, 0, 0}}})
	revB := NewRevision([]Chunk{{ID: "b", Body: "beta", Vector: []float32{0, 1, 0, 0}}})
	cache := NewQueryCache()
	ctx := context.Background()

	if _, err := revA.VectorCtx(ctx, cache, emb, "shared", 5); err != nil {
		t.Fatalf("VectorCtx A: %v", err)
	}
	if _, err := revB.VectorCtx(ctx, cache, emb, "shared", 5); err != nil {
		t.Fatalf("VectorCtx B: %v", err)
	}
	if got := emb.count(); got != 1 {
		t.Fatalf("two revisions embedded the query %d times, want 1", got)
	}
	// The old Vector signature keeps working and does not need a cache.
	if _, err := revA.Vector(emb, "shared", 5); err != nil {
		t.Fatalf("Vector: %v", err)
	}
	if got := emb.count(); got != 2 {
		t.Fatalf("uncached Vector embedded %d times total, want 2", got)
	}
}
