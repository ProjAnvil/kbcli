package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/settings"
)

// batchEmbeddingsServer answers every batch with one vector per input. The
// width is fixed so an index built at one dimension stays queryable after the
// configured dimension changes.
func batchEmbeddingsServer(t *testing.T, width int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode embeddings request: %v", err)
			return
		}
		values := make([]string, width)
		for i := range values {
			values[i] = "0.1"
		}
		vector := "[" + strings.Join(values, ",") + "]"
		items := make([]string, len(req.Input))
		for i := range req.Input {
			items[i] = fmt.Sprintf(`{"index":%d,"embedding":%s}`, i, vector)
		}
		_, _ = w.Write([]byte(`{"data":[` + strings.Join(items, ",") + `]}`))
	}))
}

func remoteIndexConfig(t *testing.T, base string, dim int) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Profile = config.ProfileCustom
	cfg.Embedder = config.ProviderRemote
	cfg.EmbedModel = "bge-m3"
	cfg.EmbedBaseURL = base
	cfg.EmbedAPIKey = "secret-key"
	cfg.EmbedDim = dim
	cfg.EmbedDialect = config.EmbedDialectOpenAI
	cfg.RerankEnabled = false
	cfg.TimeoutSeconds = 5
	return cfg
}

// A dimension change flags a reindex but never destroys the file. The header
// names the model that built it, so the old index stays queryable with its
// recorded dimension while the host now points at a different one.
func TestSaveSettingsFlagsDimDriftAndOldIndexStaysSearchable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	srv := batchEmbeddingsServer(t, 4)
	defer srv.Close()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nalpha beta gamma\n")

	cfg := remoteIndexConfig(t, srv.URL, 4)
	a, err := Open(cfg, root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := a.Build(context.Background(), root, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}

	draft := a.cfg.Clone()
	draft.EmbedDim = 8
	res, err := a.SaveSettings(draft, settings.ModeGlobal, nil)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if !res.ReindexRequired {
		t.Fatal("a dimension drift did not require a reindex")
	}
	found := false
	for _, f := range res.ChangedFields {
		if f == "embed_dim" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ChangedFields = %v, want embed_dim", res.ChangedFields)
	}

	// The old file still answers queries. Its header names dimension 4, so
	// the engine loads that descriptor instead of the new 8-wide one.
	hits, err := a.Search(context.Background(), "alpha", 1)
	if err != nil {
		t.Fatalf("Search the old index: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("the old index returned no hits after a dimension drift")
	}

	// A fresh process, as after a direct config.yaml edit, reports the drift
	// through Status and still searches the old file.
	indexPath := a.IndexPath()
	cfg8 := remoteIndexConfig(t, srv.URL, 8)
	fresh, err := Open(cfg8, root, indexPath)
	if err != nil {
		t.Fatalf("reopen with the new dimension: %v", err)
	}
	stale, fields := fresh.IndexStale()
	if !stale {
		t.Fatal("a fresh open did not report the dimension drift as stale")
	}
	if !strings.Contains(strings.Join(fields, ","), "embed_dim") {
		t.Fatalf("StaleFields = %v, want embed_dim", fields)
	}
	hits, err = fresh.Search(context.Background(), "alpha", 1)
	if err != nil {
		t.Fatalf("Search the old index from a fresh open: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("the old index returned no hits from a fresh open")
	}
}

// Building to a new output path leaves the old file intact. This is the
// "reindex with --out across an embedder change" invariant: the new model
// writes a new file, and the old domain is still readable.
func TestBuildWithOutPreservesOldIndexAcrossEmbedderChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	srv := batchEmbeddingsServer(t, 4)
	defer srv.Close()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nalpha beta gamma\n")
	oldPath := filepath.Join(root, "remote.kbvec")
	newPath := filepath.Join(root, "local.kbvec")

	remoteCfg := remoteIndexConfig(t, srv.URL, 4)
	a, err := Open(remoteCfg, root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := a.Build(context.Background(), root, oldPath); err != nil {
		t.Fatalf("Build remote index: %v", err)
	}
	oldHeader, err := index.PeekHeader(oldPath)
	if err != nil {
		t.Fatalf("read old header: %v", err)
	}
	if oldHeader.Dim != 4 || oldHeader.EmbedderVersion != "remote:bge-m3#d4#v1" {
		t.Fatalf("old header = %+v, want a 4-wide remote domain", oldHeader)
	}

	localCfg := config.Default()
	localCfg.Profile = config.ProfileCustom
	localCfg.RerankEnabled = false
	b, err := Open(localCfg, root, "")
	if err != nil {
		t.Fatalf("Open local config: %v", err)
	}
	if _, err := b.Build(context.Background(), root, newPath); err != nil {
		t.Fatalf("Build local index: %v", err)
	}
	newHeader, err := index.PeekHeader(newPath)
	if err != nil {
		t.Fatalf("read new header: %v", err)
	}
	if newHeader.EmbedderVersion != "local-v1" {
		t.Fatalf("new header domain = %q, want local-v1", newHeader.EmbedderVersion)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("the old index disappeared after the embedder change: %v", err)
	}

	// The old remote index is still searchable with its recorded model.
	oldApp, err := Open(remoteCfg, root, oldPath)
	if err != nil {
		t.Fatalf("reopen the old remote index: %v", err)
	}
	hits, err := oldApp.Search(context.Background(), "alpha", 1)
	if err != nil {
		t.Fatalf("Search the old remote index: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("the old remote index returned no hits")
	}
}

// countingWideEmbedder records every embedding call. It builds a synthetic
// 1024-wide payload for the read-only view test.
type countingWideEmbedder struct {
	width   int
	version string
	calls   int
}

func (e *countingWideEmbedder) Dim() int        { return e.width }
func (e *countingWideEmbedder) Version() string { return e.version }
func (e *countingWideEmbedder) Close() error    { return nil }

func (e *countingWideEmbedder) vec() []float32 {
	v := make([]float32, e.width)
	for i := range v {
		v[i] = float32(i+1) / 100
	}
	return v
}

func (e *countingWideEmbedder) Embed(string) ([]float32, error) {
	e.calls++
	return e.vec(), nil
}

func (e *countingWideEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	e.calls++
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = e.vec()
	}
	return out, nil
}

// The TUI's read-only view must hold vectors of any width. The old path
// loaded a 384-wide local embedder and re-embedded every chunk, which
// silently destroyed a remote index of another width.
func TestOpenRootStoreKeepsVectorsOfAnyWidth(t *testing.T) {
	emb := &countingWideEmbedder{width: 1024, version: "remote:bge-m3#d1024#v1"}
	s := index.New(emb, "/root")
	if err := s.Add([]index.Chunk{
		{ID: "a", Text: "alpha", Body: "A"},
		{ID: "b", Text: "beta", Body: "B"},
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	s.SetSource(index.FileState{Path: "a.md", Size: 1})
	path := filepath.Join(t.TempDir(), "wide.kbvec")
	if err := s.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	emb.calls = 0
	view, err := openRootStore(path, "/root")
	if err != nil {
		t.Fatalf("openRootStore: %v", err)
	}
	if emb.calls != 0 {
		t.Fatalf("openRootStore embedded %d times, want none", emb.calls)
	}
	if view.Len() != 2 {
		t.Fatalf("view holds %d chunks, want 2", view.Len())
	}
	for _, c := range view.Chunks() {
		if len(c.Vector) != 1024 {
			t.Fatalf("chunk %q holds a %d-wide vector, want 1024", c.ID, len(c.Vector))
		}
	}
	if view.EmbedderVersion() != "remote:bge-m3#d1024#v1" {
		t.Fatalf("domain = %q, want the remote domain", view.EmbedderVersion())
	}
	if err := view.Add([]index.Chunk{{ID: "new", Text: "new"}}); err == nil {
		t.Fatal("the read-only view accepted new chunks")
	}
}
