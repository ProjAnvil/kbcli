package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/index"
)

func TestAcceptanceSearchesDuringIndexAndUpdate(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := t.TempDir()
	files := make(map[string]string, 60)
	for i := 0; i < 60; i++ {
		files[fmt.Sprintf("f%02d.md", i)] = fmt.Sprintf("# Document %d\n\nold evidence number %d\n", i, i)
	}
	root = docsDir(t, root, files)
	kb := KB{ID: kbID, Root: root}

	// Capture what each published revision actually holds, so a search can
	// be judged against that revision rather than against the disk.
	var mu sync.Mutex
	sets := make(map[uint64]map[string]bool)
	testHooks.Lock()
	testHooks.AfterPublish = func(_ resolvedKB, rev *index.Revision) {
		texts := make(map[string]bool)
		for _, c := range rev.Chunks() {
			text := c.Body
			if text == "" {
				text = c.Text
			}
			texts[text] = true
		}
		mu.Lock()
		sets[rev.Num()] = texts
		mu.Unlock()
	}
	testHooks.Unlock()
	t.Cleanup(func() {
		testHooks.Lock()
		testHooks.AfterPublish = nil
		testHooks.Unlock()
	})

	checkSearches := func(name string, searches int) {
		t.Helper()
		results := make(chan error, searches)
		for i := 0; i < searches; i++ {
			go func() {
				out, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "evidence", Profile: ProfileLite})
				if err != nil {
					results <- err
					return
				}
				if len(out.KBs) != 1 || out.KBs[0].Revision == 0 {
					results <- fmt.Errorf("search named no revision: %+v", out.KBs)
					return
				}
				mu.Lock()
				texts, ok := sets[out.KBs[0].Revision]
				mu.Unlock()
				if !ok {
					results <- fmt.Errorf("revision %d was never published", out.KBs[0].Revision)
					return
				}
				for _, hit := range out.Hits {
					if !texts[hit.Text] {
						results <- fmt.Errorf("hit %q is not in revision %d", hit.Text, out.KBs[0].Revision)
						return
					}
				}
				results <- nil
			}()
		}
		deadline := time.After(2 * time.Second)
		for i := 0; i < searches; i++ {
			select {
			case err := <-results:
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			case <-deadline:
				t.Fatalf("%s: a search did not finish within 2s", name)
			}
		}
	}

	if _, err := e.Index(context.Background(), kb, IndexOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	checkSearches("during the initial build", 32)

	// A: a full rebuild with searches running alongside it.
	done, release := pausedIndex(t, e, kb, PhaseIndexing)
	checkSearches("during Index", 32)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Index: %v", err)
	}

	// B: 50 sources change while searches run.
	var names []string
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names[:50] {
		writeFile(t, filepath.Join(root, name), fmt.Sprintf("# Document\n\nnew evidence number %s\n", name))
	}
	releaseUpdate := make(chan struct{})
	enteredUpdate := make(chan struct{})
	var once sync.Once
	updated := make(chan error, 1)
	go func() {
		_, err := e.Update(context.Background(), kb, "", "v2", func(p Progress) {
			if p.Phase == PhaseIndexing {
				once.Do(func() { close(enteredUpdate); <-releaseUpdate })
			}
		})
		updated <- err
	}()
	<-enteredUpdate
	checkSearches("during Update", 32)
	close(releaseUpdate)
	if err := <-updated; err != nil {
		t.Fatalf("Update: %v", err)
	}
}
