package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildSymlinkedRootIndexesSameChunkCount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	base := t.TempDir()
	dir := filepath.Join(base, "docs")
	writeFile(t, filepath.Join(dir, "a.md"), "# A\n\nalpha beta gamma\n")
	writeFile(t, filepath.Join(dir, "sub", "b.md"), "# B\n\ndelta epsilon zeta\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	a, err := Open(testConfig(t), dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	fromLink, err := a.Build(context.Background(), link, "")
	if err != nil {
		t.Fatalf("Build(symlinked root): %v", err)
	}
	fromDir, err := a.Build(context.Background(), dir, "")
	if err != nil {
		t.Fatalf("Build(real root): %v", err)
	}
	if fromLink != 2 {
		t.Fatalf("symlinked root: got %d chunks, want 2", fromLink)
	}
	if fromDir != fromLink {
		t.Fatalf("real root indexed %d chunks, symlinked root %d, want the same count", fromDir, fromLink)
	}
}
