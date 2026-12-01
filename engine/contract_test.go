package engine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
)

// TestHostOperationContract walks the operations a host performs in order:
// open, index, status, search, ask, update, a stale check, a second search, a
// rebuild, and close. It is the smallest whole-path proof the CLI and the TUI
// need before their own suites run.
func TestHostOperationContract(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	first := write("a.md", "# Retry\n\nThe client retries failed requests three times with exponential backoff.\n")
	write("b.md", "# Auth\n\nTokens expire after one hour and must be refreshed.\n")
	write("c.md", "# Cache\n\nCached answers are kept for ten minutes before they expire.\n")

	e, err := engine.Open(engine.Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	kb := engine.KB{ID: filepath.Base(root), Root: root}
	indexOpts := engine.IndexOptions{Profile: engine.ProfileLite}

	// 1. Index the folder.
	built, err := e.Index(ctx, kb, indexOpts, nil)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if built.Files != 3 || built.Chunks <= 0 {
		t.Fatalf("Index reported %d files and %d chunks, want 3 and some", built.Files, built.Chunks)
	}

	// 2. A fresh index is ready with nothing changed on disk.
	status, err := e.Status(ctx, []engine.KB{kb}, engine.StatusRequest{Profile: engine.ProfileLite})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(status) != 1 || status[0].State != engine.KBReady || len(status[0].Changed) != 0 || len(status[0].Removed) != 0 {
		t.Fatalf("Status = %+v, want one ready knowledge base with no changes", status)
	}

	// 3. Search returns two ranked hits.
	found, err := e.Search(ctx, engine.SearchRequest{
		KBs: []engine.KB{kb}, Query: "retry backoff", Profile: engine.ProfileLite,
		Options: engine.QueryOptions{TopK: 2}, Policy: engine.PolicyLenient,
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(found.Hits) != 2 || found.Hits[0].Rank != 1 || found.Hits[1].Rank != 2 || found.Hits[0].Score < found.Hits[1].Score {
		t.Fatalf("Search hits = %+v, want two ranked hits", found.Hits)
	}

	// 4. Ask answers from the evidence, in citation order.
	asked, err := e.Ask(ctx, engine.AskRequest{
		KBs: []engine.KB{kb}, Question: "How many retries?", Profile: engine.ProfileLite,
		Model: enginetest.NewModel().Default("three retries"), Options: engine.QueryOptions{IntentMode: engine.IntentOff}, Policy: engine.PolicyLenient,
	}, engine.Hooks{})
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if asked.Status != engine.StatusAnswered || asked.Answer != "three retries" || len(asked.Hits) == 0 {
		t.Fatalf("Ask = %+v, want an answered question with evidence", asked)
	}
	numbers, all := engine.NewLedger().Register(asked.Hits)
	for i, n := range numbers {
		if n != i+1 || all[i] != asked.Hits[i] {
			t.Fatalf("ledger numbers = %v, want 1..%d in citation order", numbers, len(asked.Hits))
		}
	}

	// 5. One changed file and one new file: Update reports both.
	if err := os.WriteFile(first, []byte("# Retry\n\nRetries now stop after two attempts.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write("d.md", "# Limits\n\nRate limits are per tenant, not per user.\n")
	updated, err := e.Update(ctx, kb, "", "", nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Changed != 2 {
		t.Fatalf("Update changed %d files, want 2", updated.Changed)
	}

	// 6. A different chunk size makes the index stale and names the field.
	status, err = e.Status(ctx, []engine.KB{kb}, engine.StatusRequest{
		Profile: engine.ProfileLite,
		Ingest:  &engine.IngestOptions{ChunkSize: 500},
	})
	if err != nil {
		t.Fatalf("Status after a setting change: %v", err)
	}
	if len(status) != 1 || status[0].State != engine.KBStale || !slices.Equal(status[0].Index.StaleFields, []string{"chunk_size"}) {
		t.Fatalf("Status = %+v, want stale with only chunk_size", status)
	}

	// 7. Different query-time options search the same index without making it
	// stale: only build settings can invalidate it.
	found, err = e.Search(ctx, engine.SearchRequest{
		KBs: []engine.KB{kb}, Query: "retry", Profile: engine.ProfileLite,
		Options: engine.QueryOptions{TopK: 1}, Policy: engine.PolicyLenient,
	})
	if err != nil {
		t.Fatalf("Search with one hit: %v", err)
	}
	if len(found.Hits) != 1 || len(found.KBs) != 1 || len(found.KBs[0].StaleFields) != 0 {
		t.Fatalf("Search = %+v, want one hit and no stale fields", found)
	}

	// 8. Rebuilding with the requested settings clears the stale state.
	if _, err := e.Index(ctx, kb, engine.IndexOptions{
		Profile: engine.ProfileLite,
		Ingest:  &engine.IngestOptions{ChunkSize: 500},
	}, nil); err != nil {
		t.Fatalf("second Index: %v", err)
	}
	status, err = e.Status(ctx, []engine.KB{kb}, engine.StatusRequest{
		Profile: engine.ProfileLite,
		Ingest:  &engine.IngestOptions{ChunkSize: 500},
	})
	if err != nil {
		t.Fatalf("Status after the rebuild: %v", err)
	}
	if len(status) != 1 || status[0].State != engine.KBReady || len(status[0].Index.StaleFields) != 0 {
		t.Fatalf("Status = %+v, want ready with no stale fields", status)
	}

	// 9. Every operation is refused after Close, including a second Close.
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertClosed := func(name string, err error) {
		t.Helper()
		var got *engine.Error
		if !errors.As(err, &got) || got.Code != engine.CodeEngineClosed {
			t.Errorf("%s after Close = %v, want ENGINE_CLOSED", name, err)
		}
	}
	_, err = e.Index(ctx, kb, indexOpts, nil)
	assertClosed("Index", err)
	_, err = e.Update(ctx, kb, "", "", nil)
	assertClosed("Update", err)
	_, err = e.Status(ctx, []engine.KB{kb}, engine.StatusRequest{})
	assertClosed("Status", err)
	_, err = e.Search(ctx, engine.SearchRequest{KBs: []engine.KB{kb}, Query: "x"})
	assertClosed("Search", err)
	_, err = e.Ask(ctx, engine.AskRequest{KBs: []engine.KB{kb}, Question: "x", Model: enginetest.NewModel()}, engine.Hooks{})
	assertClosed("Ask", err)
	if err := e.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
