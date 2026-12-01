package index

import (
	"path/filepath"
	"testing"
)

// TestChunkLineRangesRoundTrip pins that the two format fields added in task
// 5.1 are written by Save and read back by Load. A store built by an older
// binary simply decodes them as the zero range; no header version moves.
func TestChunkLineRangesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.kbvec")
	s := New(newFakeEmbedder(3, "test-v1", nil), "/root")
	chunks := []Chunk{
		{ID: "a", Text: "alpha", Body: "A", Source: "a.md", LineStart: 1, LineEnd: 4},
		{ID: "b", Text: "beta", Body: "B", Source: "b.pdf", Page: 2},
	}
	if err := s.Add(chunks); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(path, newFakeEmbedder(3, "test-v1", nil))
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Chunks()
	if len(got) != len(chunks) {
		t.Fatalf("loaded %d chunks, want %d", len(got), len(chunks))
	}
	for i := range chunks {
		if got[i].LineStart != chunks[i].LineStart || got[i].LineEnd != chunks[i].LineEnd {
			t.Errorf("chunk %d lines = %d-%d, want %d-%d", i, got[i].LineStart, got[i].LineEnd, chunks[i].LineStart, chunks[i].LineEnd)
		}
		if got[i].Page != chunks[i].Page {
			t.Errorf("chunk %d page = %d, want %d", i, got[i].Page, chunks[i].Page)
		}
	}
}
