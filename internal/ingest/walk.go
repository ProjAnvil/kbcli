package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ProjAnvil/kbcli/internal/index"
)

const (
	defaultChunkSize    = 600
	defaultMaxFileBytes = 20 << 20
	defaultMaxPDFPages  = 500
)

// supportedExtList returns every extension the package can ingest. A fresh slice
// avoids exposing shared mutable state to callers.
func supportedExtList() []string {
	return []string{
		".md", ".markdown", ".mdx", ".txt", ".text",
		".csv", ".html", ".htm", ".pdf", ".docx",
	}
}

// defaultExcludeDirs returns the generated/build directories skipped by default.
func defaultExcludeDirs() []string {
	return []string{
		".git", "node_modules", "vendor", "dist", ".idea",
		".vscode", "__pycache__", "target", "build",
	}
}

func defaultOptions() Options {
	// SectionSize is intentionally left at zero: sectionSize(opts) falls back
	// to chunkSize(opts), so DefaultOptions() keeps the legacy split sizes while
	// still opting into the auto per-extension strategy registry.
	return Options{
		ChunkSize:     defaultChunkSize,
		ChunkOverlap:  0,
		IncludeExt:    supportedExtList(),
		ExcludeDir:    defaultExcludeDirs(),
		MaxFileBytes:  defaultMaxFileBytes,
		MaxPDFPages:   defaultMaxPDFPages,
		ChunkStrategy: StrategyAuto,
	}
}

// chunkSize returns the effective chunk size, falling back to the default when
// Options carries no positive value (e.g. a zero-value Options).
func chunkSize(opts Options) int {
	if opts.ChunkSize > 0 {
		return opts.ChunkSize
	}
	return defaultChunkSize
}

// maxPDFPages returns the effective page cap with a sane default.
func maxPDFPages(opts Options) int {
	if opts.MaxPDFPages > 0 {
		return opts.MaxPDFPages
	}
	return defaultMaxPDFPages
}

// walk lists supported files under root as sorted absolute paths. It always
// skips dot-prefixed directories, the configured exclusion directories, the
// vector index file itself, and files larger than MaxFileBytes; with
// ExcludeHidden set it skips dot-prefixed files too. A root that is a symbolic
// link is followed; the paths returned, and those named in errors, start with
// the root as it was given.
func walk(root string, opts Options) ([]string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve root %q: %w", root, err)
	}
	// filepath.WalkDir lstats its root, so a symlink to a directory is reported
	// as a non-directory and nothing under it is visited: indexing through a
	// symlink used to find zero files and still exit successfully. Walk the real
	// directory instead. When the root cannot be resolved (a missing directory,
	// say) WalkDir reports it, so its error is not duplicated here.
	walkRoot := absRoot
	resolved, err := filepath.EvalSymlinks(absRoot)
	if err == nil && resolved != absRoot {
		walkRoot = resolved
	}

	include := opts.IncludeExt
	if len(include) == 0 {
		include = supportedExtList()
	}
	includeSet := make(map[string]struct{}, len(include))
	for _, e := range include {
		includeSet[strings.ToLower(e)] = struct{}{}
	}

	exclude := opts.ExcludeDir
	if len(exclude) == 0 {
		exclude = defaultExcludeDirs()
	}
	excludeSet := make(map[string]struct{}, len(exclude))
	for _, d := range exclude {
		excludeSet[d] = struct{}{}
	}

	var paths []string
	walkErr := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == walkRoot {
				return nil // never skip the walk root itself
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if _, bad := excludeSet[name]; bad {
				return filepath.SkipDir
			}
			return nil
		}
		// A dot-prefixed directory is never walked, so only a file is left
		// for the option to decide.
		if opts.ExcludeHidden && strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if d.Name() == index.DefaultFileName {
			return nil // never index the vector file itself
		}
		if _, ok := includeSet[strings.ToLower(filepath.Ext(p))]; !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			// The message is formatted here, so the path is moved to the root
			// the caller gave now; the rewrite after the walk cannot reach it.
			p = underRoot(walkRoot, absRoot, p)
			return fmt.Errorf("stat %q: %w", p, errUnderRoot(walkRoot, absRoot, err))
		}
		if opts.MaxFileBytes > 0 && info.Size() > opts.MaxFileBytes {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk %q: %w", root, errUnderRoot(walkRoot, absRoot, walkErr))
	}
	// Callers were given absRoot, not the directory on the other side of a
	// symlink, so every path goes back under absRoot. That keeps the source paths
	// relPath records for each chunk relative to the root the caller passed,
	// instead of a path that climbs out of that root through the symlink.
	if walkRoot != absRoot {
		for i, p := range paths {
			paths[i] = underRoot(walkRoot, absRoot, p)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// underRoot returns p, a path under the directory that was walked, as the same
// path under the root the caller gave. A path that cannot be placed under
// walked is returned unchanged.
func underRoot(walked, given, p string) string {
	if walked == given {
		return p
	}
	rel, err := filepath.Rel(walked, p)
	if err != nil {
		return p
	}
	return filepath.Join(given, rel)
}

// errUnderRoot is underRoot for the path an error names. filepath.WalkDir
// reports the directory it visited, which is the one behind a symlink; a user
// who passed the symlink should see the symlink in the message. *fs.PathError is
// the type the walk fails with; any other error is returned as it is.
func errUnderRoot(walked, given string, err error) error {
	pathErr, ok := err.(*fs.PathError)
	if !ok || walked == given {
		return err
	}
	return &fs.PathError{Op: pathErr.Op, Path: underRoot(walked, given, pathErr.Path), Err: pathErr.Err}
}

// relPath returns path relative to root with slash separators, tolerating
// either absolute or relative inputs.
func relPath(root, path string) string {
	r, err := filepath.Abs(root)
	if err != nil {
		r = root
	}
	p, err := filepath.Abs(path)
	if err != nil {
		p = path
	}
	rel, err := filepath.Rel(r, p)
	if err != nil {
		rel = filepath.Base(p)
	}
	return filepath.ToSlash(rel)
}

// stateFromData builds a FileState from already-read content, so chunkFile can
// hash once and reuse the bytes for parsing instead of reading/hashing twice.
func stateFromData(root, path string, data []byte, info os.FileInfo) index.FileState {
	sum := sha256.Sum256(data)
	return index.FileState{
		Path:    relPath(root, path),
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
		SHA256:  hex.EncodeToString(sum[:]),
	}
}

func fileStateFor(root, path string) (index.FileState, error) {
	info, err := os.Stat(path)
	if err != nil {
		return index.FileState{}, fmt.Errorf("stat %q: %w", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return index.FileState{}, fmt.Errorf("read %q: %w", path, err)
	}
	return stateFromData(root, path, data, info), nil
}
