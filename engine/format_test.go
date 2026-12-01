package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// v041Docs are the three Markdown files used to write testdata/v041.kbvec.
// The fixture was built by the v0.4.1 binary with HOME in a temp directory and
// the lite profile; these bytes recreate the exact corpus for the checks.
var v041Docs = map[string]string{
	"alpha.md": "# Alpha\n\nThe alpha passage.\n",
	"beta.md":  "# Beta\n\nThe beta passage.\n",
	"gamma.md": "# Gamma\n\nThe gamma passage.\n",
}

// TestV041IndexLoadsAndIsNotStale pins the upgrade path of spec §13: a file
// written by v0.4.1 loads ready and untagged under the current code, and a
// rebuild writes version 3 with the same chunks plus their line ranges.
func TestV041IndexLoadsAndIsNotStale(t *testing.T) {
	const fixture = "index/testdata/v041.kbvec"
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatalf("read the v0.4.1 fixture: %v", err)
	}
	root := docsDir(t, t.TempDir(), v041Docs)
	oldPath := filepath.Join(root, index.DefaultFileName)
	if err := os.WriteFile(oldPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: "old", Root: root}
	statuses, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Profile: ProfileLite})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(statuses) != 1 {
		t.Fatalf("Status returned %d entries, want 1", len(statuses))
	}
	st := statuses[0]
	if st.State != KBReady {
		t.Errorf("state = %q, want %q", st.State, KBReady)
	}
	if len(st.Index.StaleFields) != 0 {
		t.Errorf("StaleFields = %v, want none", st.Index.StaleFields)
	}
	if st.Index.SourceTag != "" {
		t.Errorf("SourceTag = %q, want empty", st.Index.SourceTag)
	}
	oldHeader, err := index.PeekHeader(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if oldHeader.Version != 2 {
		t.Errorf("fixture header version = %d, want 2", oldHeader.Version)
	}

	newPath := filepath.Join(t.TempDir(), "rebuilt.kbvec")
	if _, err := e.Index(context.Background(), KB{ID: "new", Root: root, IndexPath: newPath}, IndexOptions{Profile: ProfileLite}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	newHeader, err := index.PeekHeader(newPath)
	if err != nil {
		t.Fatal(err)
	}
	if newHeader.Version != index.FileVersion {
		t.Errorf("rebuilt header version = %d, want %d", newHeader.Version, index.FileVersion)
	}
	if newHeader.BuildSignature != oldHeader.BuildSignature {
		t.Errorf("rebuilt signature %q differs from the v0.4.1 signature %q", newHeader.BuildSignature, oldHeader.BuildSignature)
	}

	emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer emb.Close()
	oldStore, err := index.Load(oldPath, emb)
	if err != nil {
		t.Fatalf("load v0.4.1 file: %v", err)
	}
	newStore, err := index.Load(newPath, emb)
	if err != nil {
		t.Fatalf("load rebuilt file: %v", err)
	}
	oldChunks, newChunks := oldStore.Chunks(), newStore.Chunks()
	if len(oldChunks) != len(v041Docs) || len(newChunks) != len(oldChunks) {
		t.Fatalf("chunk counts: old %d, new %d, want %d", len(oldChunks), len(newChunks), len(v041Docs))
	}
	oldIDs := make(map[string]index.Chunk, len(oldChunks))
	for _, c := range oldChunks {
		oldIDs[c.ID] = c
	}
	for i, c := range newChunks {
		old, ok := oldIDs[c.ID]
		if !ok {
			t.Errorf("rebuilt chunk %d has no v0.4.1 ID %q", i, c.ID)
			continue
		}
		if old.Text != c.Text || old.Body != c.Body {
			t.Errorf("chunk %s changed text or body on rebuild", c.ID)
		}
		if old.LineStart != 0 || old.LineEnd != 0 {
			t.Errorf("v0.4.1 chunk %s has lines %d-%d, want the zero range", c.ID, old.LineStart, old.LineEnd)
		}
		if c.LineStart < 1 || c.LineEnd < c.LineStart {
			t.Errorf("rebuilt chunk %s has lines %d-%d, want a 1-based range", c.ID, c.LineStart, c.LineEnd)
		}
	}
}
