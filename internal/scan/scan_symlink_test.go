package scan

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// assertReportsAgree checks every field of two reports except the two that are
// expected to differ: Root, the path each scan was given, and Elapsed, the time
// each scan took. A field that differs is reported by name.
func assertReportsAgree(t *testing.T, fromLink, fromReal Report) {
	t.Helper()
	linkFields, realFields := reflect.ValueOf(fromLink), reflect.ValueOf(fromReal)
	for i := 0; i < linkFields.NumField(); i++ {
		name := linkFields.Type().Field(i).Name
		if name == "Root" || name == "Elapsed" {
			continue
		}
		a, b := linkFields.Field(i).Interface(), realFields.Field(i).Interface()
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the link gives %v, the real directory %v, want the same", name, a, b)
		}
	}
}

func TestScanFollowsSymlinkedRoot(t *testing.T) {
	base := t.TempDir()
	// The real directory is dot-prefixed on purpose. The scan skips dot-prefixed
	// directories, so only the check that recognises the directory being walked
	// keeps it from skipping its own root. That check must therefore compare
	// against the real directory, not against the symlink that points to it.
	dir := filepath.Join(base, ".docs")
	write(t, filepath.Join(dir, "a.md"), "alpha")
	write(t, filepath.Join(dir, "b.md"), "beta")
	write(t, filepath.Join(dir, "notes.txt"), "notes")
	write(t, filepath.Join(dir, "sub", "c.md"), "gamma")
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	fromLink, err := Scan(link, DefaultLimits())
	if err != nil {
		t.Fatalf("Scan(%s): %v", link, err)
	}
	fromReal, err := Scan(dir, DefaultLimits())
	if err != nil {
		t.Fatalf("Scan(%s): %v", dir, err)
	}

	// The report keeps the path the caller gave, because that is what the
	// command prints.
	if fromLink.Root != link {
		t.Errorf("Root = %s, want the path that was given: %s", fromLink.Root, link)
	}
	// Written out by hand, so that the comparison below cannot pass because
	// both scans are wrong in the same way.
	if fromReal.Files != 4 || fromReal.Dirs != 1 || fromReal.MaxDepth != 2 {
		t.Errorf("real directory: files %d, dirs %d, max depth %d, want 4, 1, 2",
			fromReal.Files, fromReal.Dirs, fromReal.MaxDepth)
	}

	// Field by field the two reports must agree.
	assertReportsAgree(t, fromLink, fromReal)

	// The guards must see the size of the real directory. With a limit that the
	// real directory exceeds, the link needs the second confirmation as well.
	limits := DefaultLimits()
	limits.WarnFiles = 2
	realBig, err := Scan(dir, limits)
	if err != nil {
		t.Fatalf("Scan(%s, WarnFiles %d): %v", dir, limits.WarnFiles, err)
	}
	if !realBig.NeedsSecondConfirm() {
		t.Fatalf("real directory: risk %s with WarnFiles %d, want high", realBig.RiskLabel(), limits.WarnFiles)
	}
	linkBig, err := Scan(link, limits)
	if err != nil {
		t.Fatalf("Scan(%s, WarnFiles %d): %v", link, limits.WarnFiles, err)
	}
	if !linkBig.NeedsSecondConfirm() {
		t.Fatalf("symlinked root: risk %s, want high like the real directory", linkBig.RiskLabel())
	}
}

func TestScanRecognisesProtectedDirectoryThroughSymlink(t *testing.T) {
	// The temporary directory is the home directory for this test, so it is
	// protected; it holds a few supported files. The link to it lives outside.
	home := t.TempDir()
	t.Setenv("HOME", home)
	write(t, filepath.Join(home, "a.md"), "alpha")
	write(t, filepath.Join(home, "b.md"), "beta")
	write(t, filepath.Join(home, "sub", "c.txt"), "gamma")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	fromLink, err := Scan(link, DefaultLimits())
	if err != nil {
		t.Fatalf("Scan(%s): %v", link, err)
	}
	fromReal, err := Scan(home, DefaultLimits())
	if err != nil {
		t.Fatalf("Scan(%s): %v", home, err)
	}

	// Written out by hand, so that the comparison below cannot pass because
	// neither scan noticed that the directory is protected.
	if fromReal.Risk != RiskCritical || !slices.Contains(fromReal.Warnings, "protected:home directory") {
		t.Fatalf("home directory: risk %s, warnings %v, want critical and protected:home directory",
			fromReal.RiskLabel(), fromReal.Warnings)
	}
	if fromLink.Root != link {
		t.Errorf("Root = %s, want the path that was given: %s", fromLink.Root, link)
	}
	assertReportsAgree(t, fromLink, fromReal)
	if fromLink.CanAutoIndex() {
		t.Error("a link to the home directory must not be auto-indexable")
	}
}
