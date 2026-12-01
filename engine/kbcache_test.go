package engine

import (
	"context"
	"testing"
	"time"
)

func TestMaxOpenKBsEvictsTheLeastRecentlyUsed(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{MaxOpenKBs: 2})
	roots := []string{
		docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}),
		docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection}),
		docsDir(t, t.TempDir(), map[string]string{"c.md": oneSection}),
	}
	var kbs []KB
	for i, root := range roots {
		kb := KB{ID: string(rune('a' + i)), Root: root}
		kbs = append(kbs, kb)
		if _, err := e.Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
			t.Fatalf("Index: %v", err)
		}
	}
	// A, then B, then C: A is the least recently used of the three.
	for _, kb := range kbs {
		out, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "policy", Profile: ProfileLite})
		if err != nil {
			t.Fatalf("Search %s: %v", kb.ID, err)
		}
		if len(out.Hits) == 0 {
			t.Fatalf("Search %s found no evidence", kb.ID)
		}
	}
	resA, err := e.resolveKB(kbs[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := e.kbs.lookup(resA); got != nil {
		t.Fatal("the least recently used knowledge base is still resident")
	}
	// The next use loads it again from the file and succeeds.
	out, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kbs[0]}, Query: "policy", Profile: ProfileLite})
	if err != nil {
		t.Fatalf("Search after eviction: %v", err)
	}
	if len(out.KBs) != 1 || out.KBs[0].Revision == 0 {
		t.Fatalf("a reloaded knowledge base named no revision: %+v", out.KBs)
	}
}

func TestAJobPinsItsKnowledgeBase(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{MaxOpenKBs: 1, IndexSlots: 2})
	rootA := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	rootB := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	ka, kb := KB{ID: "a", Root: rootA}, KB{ID: "b", Root: rootB}
	indexed(t, e, rootA, "v1")
	done, release := pausedIndex(t, e, ka, PhaseIndexing)
	resA, err := e.resolveKB(ka)
	if err != nil {
		t.Fatal(err)
	}
	other := make(chan error, 1)
	go func() {
		_, err := e.Index(context.Background(), kb, IndexOptions{}, nil)
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Fatalf("Index on the second knowledge base: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the second build did not finish")
	}
	if got := e.kbs.lookup(resA); got == nil {
		t.Fatal("the knowledge base with a job in progress was evicted")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("pinned Index: %v", err)
	}
}
