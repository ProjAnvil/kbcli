package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// touchFile advances a file's modification time without changing its bytes,
// so the cheap check has a reason to hash it.
func touchFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	future := info.ModTime().Add(2 * time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateNothingToApplyWritesNothing(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	settleFileTime()
	before := stampFile(t, indexPath(root))
	calls := loader.count()
	var log progressLog

	info, err := e.Update(context.Background(), kb, "", "v1", log.report)
	if err != nil {
		t.Fatalf("Update with nothing to apply: %v", err)
	}
	if info.Changed != 0 || info.Removed != 0 {
		t.Fatalf("Update returned Changed %d and Removed %d, want 0 and 0", info.Changed, info.Removed)
	}
	after := stampFile(t, indexPath(root))
	if after != before {
		t.Fatalf("Update rewrote the index: before %+v, after %+v", before, after)
	}
	if got := loader.count(); got != calls {
		t.Fatalf("Update loaded the embedder %d more times with nothing to apply", got-calls)
	}
	if slices.Contains(log.phases(), PhaseSaving) {
		t.Fatalf("Update reported saving with nothing to apply: %v", log.phases())
	}
	entries, err := os.ReadDir(filepath.Dir(indexPath(root)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("a no-op Update left a temp file: %s", entry.Name())
		}
	}
}

func TestUpdateRecordsNewSourceTag(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged\n")

	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if info.SourceTag != "v2" || info.Changed != 1 {
		t.Fatalf("Update returned tag %q, Changed %d; want v2 and 1", info.SourceTag, info.Changed)
	}
	if got := peek(t, indexPath(root)).SourceTag; got != "v2" {
		t.Fatalf("the file records tag %q, want v2", got)
	}
}

func TestUpdateIsAtomicAcrossSources(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := t.TempDir()
	files := make(map[string]string, 50)
	for i := 0; i < 50; i++ {
		files[fmt.Sprintf("f%02d.md", i)] = fmt.Sprintf("# File\n\nold text %d\n", i)
	}
	root = docsDir(t, root, files)
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	res, err := e.resolveKB(kb)
	if err != nil {
		t.Fatal(err)
	}
	store := func() *index.Revision { return e.kbs.lookup(res).store.Published() }
	for name := range files {
		writeFile(t, filepath.Join(root, name), strings.ReplaceAll(files[name], "old text", "new text"))
	}

	done := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), kb, "", "v2", nil)
		done <- err
	}()
	deadline := time.After(10 * time.Second)
	snapshots := 0
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			if snapshots == 0 {
				t.Fatal("no snapshot was read during the Update")
			}
			final := store().Chunks()
			for _, c := range final {
				if !strings.Contains(c.Body, "new text") {
					t.Fatalf("the committed revision still holds %q", c.Body)
				}
			}
			return
		default:
			chunks := store().Chunks()
			snapshots++
			old, mixed := 0, false
			for _, c := range chunks {
				hasOld := strings.Contains(c.Body, "old text")
				hasNew := strings.Contains(c.Body, "new text")
				if hasOld && hasNew {
					mixed = true
				}
				if hasOld {
					old++
				}
			}
			if mixed || (old != 0 && old != len(chunks)) {
				t.Fatalf("a snapshot mixes revisions: %d old of %d chunks", old, len(chunks))
			}
		case <-deadline:
			t.Fatal("Update did not finish")
		}
	}
}

func TestUpdateUsesTheRecordedIngestOptions(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	opts := IndexOptions{SourceTag: "v1", Ingest: &IngestOptions{
		ChunkSize: 500, ChunkOverlap: Int(0), SectionSize: 500, ChunkStrategy: "fixed",
	}}
	if _, err := e.Index(context.Background(), kb, opts, nil); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 2600)
	writeFile(t, filepath.Join(root, "new.md"), long)

	if _, err := e.Update(context.Background(), kb, "", "v2", nil); err != nil {
		t.Fatalf("Update: %v", err)
	}
	_, chunks := readIndex(t, indexPath(root))
	for _, group := range chunks {
		for _, c := range group {
			if c.Source != "new.md" {
				continue
			}
			if len(c.Text) > 600 || len(c.Text) < 400 {
				t.Fatalf("new file was chunked at %d characters, want 500 not 4000", len(c.Text))
			}
			return
		}
	}
	t.Fatal("no chunks were indexed for the new file")
}

func TestUpdateCanceledLeavesNoTempFile(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	settleFileTime()
	before := stampFile(t, indexPath(root))
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\ncancelled\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := e.Update(ctx, kb, "", "v2", func(p Progress) {
		if p.Phase == PhaseIndexing {
			cancel()
		}
	})
	if got := assertError(t, err, CodeCanceled, kbID); got == nil {
		t.Fatal("a cancellation during indexing was not CANCELED")
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Fatalf("a canceled Update changed the index file: %+v, want %+v", after, before)
	}
	entries, err := os.ReadDir(filepath.Dir(indexPath(root)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("a canceled Update left a temp file: %s", entry.Name())
		}
	}
}

func TestUpdateDoesNotHoldTheEmbedderExclusively(t *testing.T) {
	emb := &gatedEmbedder{Embedder: newTrackedEmbedder()}
	stubLoader(t, func(loadCall) (embed.Embedder, error) { return emb, nil })
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged while embedding\n")
	release := make(chan struct{})
	emb.arm(release)

	done := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), kb, "", "v2", nil)
		done <- err
	}()
	<-emb.entered
	results := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.Search(context.Background(), SearchRequest{
				KBs: []KB{kb}, Query: "a", Profile: ProfileLite,
			})
			results <- err
		}()
	}
	go func() { wg.Wait(); close(results) }()
	deadline := time.After(2 * time.Second)
	for err := range results {
		select {
		case <-deadline:
			t.Fatal("a search queued behind the Update's embedding")
		default:
		}
		if err != nil {
			t.Fatalf("search during Update: %v", err)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Update: %v", err)
	}
}

// gatedEmbedder blocks document embedding while an Update is in flight. Query
// embedding stays free, so a search that waits on the Update's model is caught.
type gatedEmbedder struct {
	embed.Embedder
	mu      sync.Mutex
	block   chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (g *gatedEmbedder) arm(block chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.block, g.entered = block, make(chan struct{})
}

func (g *gatedEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	g.mu.Lock()
	block, entered := g.block, g.entered
	g.mu.Unlock()
	if block != nil {
		g.once.Do(func() {
			close(entered)
			<-block
		})
	}
	return g.Embedder.EmbedBatch(texts)
}
