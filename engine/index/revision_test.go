package index

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func TestPublishedRevisionIsImmutable(t *testing.T) {
	emb := newFakeEmbedder(3, "v1", nil)
	s := New(emb, "/r").(*store)
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha", Body: "alpha"}}); err != nil {
		t.Fatal(err)
	}
	s.SetSource(FileState{Path: "a.md", SHA256: "old"})
	rev := s.Published()
	wantLen, wantSources := rev.Len(), rev.Sources()
	wantHits := rev.Sparse("alpha", 3, 1.5, 0.75)

	st := s.Stage()
	if err := st.Add([]Chunk{{ID: "a", Text: "beta", Body: "beta"}}); err != nil {
		t.Fatal(err)
	}
	st.SetSource(FileState{Path: "a.md", SHA256: "new"})
	if err := s.Commit(st, filepath.Join(t.TempDir(), "i.kbvec")); err != nil {
		t.Fatal(err)
	}
	if rev.Len() != wantLen || !reflect.DeepEqual(rev.Sources(), wantSources) {
		t.Fatal("the old revision changed after a commit")
	}
	if got := rev.Sparse("alpha", 3, 1.5, 0.75); !reflect.DeepEqual(got, wantHits) {
		t.Fatalf("the old revision's sparse results changed: %v, want %v", got, wantHits)
	}
	if got := s.Published().Sparse("beta", 3, 1.5, 0.75); len(got) == 0 {
		t.Fatal("the committed revision does not search the new text")
	}
}

func TestRevisionNumbersIncrease(t *testing.T) {
	emb := newFakeEmbedder(3, "v1", nil)
	s := New(emb, "/r").(*store)
	if got := s.Published().Num(); got != 0 {
		t.Fatalf("New revision = %d, want 0", got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "i.kbvec")
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Published().Num(); got != 1 {
		t.Fatalf("after Add revision = %d, want 1", got)
	}
	s.SetSource(FileState{Path: "a.md"})
	if got := s.Published().Num(); got != 1 {
		t.Fatalf("SetSource changed the revision to %d", got)
	}
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path, emb)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.(*store).Published().Num(); got != 1 {
		t.Fatalf("Load revision = %d, want 1", got)
	}
	if err := loaded.Add([]Chunk{{ID: "b", Text: "beta"}}); err != nil {
		t.Fatal(err)
	}
	if got := loaded.(*store).Published().Num(); got != 2 {
		t.Fatalf("after load and Add revision = %d, want 2", got)
	}
}

func TestSearchDoesNotQueueBehindAWriter(t *testing.T) {
	emb := &blockingEmbedder{Embedder: newFakeEmbedder(3, "v1", nil)}
	s := New(emb, "/r").(*store)
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha"}}); err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	emb.arm(block)
	unblocked := make(chan struct{})
	go func() {
		defer close(unblocked)
		st := s.Stage()
		_ = st.Add([]Chunk{{ID: "b", Text: "beta"}})
	}()
	<-emb.entered
	done := make(chan struct{}, 100)
	for i := 0; i < 100; i++ {
		go func() {
			_, _ = s.Search("alpha", 2)
			done <- struct{}{}
		}()
	}
	deadline := time.After(2 * time.Second)
	for i := 0; i < 100; i++ {
		select {
		case <-done:
		case <-deadline:
			t.Fatal("a search queued behind the staged write")
		}
	}
	close(block)
	<-unblocked
}

// blockingEmbedder blocks the first batch an Update stages, while searches
// with other queries keep using the published revision.
type blockingEmbedder struct {
	embed.Embedder
	mu      sync.Mutex
	block   chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (b *blockingEmbedder) arm(block chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.block, b.entered = block, make(chan struct{})
}

func (b *blockingEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	b.mu.Lock()
	block, entered := b.block, b.entered
	b.mu.Unlock()
	if block != nil {
		b.once.Do(func() {
			close(entered)
			<-block
		})
	}
	return b.Embedder.EmbedBatch(texts)
}

func TestCommitWritesThenSwaps(t *testing.T) {
	emb := newFakeEmbedder(3, "v1", nil)
	s := New(emb, "/r").(*store)
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha"}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "i.kbvec")
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rev := s.Published()
	target := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(target, []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := s.Stage()
	if err := st.Add([]Chunk{{ID: "b", Text: "beta"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Commit(st, filepath.Join(target, "i.kbvec")); err == nil {
		t.Fatal("Commit into a file used as a directory succeeded")
	}
	if s.Published() != rev {
		t.Fatal("a failed Commit swapped the published revision")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a failed Commit changed the index file")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("a failed Commit left a temp file: %s", entry.Name())
		}
	}
}

func TestCommitTempNameKeepsTheLeadingDot(t *testing.T) {
	emb := newFakeEmbedder(3, "v1", nil)
	s := New(emb, "/r").(*store)
	if err := s.Add([]Chunk{{ID: "a", Text: "alpha"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), ".kbvec")
	var tmp string
	beforeRename = func(name string) { tmp = name }
	defer func() { beforeRename = nil }()
	if err := s.Commit(s.Stage(), path); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("%s.tmp-%d-", path, os.Getpid())
	if !strings.HasPrefix(tmp, prefix) {
		t.Fatalf("temp file = %q, want prefix %q", tmp, prefix)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("temp file %q still exists", tmp)
	}
}
