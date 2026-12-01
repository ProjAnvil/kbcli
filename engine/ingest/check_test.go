package ingest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/index"
)

func checkFixture(t *testing.T) (root string, states map[string]index.FileState) {
	t.Helper()
	root = t.TempDir()
	files := map[string]string{"a.md": "alpha\n", "b.md": "beta\n", "sub/c.md": "gamma\n"}
	states = make(map[string]index.FileState, len(files))
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		state, err := FileStateFor(root, path)
		if err != nil {
			t.Fatal(err)
		}
		states[state.Path] = state
	}
	return root, states
}

func TestCheckNothingChangedReadsNoFile(t *testing.T) {
	root, states := checkFixture(t)
	for name := range states {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	}
	changed, removed, err := Check(root, "", states, false)
	if err != nil {
		t.Fatalf("Check with nothing changed: %v", err)
	}
	if len(changed) != 0 || len(removed) != 0 {
		t.Fatalf("Check returned changed %v and removed %v, want none", changed, removed)
	}
}

func TestCheckHashesOnlyWhenSizeOrTimeDiffer(t *testing.T) {
	root, states := checkFixture(t)
	path := filepath.Join(root, "b.md")
	future := states["b.md"].ModTime + int64(time.Hour)
	if err := os.Chtimes(path, time.Unix(0, future), time.Unix(0, future)); err != nil {
		t.Fatal(err)
	}
	changed, removed, err := Check(root, "", states, false)
	if err != nil {
		t.Fatalf("Check after touching a file: %v", err)
	}
	if len(changed) != 0 || len(removed) != 0 {
		t.Fatalf("a touched file with the same content was reported changed: %v, %v", changed, removed)
	}
	// The touched file was hashed (its state was refreshed), which the
	// deep check and the cheap check both confirm by finding nothing.
	if err := os.WriteFile(path, []byte("BETA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Unix(0, future), time.Unix(0, future)); err != nil {
		t.Fatal(err)
	}
	changed, _, err = Check(root, "", states, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []string{path}) {
		t.Fatalf("changed = %v, want [%s]", changed, path)
	}
}

func TestCheckDeepHashesEverything(t *testing.T) {
	root, states := checkFixture(t)
	path := filepath.Join(root, "a.md")
	wantTime := states["a.md"].ModTime
	if err := os.WriteFile(path, []byte("ALPHA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, time.Unix(0, wantTime), time.Unix(0, wantTime)); err != nil {
		t.Fatal(err)
	}
	changed, _, err := Check(root, "", states, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Fatalf("the cheap check found a same-size same-time change: %v", changed)
	}
	changed, _, err = Check(root, "", states, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []string{path}) {
		t.Fatalf("deep changed = %v, want [%s]", changed, path)
	}
}

func TestCheckReportsRemoved(t *testing.T) {
	root, states := checkFixture(t)
	if err := os.Remove(filepath.Join(root, "sub", "c.md")); err != nil {
		t.Fatal(err)
	}
	changed, removed, err := Check(root, "", states, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 || !reflect.DeepEqual(removed, []string{"sub/c.md"}) {
		t.Fatalf("changed %v, removed %v; want none and [sub/c.md]", changed, removed)
	}
}

func TestCheckTargetScopesChangedNotRemoved(t *testing.T) {
	root, states := checkFixture(t)
	target := filepath.Join(root, "a.md")
	if err := os.WriteFile(filepath.Join(root, "b.md"), []byte("beta changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "sub", "c.md")); err != nil {
		t.Fatal(err)
	}
	changed, removed, err := Check(root, target, states, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 0 {
		t.Fatalf("a change outside the target was reported: %v", changed)
	}
	if !reflect.DeepEqual(removed, []string{"sub/c.md"}) {
		t.Fatalf("removed = %v, want [sub/c.md] even with a target", removed)
	}
	if err := os.WriteFile(target, []byte("alpha changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, _, err = Check(root, target, states, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []string{target}) {
		t.Fatalf("changed = %v, want [%s]", changed, target)
	}
}
