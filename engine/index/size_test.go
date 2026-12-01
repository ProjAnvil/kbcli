package index_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/testcorpus"
)

// Ruling P4: this test asserts a sane bound and logs what it measured.
//
// A chunk is one 384-float32 vector plus its text, so a healthy file costs a
// few KiB per chunk. Below 1 KiB the vectors or the text went missing; above
// 64 KiB the format is carrying something it should not.
const (
	minBytesPerChunk = 1 << 10
	maxBytesPerChunk = 64 << 10
)

// The build signature config.Default() records in an index header, one per
// profile. A build always writes one, so the files measured here carry it
// too.
const (
	liteBuildSignature = "chunk_size=4000|chunk_overlap=200|" +
		"section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model="
	proBuildSignature = "chunk_size=4000|chunk_overlap=200|" +
		"section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=rembed|embed_model=|embed_domain=v2"
)

// TestIndexBytesPerChunk records how many bytes of index file one chunk costs,
// once for the hash embedder of the lite profile and once for the neural
// embedder of the pro profile. Every Update rewrites the whole file of its
// knowledge base, so this is the write a small change pays for. It is the
// "Update rewrite" row of docs/perf/baselines.md.
func TestIndexBytesPerChunk(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		checkIndexBytesPerChunk(t, embed.ProviderLocal, liteBuildSignature)
	})
	// The neural embedder needs the model, which is never downloaded here:
	// this skips unless KBCLI_BENCH_MODEL_ROOT names a local copy of it.
	t.Run("rembed", func(t *testing.T) {
		testcorpus.RequireModelRoot(t)
		checkIndexBytesPerChunk(t, embed.ProviderRembed, proBuildSignature)
	})
}

// checkIndexBytesPerChunk builds the corpus with provider's embedder, saves
// the index, and asserts and logs its bytes per chunk.
func checkIndexBytesPerChunk(t *testing.T, provider, buildSignature string) {
	t.Helper()
	emb, err := embed.Load(context.Background(), provider, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = emb.Close() })

	st := index.New(emb, testcorpus.Root)
	if err := testcorpus.AddTo(st, testcorpus.Seed); err != nil {
		t.Fatal(err)
	}
	st.SetBuildSignature(buildSignature)
	chunks := st.Len()
	if chunks != testcorpus.ChunkCount {
		t.Fatalf("indexed %d chunks, want %d", chunks, testcorpus.ChunkCount)
	}

	path := filepath.Join(t.TempDir(), index.DefaultFileName)
	if err := st.Save(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	perChunk := float64(info.Size()) / float64(chunks)
	t.Logf("%s index of %d chunks is %d bytes: %.0f bytes per chunk", provider, chunks, info.Size(), perChunk)

	if perChunk < minBytesPerChunk || perChunk > maxBytesPerChunk {
		t.Fatalf("%s: bytes per chunk = %.0f, want %d..%d", provider, perChunk, minBytesPerChunk, maxBytesPerChunk)
	}
}
