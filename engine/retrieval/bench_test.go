package retrieval

import (
	"context"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/testcorpus"
)

// These benchmarks are the retrieval rows of docs/perf/baselines.md (spec
// §12). They all run over testcorpus: 2,124 chunks, and one op is one search
// or one rerank of one query. Complete is nil everywhere, so no benchmark
// can reach a language model.
//
// Each benchmark runs its op once before the loop and checks the shape of
// the result. For a search, that first run also builds what a build pays
// for once and no later search repeats (the BM25 index and the
// corpus-language cache), and the check turns a silently missing stage into
// a failure instead of a number that measures the wrong pipeline.
//
// The pro benchmarks need the neural model. They skip unless
// KBCLI_BENCH_MODEL_ROOT names a cache root that already holds it, and they
// never download it (see testcorpus.RequireModelRoot).

// liteConfig is the out-of-the-box profile: hash embedder, hybrid
// retrieval, no reranking.
func liteConfig() Settings {
	return DefaultSettings()
}

// proConfig is the pro profile's retrieval settings: hybrid retrieval over
// a pool of 50 candidates, reranked by local_maxsim through the neural
// embedder. Every value is written out, because a retriever applies no
// profile: these are the values the pro profile forces on a configuration.
func proConfig() Settings {
	cfg := DefaultSettings()
	cfg.Embedder = embed.ProviderRembed
	cfg.RerankEnabled = true
	cfg.RerankType = RerankLocalMaxSim
	cfg.CandidateK = 50
	cfg.BM25TopK = 50
	return cfg
}

// newBenchRetriever builds the corpus into a store with emb, returns a
// retriever over it with cfg's settings, and has already run one search: that
// one must return wantHits. Setup is outside the benchmark loop, so it is
// not measured.
//
// The retriever gets emb as well as the store, as app.install passes it:
// local_maxsim reranks through the embedder it is given, and without one it
// fails open to the hits it was handed.
func newBenchRetriever(b *testing.B, emb embed.Embedder, cfg Settings, wantHits int) Retriever {
	b.Helper()
	st := index.New(emb, testcorpus.Root)
	if err := testcorpus.AddTo(st, testcorpus.Seed); err != nil {
		b.Fatal(err)
	}
	r, err := New(Options{Settings: cfg, Sources: []Source{Single(st)}, Embedder: emb})
	if err != nil {
		b.Fatal(err)
	}
	hits, err := r.Search(context.Background(), testcorpus.Queries()[0], 0)
	if err != nil {
		b.Fatal(err)
	}
	if len(hits) != wantHits {
		b.Fatalf("a search returned %d hits, want %d: the pipeline did not run as configured", len(hits), wantHits)
	}
	return r
}

// BenchmarkLiteHybridSearch is one hybrid search over the corpus built with
// the hash embedder: vector and BM25 lanes fused by RRF, no reranking.
func BenchmarkLiteHybridSearch(b *testing.B) {
	emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = emb.Close() })
	cfg := liteConfig()
	// Nothing truncates before TopK in the lite profile.
	r := newBenchRetriever(b, emb, cfg, cfg.TopK)

	queries := testcorpus.Queries()
	ctx := context.Background()
	for i := 0; b.Loop(); i++ {
		if _, err := r.Search(ctx, queries[i%len(queries)], 0); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkProLocalMaxSimRerank is the rerank step alone: 50 candidates
// through local_maxsim for one query. Every candidate costs one token-level
// forward pass of the neural model, which is the cost a cache of per-chunk
// token vectors would remove.
func BenchmarkProLocalMaxSimRerank(b *testing.B) {
	testcorpus.RequireModelRoot(b)
	emb, err := embed.Load(context.Background(), embed.ProviderRembed, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = emb.Close() })
	cfg := proConfig()

	// The candidates are spread evenly over the corpus, so both languages
	// are reranked in the proportions the corpus holds them.
	all := testcorpus.Chunks(testcorpus.Seed)
	hits := make([]index.Hit, cfg.CandidateK)
	for i := range hits {
		hits[i] = index.Hit{Rank: i + 1, Chunk: all[i*len(all)/len(hits)]}
	}
	queries := testcorpus.Queries()
	ctx := context.Background()
	// localMaxSimRerank reports its own errors, unlike rerankHits, which
	// falls open to the hits it was given.
	out, err := localMaxSimRerank(ctx, queries[0], hits, cfg, emb)
	if err != nil {
		b.Fatal(err)
	}
	if len(out) != len(hits) {
		b.Fatalf("the rerank returned %d hits, want %d", len(out), len(hits))
	}

	for i := 0; b.Loop(); i++ {
		if _, err := localMaxSimRerank(ctx, queries[i%len(queries)], hits, cfg, emb); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkProHybridSearch is one hybrid search over the corpus built with
// the neural embedder, reranked by local_maxsim: the pro profile's pipeline
// for a question.
func BenchmarkProHybridSearch(b *testing.B) {
	testcorpus.RequireModelRoot(b)
	emb, err := embed.Load(context.Background(), embed.ProviderRembed, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = emb.Close() })
	cfg := proConfig()
	// local_maxsim keeps RerankTopN hits. A rerank that failed would fall
	// open and leave TopK of them, so the count proves the reranker ran.
	r := newBenchRetriever(b, emb, cfg, cfg.RerankTopN)

	queries := testcorpus.Queries()
	ctx := context.Background()
	for i := 0; b.Loop(); i++ {
		if _, err := r.Search(ctx, queries[i%len(queries)], 0); err != nil {
			b.Fatal(err)
		}
	}
}
