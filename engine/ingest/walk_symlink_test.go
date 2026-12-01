package ingest

import (
	"errors"
	"io/fs"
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

func TestWalkSymlinkedRootErrorNamesGivenRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not make a directory inaccessible for root")
	}
	cases := []struct {
		name string
		// lock makes one entry of the tree inaccessible and returns its path
		// relative to the root, which the error must name.
		lock func(t *testing.T, dir string) string
	}{
		{"unreadable subdirectory", func(t *testing.T, dir string) string {
			if err := os.Chmod(filepath.Join(dir, "sub"), 0); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			return "sub"
		}},
		// Readable but not executable: the walk lists the directory, and then
		// the stat of the file inside it fails.
		{"file that cannot be stat'ed", func(t *testing.T, dir string) string {
			if err := os.Chmod(filepath.Join(dir, "sub"), 0o644); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			return filepath.Join("sub", "b.md")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "docs")
			writeFile(t, dir, "a.md", []byte("# A\n\nalpha\n"))
			writeFile(t, dir, "sub/b.md", []byte("# B\n\nbeta\n"))
			locked := tc.lock(t, dir)
			// Put the mode back before t.TempDir removes the tree, or that
			// removal fails.
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "sub"), 0o755) })
			link := filepath.Join(base, "link")
			if err := os.Symlink(dir, link); err != nil {
				t.Fatalf("symlink: %v", err)
			}
			resolved, err := filepath.EvalSymlinks(link)
			if err != nil {
				t.Fatalf("EvalSymlinks(%s): %v", link, err)
			}

			_, err = Walk(link, DefaultOptions())
			if err == nil {
				t.Fatal("Walk on a symlinked root with an inaccessible entry must fail")
			}
			msg := err.Error()
			if !strings.Contains(msg, filepath.Join(link, locked)) {
				t.Errorf("error does not name %s under the root that was given (%s): %s", locked, link, msg)
			}
			if strings.Contains(msg, resolved) {
				t.Errorf("error names the resolved directory %s, not the root that was given %s: %s", resolved, link, msg)
			}
			if !errors.Is(err, fs.ErrPermission) {
				t.Errorf("error no longer wraps fs.ErrPermission: %v", err)
			}
		})
	}
}
