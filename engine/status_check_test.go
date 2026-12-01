package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/index"
)

func TestStatusNothingChangedOpensNoSourceFile(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	for _, name := range []string{"a.md", "b.md"} {
		path := filepath.Join(root, name)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	}
	st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatalf("Status with nothing changed: %v", err)
	}
	if len(st) != 1 || st[0].State != KBReady || st[0].Changed != nil || st[0].Removed != nil {
		t.Fatalf("Status = %+v, want one ready knowledge base with no changes", st)
	}
}

func TestStatusDeepFindsSameSizeSameMtimeChange(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	path := filepath.Join(root, "a.md")
	_, _, sources, err := index.ReadPayload(indexPath(root))
	if err != nil {
		t.Fatal(err)
	}
	wantTime := time.Unix(0, sources[0].ModTime)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", len(oneSection))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}
	cheap, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cheap) != 1 || cheap[0].Changed != nil {
		t.Fatalf("the cheap check found a same-size same-time change: %+v", cheap)
	}
	deep, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(deep) != 1 || !slices.Equal(deep[0].Changed, []string{"a.md"}) {
		t.Fatalf("deep Status = %+v, want Changed [a.md]", deep)
	}
}

func TestStatusReportsChangedAndRemoved(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged\n")
	if err := os.Remove(filepath.Join(root, "b.md")); err != nil {
		t.Fatal(err)
	}
	st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(st) != 1 || st[0].State != KBReady {
		t.Fatalf("Status = %+v, want one ready knowledge base", st)
	}
	if !slices.Equal(st[0].Changed, []string{"a.md"}) || !slices.Equal(st[0].Removed, []string{"b.md"}) {
		t.Fatalf("Changed %v, Removed %v; want [a.md] and [b.md]", st[0].Changed, st[0].Removed)
	}
}

func TestStatusDeepNamesAnUnreadableFile(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	path := filepath.Join(root, "a.md")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	res, err := e.resolveKB(kb)
	if err != nil {
		t.Fatal(err)
	}
	want, _, _, err := indexOptionsFor(IndexOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, sources, err := readPayload(indexPath(root))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = e.changesOnDisk(context.Background(), res, want, sources, true)
	if err == nil || !strings.Contains(err.Error(), "a.md") {
		t.Fatalf("the deep check error = %v, want one naming a.md", err)
	}
	st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 1 || st[0].State != KBFailed {
		t.Fatalf("deep Status = %+v, want a failed knowledge base", st)
	}
}

func TestStatusDoesNotLoadTheEmbedder(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	calls := loader.count()
	if _, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Deep: true}); err != nil {
		t.Fatal(err)
	}
	if got := loader.count(); got != calls {
		t.Fatalf("Status called the embedder loader %d more times", got-calls)
	}
}

func TestStatusColdKnowledgeBaseReadsTheIndexOnce(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	real := readPayload
	reads := 0
	readPayload = func(path string) (index.Header, []index.Chunk, []index.FileState, error) {
		reads++
		return real(path)
	}
	t.Cleanup(func() { readPayload = real })
	for i := 0; i < 2; i++ {
		if _, err := e.Status(context.Background(), []KB{kb}, StatusRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 {
		t.Fatalf("two Status calls read the index %d times, want 1", reads)
	}
}
