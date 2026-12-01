package index

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/sparse"
)

func bm25Chunks() []Chunk {
	return []Chunk{
		{ID: "a", Text: "alpha beta", Body: "alpha beta", Source: "a.md"},
		{ID: "b", Text: "beta gamma", Body: "beta gamma", Source: "b.md"},
		{ID: "c", Text: "gamma delta", Body: "gamma delta", Source: "c.md"},
		{ID: "d", Text: "delta alpha", Body: "delta alpha", Source: "d.md"},
		{ID: "e", Text: "epsilon beta", Body: "epsilon beta", Source: "e.md"},
	}
}

func freshSparseHits(chunks []Chunk, query string) []Hit {
	ix := sparse.New()
	texts := make([]string, 0, len(chunks))
	for _, c := range chunks {
		text := c.Body
		if text == "" {
			text = c.Text
		}
		texts = append(texts, text)
	}
	ix = ix.Add(texts)
	removed := make([]bool, len(texts))
	total := 0
	for _, text := range texts {
		total += len(sparse.Tokenize(text))
	}
	scored := ix.Search(removed, len(texts), total, query, 5, 1.5, 0.75)
	hits := make([]Hit, 0, len(scored))
	for i, s := range scored {
		c := chunks[s.Doc]
		hits = append(hits, Hit{Rank: i + 1, Score: s.Score, Chunk: c})
	}
	return hits
}

func liveChunks(s *store) []Chunk {
	var out []Chunk
	for _, c := range s.Published().Chunks() {
		out = append(out, c)
	}
	return out
}

func TestCompactionEqualsRebuild(t *testing.T) {
	s := New(newFakeEmbedder(3, "v1", nil), "/r").(*store)
	if err := s.Add(bm25Chunks()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"a.md", "b.md", "c.md"} {
		s.DropSource(path)
	}
	if got := s.Published().Sparse("beta", 5, 1.5, 0.75); len(got) == 0 {
		t.Fatal("published sparse index has no live documents")
	}
	st := s.Stage() // more removed slots than live chunks: compacts
	if st.Len() != 2 {
		t.Fatalf("staged chunk count = %d, want 2", st.Len())
	}
	if err := s.Commit(st, filepath.Join(t.TempDir(), ".kbvec")); err != nil {
		t.Fatal(err)
	}
	want := freshSparseHits(liveChunks(s), "beta")
	got := s.Published().Sparse("beta", 5, 1.5, 0.75)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after compaction: got %v, want %v", got, want)
	}
}

func TestBM25PatchEqualsRebuild(t *testing.T) {
	s := New(newFakeEmbedder(3, "v1", nil), "/r").(*store)
	if err := s.Add(bm25Chunks()); err != nil {
		t.Fatal(err)
	}
	s.DropSource("b.md")
	if err := s.Add([]Chunk{{ID: "e", Text: "epsilon alpha", Body: "epsilon alpha", Source: "e.md"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha alpha", Body: "alpha alpha", Source: "a.md"}}); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"alpha", "beta gamma", "delta"} {
		want := freshSparseHits(liveChunks(s), query)
		got := s.Published().Sparse(query, 5, 1.5, 0.75)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("query %q: patched %v, want rebuild %v", query, got, want)
		}
	}
}
