package ingest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// Check lists supported files that differ from the recorded states and
// recorded files that are no longer on disk. target is "" (the whole root) or
// one path: it scopes the changed list only. Removed files are always looked
// for under the whole root, as Update has always done.
//
// A file is read and hashed only when its size or modification time differs
// from the recorded state, or when deep is true. With nothing changed that is
// one stat per supported file and no file is opened. changed holds absolute
// paths; removed holds relative, slash-separated paths.
func Check(root, target string, sources map[string]index.FileState, deep bool) ([]string, []string, error) {
	_, changed, removed, err := CheckWithPaths(root, target, sources, deep, FileStateFor)
	return changed, removed, err
}

// CheckWith is Check with the state reader supplied by the caller. The engine
// passes its own seam so tests can stand in for a file that vanishes or
// becomes unreadable between the walk and the read.
func CheckWith(root, target string, sources map[string]index.FileState, deep bool, stateFor func(string, string) (index.FileState, error), opts ...Options) ([]string, []string, error) {
	_, changed, removed, err := CheckWithPaths(root, target, sources, deep, stateFor, opts...)
	return changed, removed, err
}

// CheckWithPaths is CheckWith with the walked paths as they were when the
// check ran. A writer uses them to report the same file sequence as an Update
// that walks after reading the header.
func CheckWithPaths(root, target string, sources map[string]index.FileState, deep bool, stateFor func(string, string) (index.FileState, error), opts ...Options) ([]string, []string, []string, error) {
	options := DefaultOptions()
	if len(opts) > 0 {
		options = opts[0]
	}
	paths, err := checkPaths(root, target, options)
	if err != nil {
		return nil, nil, nil, err
	}
	known := make(map[string]index.FileState, len(sources))
	for path, state := range sources {
		known[path] = state
	}
	var changed []string
	for _, p := range paths {
		info, err := os.Stat(p)
		if errors.Is(err, os.ErrNotExist) {
			// Gone since the walk listed it: nothing to apply, and a state
			// still held here lets the removed pass name it below.
			continue
		}
		if err != nil {
			return nil, nil, nil, fmt.Errorf("check stat %s: %w", p, err)
		}
		rel := relPath(root, p)
		prev, held := known[rel]
		delete(known, rel)
		// Size and modification time are recorded with every source; when
		// they agree there is no reason to open the file.
		if held && !deep && prev.Size == info.Size() && prev.ModTime == info.ModTime().UnixNano() {
			continue
		}
		state, err := stateFor(root, p)
		if errors.Is(err, os.ErrNotExist) {
			// Gone between the walk and its read: restore the state so the
			// removal pass drops what the index still holds of it.
			if held {
				known[rel] = prev
			}
			continue
		}
		if err != nil {
			return nil, nil, nil, fmt.Errorf("check read %s: %w", p, err)
		}
		if !held || prev.SHA256 != state.SHA256 || prev.Size != state.Size {
			changed = append(changed, p)
		}
	}
	var removed []string
	for rel := range known {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Stat(full); errors.Is(err, os.ErrNotExist) {
			removed = append(removed, rel)
		} else if err != nil {
			return nil, nil, nil, fmt.Errorf("check stat %s: %w", full, err)
		}
	}
	slices.Sort(changed)
	slices.Sort(removed)
	return paths, changed, removed, nil
}

// checkPaths resolves target to the absolute paths to check. A relative
// target is relative to root, never to the working directory. A target that
// points at a symlinked path inside root is accepted, as Update accepts it.
func checkPaths(root, target string, opts Options) ([]string, error) {
	if strings.TrimSpace(target) == "" {
		return walk(root, opts)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return nil, fmt.Errorf("resolve target %q: %w", target, err)
	}
	if !filepath.IsAbs(target) {
		abs, err = filepath.Abs(filepath.Join(root, target))
		if err != nil {
			return nil, fmt.Errorf("resolve target %q: %w", target, err)
		}
	}
	if !withinRoot(root, abs) {
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("target %q: %w", target, err)
		}
		if !withinRoot(root, real) {
			return nil, fmt.Errorf("target %q is outside the knowledge base %s", target, root)
		}
		abs = real
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("target %q: %w", target, err)
	}
	if info.IsDir() {
		return walk(abs, opts)
	}
	if filepath.Base(abs) == index.DefaultFileName || !Supports(abs) {
		return nil, nil
	}
	return []string{abs}, nil
}

func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
