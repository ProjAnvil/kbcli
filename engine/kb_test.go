package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestKBRootInvalid(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "notes.md")
	writeFile(t, file, "# Notes\n")
	linkToFile := filepath.Join(base, "link")
	symlink(t, file, linkToFile)
	dangling := filepath.Join(base, "dangling")
	symlink(t, filepath.Join(base, "no-such-dir"), dangling)

	tests := []struct {
		name string
		root string
	}{
		{"a root that does not exist", filepath.Join(base, "missing")},
		{"a file", file},
		{"a symlink to a file", linkToFile},
		{"a symlink to nothing", dangling},
		{"an empty root", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := mustOpen(t, Options{})
			res, err := e.resolveKB(KB{ID: "docs", Root: tt.root})
			if res != (resolvedKB{}) {
				t.Errorf("resolveKB(%q) = %+v, want the zero resolvedKB", tt.root, res)
			}
			got := assertError(t, err, CodeKBRootInvalid, "docs")
			if got.Stage != "" {
				t.Errorf("the error names the stage %q, want none (error: %v)", got.Stage, err)
			}
			if got.Cause == nil {
				t.Errorf("the error has no cause; a person needs to know why %q cannot be a root (error: %v)", tt.root, err)
			}
		})
	}
}

func TestResolveKBRootAndIndexPath(t *testing.T) {
	base := t.TempDir()
	root := mkdir(t, filepath.Join(base, "docs"))
	mkdir(t, filepath.Join(base, "elsewhere"))
	e := mustOpen(t, Options{})

	t.Run("the default index path is .kbvec under the root", func(t *testing.T) {
		res, err := e.resolveKB(KB{ID: "docs", Root: root})
		if err != nil {
			t.Fatalf("resolveKB: %v", err)
		}
		want := resolvedKB{ID: "docs", Root: realPath(t, root), IndexPath: filepath.Join(realPath(t, root), ".kbvec")}
		if res != want {
			t.Errorf("resolveKB = %+v, want %+v", res, want)
		}
	})

	t.Run("a relative root is resolved to its absolute path", func(t *testing.T) {
		t.Chdir(base)
		res, err := e.resolveKB(KB{ID: "docs", Root: "docs"})
		if err != nil {
			t.Fatalf("resolveKB: %v", err)
		}
		want := resolvedKB{ID: "docs", Root: realPath(t, root), IndexPath: filepath.Join(realPath(t, root), ".kbvec")}
		if res != want {
			t.Errorf("resolveKB = %+v, want %+v", res, want)
		}
	})

	t.Run("a symlinked root resolves to the real path", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creating a symbolic link needs a privilege or Developer Mode on Windows")
		}
		link := filepath.Join(base, "link")
		symlink(t, root, link)
		res, err := e.resolveKB(KB{ID: "docs", Root: link})
		if err != nil {
			t.Fatalf("resolveKB: %v", err)
		}
		// The index path follows the root: one folder has one .kbvec, whichever
		// of its paths the host names.
		want := resolvedKB{ID: "docs", Root: realPath(t, root), IndexPath: filepath.Join(realPath(t, root), ".kbvec")}
		if res != want {
			t.Errorf("resolveKB = %+v, want %+v", res, want)
		}
	})

	t.Run("an explicit index path is made absolute", func(t *testing.T) {
		// Its parent need not exist yet: Index creates what it needs.
		indexPath := filepath.Join(base, "index", "nested", "docs.kbvec")
		res, err := e.resolveKB(KB{ID: "docs", Root: root, IndexPath: indexPath})
		if err != nil {
			t.Fatalf("resolveKB: %v", err)
		}
		if res.IndexPath != indexPath {
			t.Errorf("IndexPath = %s, want %s", res.IndexPath, indexPath)
		}
		if res.Root != realPath(t, root) {
			t.Errorf("Root = %s, want %s", res.Root, realPath(t, root))
		}
	})

	t.Run("a relative index path is made absolute against the working directory", func(t *testing.T) {
		t.Chdir(base)
		res, err := e.resolveKB(KB{ID: "docs", Root: root, IndexPath: filepath.Join("elsewhere", "docs.kbvec")})
		if err != nil {
			t.Fatalf("resolveKB: %v", err)
		}
		wd, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		if want := filepath.Join(wd, "elsewhere", "docs.kbvec"); res.IndexPath != want {
			t.Errorf("IndexPath = %s, want %s", res.IndexPath, want)
		}
	})
}

func TestDuplicateIDAndOverlap(t *testing.T) {
	t.Run("an ID used twice", func(t *testing.T) {
		kbs := []resolvedKB{
			{ID: "docs", Root: "/kb/a"},
			{ID: "notes", Root: "/kb/b"},
			{ID: "docs", Root: "/kb/c"},
		}
		err := validateKBs(kbs)
		got := assertError(t, err, CodeKBDuplicateID, "docs")
		if got.Stage != "" || got.Cause == nil {
			t.Errorf("error = %+v, want no stage and a cause", got)
		}
	})

	t.Run("a root inside another", func(t *testing.T) {
		kbs := []resolvedKB{
			{ID: "all", Root: "/kb/all"},
			{ID: "docs", Root: "/kb/all/docs"},
		}
		got := assertError(t, validateKBs(kbs), CodeKBOverlap, "docs")
		if got.Cause == nil {
			t.Errorf("the error has no cause; a person needs to know which roots overlap (error: %v)", got)
		}
	})

	t.Run("the root inside another listed first", func(t *testing.T) {
		kbs := []resolvedKB{
			{ID: "docs", Root: "/kb/all/docs"},
			{ID: "all", Root: "/kb/all"},
		}
		assertError(t, validateKBs(kbs), CodeKBOverlap, "docs")
	})

	t.Run("the same root under two IDs", func(t *testing.T) {
		// Without symlinks: the second entry is the one that repeats the first.
		kbs := []resolvedKB{
			{ID: "first", Root: "/kb/all"},
			{ID: "second", Root: "/kb/all"},
		}
		assertError(t, validateKBs(kbs), CodeKBOverlap, "second")
	})

	t.Run("a duplicate ID is reported before an overlap", func(t *testing.T) {
		kbs := []resolvedKB{
			{ID: "docs", Root: "/kb/all"},
			{ID: "all", Root: "/kb/all/notes"},
			{ID: "docs", Root: "/kb/all/notes/deep"},
		}
		assertError(t, validateKBs(kbs), CodeKBDuplicateID, "docs")
	})

	t.Run("siblings and other roots pass", func(t *testing.T) {
		// /kb/a-b and /kb/ab share a prefix with /kb/a but are not inside it.
		kbs := []resolvedKB{
			{ID: "a", Root: "/kb/a"},
			{ID: "a-b", Root: "/kb/a-b"},
			{ID: "ab", Root: "/kb/ab"},
			{ID: "other", Root: "/other/c"},
		}
		if err := validateKBs(kbs); err != nil {
			t.Errorf("validateKBs = %v, want nil", err)
		}
	})

	t.Run("one knowledge base, or none, passes", func(t *testing.T) {
		for _, kbs := range [][]resolvedKB{nil, {{ID: "root", Root: "/"}}} {
			if err := validateKBs(kbs); err != nil {
				t.Errorf("validateKBs(%+v) = %v, want nil", kbs, err)
			}
		}
	})
}

func TestSymlinkAliasIsOverlap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symbolic link needs a privilege or Developer Mode on Windows")
	}
	base := t.TempDir()
	real := mkdir(t, filepath.Join(base, "docs"))
	alias := filepath.Join(base, "alias")
	symlink(t, real, alias)
	e := mustOpen(t, Options{})

	kbs := []KB{{ID: "docs", Root: real}, {ID: "alias", Root: alias}}
	resolved := make([]resolvedKB, 0, len(kbs))
	for _, kb := range kbs {
		res, err := e.resolveKB(kb)
		if err != nil {
			t.Fatalf("resolveKB(%+v): %v", kb, err)
		}
		resolved = append(resolved, res)
	}
	// The two given paths differ; only the resolution makes them one root.
	if want := realPath(t, real); resolved[0].Root != want || resolved[1].Root != want {
		t.Fatalf("roots resolved to %s and %s, want both %s", resolved[0].Root, resolved[1].Root, want)
	}
	assertError(t, validateKBs(resolved), CodeKBOverlap, "alias")
}

// mkdir creates dir and every directory above it, and returns dir.
func mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	return dir
}

// writeFile writes text to path, which need not exist.
func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// symlink makes link point to target.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %s to %s: %v", link, target, err)
	}
}

// realPath returns p with every symbolic link resolved: the form
// resolveKB reports a root in.
func realPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", p, err)
	}
	return resolved
}
