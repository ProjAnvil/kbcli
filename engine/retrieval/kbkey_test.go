package retrieval

import (
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// kbHit is one hit with an explicit knowledge base, for the identity tests.
func kbHit(kb, id string, score float64) index.Hit {
	return index.Hit{
		KB:    kb,
		Score: score,
		Chunk: index.Chunk{ID: id, Body: "body of " + kb + "/" + id},
	}
}

func TestFuseRRFKeepsTheSameIDFromTwoKnowledgeBases(t *testing.T) {
	lists := [][]index.Hit{
		{kbHit("x", "a", 0.9), kbHit("x", "b", 0.8)},
		{kbHit("y", "a", 0.7), kbHit("y", "c", 0.6)},
	}
	out := fuseRRF(lists, []float64{1, 1}, 60)
	if len(out) != 4 {
		t.Fatalf("fused %d hits across two knowledge bases, want 4", len(out))
	}
	seen := make(map[string]int)
	for _, h := range out {
		seen[h.KB+"/"+h.Chunk.ID]++
	}
	for _, pair := range []string{"x/a", "x/b", "y/a", "y/c"} {
		if seen[pair] != 1 {
			t.Errorf("fused hits contain %q %d times, want once", pair, seen[pair])
		}
	}

	same := fuseRRF([][]index.Hit{
		{kbHit("x", "a", 0.9), kbHit("x", "b", 0.8)},
		{kbHit("x", "a", 0.7), kbHit("x", "c", 0.6)},
	}, []float64{1, 1}, 60)
	if len(same) != 3 {
		t.Fatalf("fused %d hits inside one knowledge base, want 3", len(same))
	}
}

func TestMergeDedupeKeysOnThePair(t *testing.T) {
	out := mergeDedupe([][]index.Hit{
		{kbHit("docs", "README.md", 0.9), kbHit("docs", "a.md", 0.8)},
		{kbHit("code", "README.md", 0.7), kbHit("docs", "b.md", 0.6)},
		{kbHit("docs", "README.md", 0.5)},
	})
	if got, want := len(out), 4; got != want {
		t.Fatalf("mergeDedupe kept %d hits, want %d", got, want)
	}
	pairs := make([]string, 0, len(out))
	for _, h := range out {
		pairs = append(pairs, h.KB+"/"+h.Chunk.ID)
		if h.Rank != len(pairs) {
			t.Errorf("hit %q has rank %d, want %d", pairs[len(pairs)-1], h.Rank, len(pairs))
		}
	}
	want := []string{"docs/README.md", "docs/a.md", "code/README.md", "docs/b.md"}
	for i := range want {
		if pairs[i] != want[i] {
			t.Errorf("merged hits = %v, want %v", pairs, want)
		}
	}
}

func TestSortTiesBreakOnKBThenID(t *testing.T) {
	hits := []index.Hit{
		kbHit("b", "a", 0.5),
		kbHit("a", "b", 0.5),
		kbHit("a", "a", 0.5),
	}
	sortByScore(hits)
	want := []string{"a/a", "a/b", "b/a"}
	for i := range want {
		if got := hits[i].KB + "/" + hits[i].Chunk.ID; got != want[i] {
			t.Errorf("sorted hit %d = %q, want %q", i, got, want[i])
		}
	}
	if !lessHit(kbHit("a", "b", 0.9), kbHit("b", "a", 0.8)) {
		t.Fatal("a higher score must sort first")
	}
}
