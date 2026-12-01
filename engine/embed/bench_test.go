package embed_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/testcorpus"
)

// These benchmarks are the embedding and model-load rows of
// docs/perf/baselines.md (spec §12). The pro ones need the neural model:
// they skip unless KBCLI_BENCH_MODEL_ROOT names a cache root that already
// holds it, and they never download it (see testcorpus.RequireModelRoot).

// BenchmarkProIndexBuild is one full pro build per op: a fresh store, every
// chunk of the corpus embedded through the neural model (which is what Add
// does, one document at a time, as a build is), and the index file written.
// The model is loaded once, before the loop, and is not part of the time.
func BenchmarkProIndexBuild(b *testing.B) {
	testcorpus.RequireModelRoot(b)
	emb, err := embed.Load(context.Background(), embed.ProviderRembed, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = emb.Close() })
	path := filepath.Join(b.TempDir(), "index.kbvec")

	var st index.Store
	for b.Loop() {
		st = index.New(emb, testcorpus.Root)
		if err := testcorpus.AddTo(st, testcorpus.Seed); err != nil {
			b.Fatal(err)
		}
		if err := st.Save(path); err != nil {
			b.Fatal(err)
		}
	}
	if st.Len() != testcorpus.ChunkCount {
		b.Fatalf("the last build indexed %d chunks, want %d", st.Len(), testcorpus.ChunkCount)
	}
	// The rate spec §12 quotes: chunks embedded per second of a build.
	b.ReportMetric(float64(testcorpus.ChunkCount)*float64(b.N)/b.Elapsed().Seconds(), "chunks/s")
}

// BenchmarkLiteModelLoad is one load of the hash embedder per op, plus its
// Close. The hash embedder holds no resources, so this is construction only.
func BenchmarkLiteModelLoad(b *testing.B) {
	for b.Loop() {
		emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{AllowDownload: true}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if err := emb.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkProModelLoad is one load of the neural model per op, plus its
// Close: reading the weights and quantizing them to int8. The files are in
// the operating system's page cache after the first load, so this is the
// warm load a second process pays.
func BenchmarkProModelLoad(b *testing.B) {
	testcorpus.RequireModelRoot(b)
	for b.Loop() {
		emb, err := embed.Load(context.Background(), embed.ProviderRembed, "", embed.LoadOptions{AllowDownload: true}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if err := emb.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
