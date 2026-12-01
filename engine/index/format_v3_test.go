package index

import (
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// TestV3FormatKeepsLineFields extends task 1.4's TestV3RoundTrip and
// TestV1AndV2FilesLoad with the task 5.1 fields: version 3 writes them back
// verbatim, while the version 1 and 2 fixtures decode them as zero.
func TestV3FormatKeepsLineFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.kbvec")
	s := New(newFakeEmbedder(3, "test-v1", nil), "/kb")
	want := []Chunk{
		{ID: "a", Text: "alpha", Body: "A", Source: "a.md", LineStart: 1, LineEnd: 5},
		{ID: "b", Text: "beta", Body: "B", Source: "b.md", LineStart: 7, LineEnd: 9},
	}
	if err := s.Add(want); err != nil {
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
	if len(got) != len(want) {
		t.Fatalf("loaded %d chunks, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].LineStart != want[i].LineStart || got[i].LineEnd != want[i].LineEnd {
			t.Errorf("chunk %d lines = %d-%d, want %d-%d", i, got[i].LineStart, got[i].LineEnd, want[i].LineStart, want[i].LineEnd)
		}
	}

	for _, name := range []string{"v1.kbvec", "v2.kbvec", "v3.kbvec"} {
		older, err := Load(fixture(name), newFakeEmbedder(embed.Dim, "local-v1", nil))
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		for i, c := range older.Chunks() {
			if c.LineStart != 0 || c.LineEnd != 0 {
				t.Errorf("%s chunk %d has lines %d-%d, want the zero range", name, i, c.LineStart, c.LineEnd)
			}
		}
	}
}
