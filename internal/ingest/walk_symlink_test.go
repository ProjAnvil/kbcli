package ingest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// relNames returns each path relative to root, with slash separators.
func relNames(t *testing.T, root string, paths []string) []string {
	t.Helper()
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatalf("Rel(%q, %q): %v", root, p, err)
		}
		names = append(names, filepath.ToSlash(rel))
	}
	return names
}

func TestWalkFollowsSymlinkedRoot(t *testing.T) {
	base := t.TempDir()
	// The real directory is dot-prefixed on purpose. The walk skips dot-prefixed
	// directories, so only the check that recognises the directory being walked
	// keeps it from skipping this one. That check must therefore compare against
	// the real directory, not against the symlink that points to it.
	dir := filepath.Join(base, ".docs")
	writeFile(t, dir, "a.md", []byte("# A\n\nalpha\n"))
	writeFile(t, dir, "sub/b.md", []byte("# B\n\nbeta\n"))
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	opts := DefaultOptions()
	fromReal, err := Walk(dir, opts)
	if err != nil {
		t.Fatalf("Walk(%s): %v", dir, err)
	}
	got, err := Walk(link, opts)
	if err != nil {
		t.Fatalf("Walk(%s): %v", link, err)
	}
	if len(got) != 2 {
		t.Fatalf("symlinked root: got %d paths, want 2 (paths: %v)", len(got), got)
	}
	for _, p := range got {
		if !strings.HasPrefix(p, link+string(filepath.Separator)) {
			t.Errorf("path %q is not under the symlinked root %s", p, link)
		}
	}
	// The symlinked root must list the same files as the real one, each relative
	// to the root it was given. want is written out by hand so the comparison
	// cannot pass just because both walks are wrong in the same way.
	realNames := relNames(t, dir, fromReal)
	linkNames := relNames(t, link, got)
	want := []string{"a.md", "sub/b.md"}
	if !slices.Equal(realNames, want) || !slices.Equal(linkNames, want) {
		t.Errorf("real root lists %v, symlinked root lists %v, want %v", realNames, linkNames, want)
	}
}
