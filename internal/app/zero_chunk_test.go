package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/settings"
)

// openForBuild returns an app for a root that holds no vector file yet, with
// its settings file kept away from the developer's real HOME.
func openForBuild(t *testing.T, root string) *App {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	a, err := Open(testConfig(t), root, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return a
}

func TestBuildZeroChunksWritesNoIndex(t *testing.T) {
	dir := t.TempDir()
	// Both files are supported but hold no text: one is empty, the other is
	// whitespace only.
	writeFile(t, filepath.Join(dir, "a.md"), "")
	writeFile(t, filepath.Join(dir, "b.md"), "   \n\t\n")
	a := openForBuild(t, dir)

	n, err := a.Build(context.Background(), dir, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if n != 0 {
		t.Fatalf("indexed %d chunks, want 0", n)
	}
	indexPath := filepath.Join(dir, index.DefaultFileName)
	if _, err := os.Stat(indexPath); err == nil {
		t.Fatalf("a zero-chunk build wrote %s", indexPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s: %v", indexPath, err)
	}
}

func TestBuildFolderWithoutSupportedFilesWritesNoIndex(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "notes.exe"), "MZ\x90\x00not a supported format")
	a := openForBuild(t, dir)

	n, err := a.Build(context.Background(), dir, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if n != 0 {
		t.Fatalf("indexed %d chunks, want 0", n)
	}
	indexPath := filepath.Join(dir, index.DefaultFileName)
	if _, err := os.Stat(indexPath); err == nil {
		t.Fatalf("a zero-chunk build wrote %s", indexPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s: %v", indexPath, err)
	}
}

func TestBuildZeroChunksLeavesAnExistingIndexUntouched(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.md")
	second := filepath.Join(dir, "b.md")
	writeFile(t, first, "# Retry\n\nThe client retries failed requests three times with exponential backoff.\n")
	writeFile(t, second, "# Auth\n\nTokens expire after one hour and must be refreshed.\n")
	a := openForBuild(t, dir)
	indexPath := filepath.Join(dir, index.DefaultFileName)
	if _, err := a.Build(context.Background(), dir, indexPath); err != nil {
		t.Fatalf("Build: %v", err)
	}
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	beforeInfo, err := os.Stat(indexPath)
	if err != nil {
		t.Fatalf("stat index: %v", err)
	}

	// Every source is emptied, so a rebuild has nothing left to index.
	writeFile(t, first, "")
	writeFile(t, second, "")

	n, err := a.Build(context.Background(), dir, indexPath)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if n != 0 {
		t.Fatalf("rebuild indexed %d chunks, want 0", n)
	}
	after, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("the existing index was rewritten: %d bytes before, %d after", len(before), len(after))
	}
	afterInfo, err := os.Stat(indexPath)
	if err != nil {
		t.Fatalf("stat index: %v", err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("the existing index was touched: modified %v, want %v", afterInfo.ModTime(), beforeInfo.ModTime())
	}
}

func TestBuildZeroChunksReportsDoneWithoutSaving(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.md"), "")
	a := openForBuild(t, dir)

	var phases []string
	n, err := a.BuildWithProgress(context.Background(), dir, "", func(p Progress) {
		phases = append(phases, p.Phase)
	})
	if err != nil {
		t.Fatalf("BuildWithProgress: %v", err)
	}
	if n != 0 {
		t.Fatalf("indexed %d chunks, want 0", n)
	}
	if slices.Contains(phases, ProgressSaving) {
		t.Fatalf("a zero-chunk build reported a saving phase (phases: %v)", phases)
	}
	if len(phases) == 0 || phases[len(phases)-1] != ProgressDone {
		t.Fatalf("a zero-chunk build must end with %q (phases: %v)", ProgressDone, phases)
	}
}

func TestBuildZeroChunksKeepsLoadedIndex(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "a.md")
	writeFile(t, doc, "# Retry\n\nThe client retries failed requests three times with exponential backoff.\n")
	a := openForBuild(t, dir)
	built, err := a.Build(context.Background(), dir, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built == 0 || !a.Ready() {
		t.Fatalf("first build produced %d chunks, ready = %v", built, a.Ready())
	}

	// The only source is emptied, so the rebuild has nothing left to index.
	writeFile(t, doc, "")

	n, err := a.Build(context.Background(), dir, "")
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if n != 0 {
		t.Fatalf("rebuild indexed %d chunks, want 0", n)
	}
	if got := a.storeLen(); got != built {
		t.Fatalf("loaded index holds %d chunks after a zero-chunk rebuild, want %d", got, built)
	}
}

func TestBuildZeroChunksStillRecordsWorkspaceSetting(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.md"), "")
	a := openForBuild(t, dir)
	if _, err := a.Build(context.Background(), dir, ""); err != nil {
		t.Fatalf("Build: %v", err)
	}

	st, err := settings.Open()
	if err != nil {
		t.Fatalf("settings.Open: %v", err)
	}
	want := filepath.Join(dir, index.DefaultFileName)
	if got := st.Get(dir).IndexPath; got != want {
		t.Fatalf("workspace index_path = %q, want %q", got, want)
	}
}
