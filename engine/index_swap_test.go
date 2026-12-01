package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pausedIndex runs an Index in a goroutine and stops it at the named phase
// until release is closed. The returned channel carries the call's result.
func pausedIndex(t *testing.T, e *Engine, kb KB, phase string) (chan error, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := e.Index(context.Background(), kb, IndexOptions{SourceTag: "v2"}, func(p Progress) {
			if p.Phase == phase {
				once.Do(func() {
					close(entered)
					<-release
				})
			}
		})
		done <- err
	}()
	<-entered
	return done, release
}

func searchRevision(t *testing.T, e *Engine, kb KB) uint64 {
	t.Helper()
	out, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "policy", Profile: ProfileLite})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(out.KBs) == 0 || out.KBs[0].Revision == 0 {
		t.Fatalf("Search named no revision: %+v", out.KBs)
	}
	return out.KBs[0].Revision
}

func hasRevisionText(texts []string, want string) bool {
	for _, text := range texts {
		if strings.Contains(text, want) {
			return true
		}
	}
	return false
}

func revisionTexts(t *testing.T, e *Engine, kb KB) []string {
	t.Helper()
	res, err := e.resolveKB(kb)
	if err != nil {
		t.Fatal(err)
	}
	entry := e.kbs.lookup(res)
	if entry == nil || entry.store == nil {
		t.Fatal("the knowledge base has no resident revision")
	}
	var texts []string
	for _, c := range entry.store.Published().Chunks() {
		text := c.Text
		if text == "" {
			text = c.Body
		}
		texts = append(texts, text)
	}
	slices.Sort(texts)
	return texts
}

func TestIndexSwapConcurrentAsksNeverWait(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	before := searchRevision(t, e, kb)
	done, release := pausedIndex(t, e, kb, PhaseIndexing)

	results := make(chan error, 32)
	for i := 0; i < 32; i++ {
		go func() {
			_, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "policy", Profile: ProfileLite})
			results <- err
		}()
	}
	deadline := time.After(2 * time.Second)
	for i := 0; i < 32; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("a search queued behind the build: %v", err)
			}
		case <-deadline:
			t.Fatal("a search did not finish within 2s of the start of the build")
		}
	}
	if got := searchRevision(t, e, kb); got != before {
		t.Fatalf("the old revision moved during the build: %d, want %d", got, before)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}
	if got := searchRevision(t, e, kb); got <= before {
		t.Fatalf("after the swap revision = %d, want more than %d", got, before)
	}
}

func TestIndexKilledBeforeTheRenameKeepsTheOldIndexLive(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	settleFileTime()
	before := stampFile(t, indexPath(root))
	beforeRev := searchRevision(t, e, kb)

	release := make(chan struct{})
	entered := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	done := make(chan error, 1)
	go func() {
		_, err := e.Index(ctx, kb, IndexOptions{SourceTag: "v2"}, func(p Progress) {
			if p.Phase == PhaseIndexing {
				once.Do(func() { close(entered); <-release })
			}
		})
		done <- err
	}()
	<-entered
	cancel()
	close(release)
	assertError(t, <-done, CodeCanceled, kbID)
	if after := stampFile(t, indexPath(root)); after != before {
		t.Fatalf("a canceled Index rewrote the index: before %+v, after %+v", before, after)
	}
	if got := searchRevision(t, e, kb); got != beforeRev {
		t.Fatalf("a canceled Index changed the published revision to %d", got)
	}
	entries, err := os.ReadDir(filepath.Dir(indexPath(root)))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("a canceled Index left a temp file: %s", entry.Name())
		}
	}
}

func TestIndexKilledBetweenRenameAndSwapRestartsOnTheNewFile(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nnew text from the build\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	testHooks.Lock()
	testHooks.BeforeSwap = cancel
	testHooks.Unlock()
	t.Cleanup(func() {
		testHooks.Lock()
		testHooks.BeforeSwap = nil
		testHooks.Unlock()
	})
	info, err := e.Index(ctx, kb, IndexOptions{SourceTag: "v2"}, nil)
	assertZeroInfo(t, info)
	assertError(t, err, CodeCanceled, kbID)

	// A fresh engine reads the file the canceled call wrote: the rename had
	// already happened, so the new index is live for a restart.
	fresh := mustOpen(t, Options{})
	out, err := fresh.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "new text", Profile: ProfileLite})
	if err != nil {
		t.Fatalf("Search after a restart: %v", err)
	}
	if len(out.Hits) == 0 || !strings.Contains(out.Hits[0].Text, "new text") {
		t.Fatalf("the restarted search did not see the new file: %+v", out.Hits)
	}
}

func TestIndexCatchUpReplaysAnUpdate(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	done, release := pausedIndex(t, e, kb, PhaseIndexing)
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nupdated during the build\n")
	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	if err != nil {
		t.Fatalf("Update during a build: %v", err)
	}
	if info.Changed != 1 {
		t.Fatalf("Update during a build changed %d sources, want 1", info.Changed)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}
	texts := revisionTexts(t, e, kb)
	if !hasRevisionText(texts, "updated during the build") {
		t.Fatalf("the published revision lost the Update: %v", texts)
	}
	data, err := os.ReadFile(indexPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "updated during the build") {
		t.Fatal("the file lost the Update replayed during catch-up")
	}
}

func TestIndexCatchUpFindsAChangeMadeDuringTheBuild(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	done, release := pausedIndex(t, e, kb, PhaseIndexing)
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged on disk during the build\n")
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}
	texts := revisionTexts(t, e, kb)
	if !hasRevisionText(texts, "changed on disk during the build") {
		t.Fatalf("the published revision missed the disk change: %v", texts)
	}
}

func TestIndexCatchUpSeesAnUpdateThatLandsAfterCatchUp(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")

	// Stop the build after it has read the sources but before catch-up, then
	// change a source and start an Update. The build's final check sees the
	// change; the Update that follows applies to the swapped revision.
	done, release := pausedIndex(t, e, kb, PhaseSaving)
	writeFile(t, filepath.Join(root, "b.md"), "# B\n\nlanded after catch-up\n")
	updated := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), kb, "", "v3", nil)
		updated <- err
	}()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}
	if err := <-updated; err != nil {
		t.Fatalf("Update after catch-up: %v", err)
	}
	if texts := revisionTexts(t, e, kb); !hasRevisionText(texts, "landed after catch-up") {
		t.Fatalf("the Update that landed after catch-up was lost: %v", texts)
	}
}

func TestOneWriterPerKnowledgeBase(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{IndexSlots: 2})
	rootA := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	rootB := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	ka, kb := KB{ID: "a", Root: rootA}, KB{ID: "b", Root: rootB}
	indexed(t, e, rootA, "v1")
	indexed(t, e, rootB, "v1")

	done, release := pausedIndex(t, e, ka, PhaseIndexing)
	writeFile(t, filepath.Join(rootA, "a.md"), "# A\n\nupdated during the build\n")
	// A build holds the lock only for catch-up and the swap, so an Update
	// applies at once to the published revision and is journaled for it.
	updated := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), ka, "", "v2", nil)
		updated <- err
	}()
	select {
	case err := <-updated:
		if err != nil {
			t.Fatalf("Update during a build: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("an Update waited for the whole build instead of applying to the published revision")
	}
	// A build on another knowledge base has its own lock and its own slot.
	other := make(chan error, 1)
	go func() {
		_, err := e.Index(context.Background(), kb, IndexOptions{}, nil)
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Fatalf("Index on another knowledge base: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("two knowledge bases waited for each other")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}
	if texts := revisionTexts(t, e, ka); !hasRevisionText(texts, "updated during the build") {
		t.Fatalf("the build did not carry the journaled Update: %v", texts)
	}
}

func TestIndexSlotsBoundConcurrentBuilds(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{IndexSlots: 1})
	rootA := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	rootB := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	done, release := pausedIndex(t, e, KB{ID: "a", Root: rootA}, PhaseIndexing)
	if got := loader.count(); got != 1 {
		t.Fatalf("the first build loaded %d embedders, want 1", got)
	}
	second := make(chan error, 1)
	go func() {
		_, err := e.Index(context.Background(), KB{ID: "b", Root: rootB}, IndexOptions{}, nil)
		second <- err
	}()
	select {
	case err := <-second:
		t.Fatalf("the second build started with the only slot taken: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first Index: %v", err)
	}
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("second Index: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the second build never got the slot")
	}
}

func TestFailedWriteLeavesPublishedAndFileEqual(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	settleFileTime()
	before := stampFile(t, indexPath(root))
	beforeRev := searchRevision(t, e, kb)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("occupied"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(blocked, ".kbvec")
	res, err := e.resolveKB(kb)
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.Index(context.Background(), KB{ID: kbID, Root: root, IndexPath: target}, IndexOptions{}, nil)
	assertZeroInfo(t, info)
	if got := assertError(t, err, CodeIndexFailed, kbID); got == nil || got.Cause == nil {
		t.Fatalf("a failed write returned %v, want INDEX_FAILED with a cause", err)
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Fatalf("a failed write changed the index file: %+v, want %+v", after, before)
	}
	if got := searchRevision(t, e, kb); got != beforeRev {
		t.Fatalf("a failed write changed the published revision to %d", got)
	}
	_ = res
}

func TestStatusReportsBuildingAndUpdating(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	done, release := pausedIndex(t, e, kb, PhaseIndexing)
	st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 1 || st[0].State != KBBuilding {
		t.Fatalf("Status during a build = %+v, want building", st)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}

	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged\n")
	gate := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	updated := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), kb, "", "v2", func(p Progress) {
			if p.Phase == PhaseIndexing {
				once.Do(func() { close(entered); <-gate })
			}
		})
		updated <- err
	}()
	<-entered
	st, err = e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 1 || st[0].State != KBUpdating {
		t.Fatalf("Status during an Update = %+v, want updating", st)
	}
	close(gate)
	if err := <-updated; err != nil {
		t.Fatalf("Update: %v", err)
	}
}
