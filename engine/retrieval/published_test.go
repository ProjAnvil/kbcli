package retrieval

import (
	"context"
	"reflect"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// countingSource records how a Run reads its source. It is a fake store with
// a hook in the vector lane, where a test can commit a change mid-Run.
type countingSource struct {
	*fakeStore
	publishes  int
	chunkReads int
	onSearch   func()
}

func (s *countingSource) Published() *index.Revision {
	s.publishes++
	return s.fakeStore.Published()
}

func (s *countingSource) Chunks() []index.Chunk {
	s.chunkReads++
	return s.fakeStore.Chunks()
}

func (s *countingSource) Search(q string, k int) ([]index.Hit, error) {
	hits, err := s.fakeStore.Search(q, k)
	if s.onSearch != nil {
		s.onSearch()
	}
	return hits, err
}

func newCountingSource(chunks []index.Chunk, hits []index.Hit) *countingSource {
	return &countingSource{fakeStore: &fakeStore{chunks: chunks, hits: hits}}
}

func TestRunReadsOneRevision(t *testing.T) {
	chunks := []index.Chunk{
		mkChunk("a", "a.md", "the retry policy expires after one hour", 0),
		mkChunk("b", "b.md", "a cached token must be refreshed", 1),
	}
	hits := []index.Hit{mkHit("a", "a.md", "the retry policy expires after one hour", 0.9)}
	cfg := DefaultSettings()
	cfg.RetrievalMethod = RetrievalHybrid
	cfg.RerankEnabled = false

	base := newCountingSource(chunks, hits)
	r, err := New(Options{Settings: cfg, Sources: []Source{Single(base)}})
	if err != nil {
		t.Fatal(err)
	}
	want, err := r.Run(context.Background(), cfg, Input{Query: "retry policy"})
	if err != nil {
		t.Fatal(err)
	}
	if base.publishes != 1 {
		t.Fatalf("baseline Run called Published %d times, want 1", base.publishes)
	}

	// The change lands after the vector hits have been taken but before the
	// sparse ones. The Run still reads the revision it took at the start.
	changed := newCountingSource(chunks, hits)
	changed.onSearch = func() {
		_ = changed.fakeStore.Add([]index.Chunk{mkChunk("c", "c.md", "policy changed", 2)})
	}
	r2, err := New(Options{Settings: cfg, Sources: []Source{Single(changed)}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r2.Run(context.Background(), cfg, Input{Query: "retry policy"})
	if err != nil {
		t.Fatal(err)
	}
	if changed.publishes != 1 {
		t.Fatalf("Run called Published %d times with a mid-run commit, want 1", changed.publishes)
	}
	if !reflect.DeepEqual(got.Hits, want.Hits) {
		t.Fatalf("a mid-run commit changed the result: %+v, want %+v", got.Hits, want.Hits)
	}
}

func TestFirstSearchAfterAChangeDoesNoDeepCopy(t *testing.T) {
	chunks := []index.Chunk{mkChunk("a", "a.md", "retry policy", 0)}
	hits := []index.Hit{mkHit("a", "a.md", "retry policy", 0.9)}
	src := newCountingSource(chunks, hits)
	cfg := DefaultSettings()
	cfg.RetrievalMethod = RetrievalBM25
	cfg.RerankEnabled = false
	r, err := New(Options{Settings: cfg, Sources: []Source{Single(src)}})
	if err != nil {
		t.Fatal(err)
	}
	_ = src.fakeStore.Add([]index.Chunk{mkChunk("b", "b.md", "new policy", 1)})
	if _, err := r.Run(context.Background(), cfg, Input{Query: "retry"}); err != nil {
		t.Fatal(err)
	}
	if src.chunkReads != 0 {
		t.Fatalf("a Run read Chunks %d times, want 0", src.chunkReads)
	}
}
