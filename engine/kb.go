package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// indexFileName is the index file a knowledge base holds unless the host
// names another one in KB.IndexPath. It is the same name as
// index.DefaultFileName; this file does not import that package, so a change
// to the one has to be made to the other.
const indexFileName = ".kbvec"

// KB is one knowledge base in kbcli's own shape: a folder with its index
// inside it. The host is authoritative for every path.
type KB struct {
	ID        string // the host's stable name; unique in one request
	Root      string // the folder; the engine resolves symlinks
	IndexPath string // optional; "" = <Root>/.kbvec
}

// resolvedKB is a KB whose paths the engine has resolved: Root is the real
// directory and IndexPath is absolute.
type resolvedKB struct{ ID, Root, IndexPath string }

// resolveKB resolves the paths of kb. Root is evaluated with
// filepath.EvalSymlinks, so a root reached through a symlink is the directory
// it points to; a root that is empty, missing or not a directory is
// KB_ROOT_INVALID and names kb.ID. IndexPath is kb.IndexPath made absolute, or
// .kbvec under the resolved root when the host left it empty. Nothing checks
// that IndexPath exists: Index creates what it needs.
func (e *Engine) resolveKB(kb KB) (resolvedKB, error) {
	if err := e.checkOpen(); err != nil {
		return resolvedKB{}, err
	}
	// An empty root would resolve to the working directory, which is a
	// folder the host never named.
	if kb.Root == "" {
		return resolvedKB{}, &Error{Code: CodeKBRootInvalid, KB: kb.ID, Cause: errors.New("root is empty")}
	}
	abs, err := filepath.Abs(kb.Root)
	if err != nil {
		return resolvedKB{}, rootError(kb, fmt.Errorf("resolve root %q: %w", kb.Root, err))
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return resolvedKB{}, rootError(kb, err)
	}
	fi, err := os.Stat(root)
	if err != nil {
		return resolvedKB{}, rootError(kb, err)
	}
	if !fi.IsDir() {
		return resolvedKB{}, rootError(kb, fmt.Errorf("%s is not a directory", root))
	}

	indexPath := filepath.Join(root, indexFileName)
	if kb.IndexPath != "" {
		indexPath, err = filepath.Abs(kb.IndexPath)
		if err != nil {
			return resolvedKB{}, rootError(kb, fmt.Errorf("resolve index path %q: %w", kb.IndexPath, err))
		}
	}
	return resolvedKB{ID: kb.ID, Root: root, IndexPath: indexPath}, nil
}

// rootError is the KB_ROOT_INVALID error of kb for cause.
func rootError(kb KB, cause error) error {
	return &Error{Code: CodeKBRootInvalid, KB: kb.ID, Cause: cause}
}

// validateKBs checks what one request needs from the knowledge bases it names.
// An ID that names two of them is KB_DUPLICATE_ID. A root that lies inside
// another, or is one directory reached by two paths, is KB_OVERLAP and names
// the knowledge base inside. Every ID is checked before any root is.
func validateKBs(kbs []resolvedKB) error {
	roots := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		if root, used := roots[kb.ID]; used {
			return &Error{
				Code:  CodeKBDuplicateID,
				KB:    kb.ID,
				Cause: fmt.Errorf("ID names both %s and %s", root, kb.Root),
			}
		}
		roots[kb.ID] = kb.Root
	}
	for later := 1; later < len(kbs); later++ {
		for earlier := 0; earlier < later; earlier++ {
			a, b := kbs[earlier], kbs[later]
			var inside, around resolvedKB
			switch {
			case rootContains(a.Root, b.Root):
				inside, around = b, a
			case rootContains(b.Root, a.Root):
				inside, around = a, b
			default:
				continue
			}
			return &Error{
				Code: CodeKBOverlap,
				KB:   inside.ID,
				Cause: fmt.Errorf("root %s is inside, or is the same directory as, %s, the root of %q",
					inside.Root, around.Root, around.ID),
			}
		}
	}
	return nil
}

// rootContains reports whether dir is parent itself or lies inside it. Both
// must be resolved roots: absolute and clean.
func rootContains(parent, dir string) bool {
	rel, err := filepath.Rel(parent, dir)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
