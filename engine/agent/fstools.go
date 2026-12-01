package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	coretools "github.com/projanvil/langchain-golang/core/tools"
)

// Bounds for the read-only workspace tools. They keep a single tool call from
// flooding the prompt or walking an unbounded tree.
const (
	fsMaxEntries     = 200
	fsMaxReadBytes   = 64 << 10
	fsMaxGrepMatches = 100
	fsMaxWalkFiles   = 20000
	fsMaxLineRunes   = 240
)

// Root is one folder the file tools may read. ID is the knowledge base's name
// when several roots are in play; with one root it is ignored and every path
// is bare and relative to that root.
type Root struct {
	ID   string
	Path string
}

type fsRoot struct {
	id   string
	path string // resolved, absolute
}

// errFSDenied marks a file tool call rejected by FSDeny. reportedTools turns
// it into a "denied" tool event; the error itself becomes the error result
// the model receives in place of the file's content.
var errFSDenied = errors.New("path is denied by FSDeny")

// fsDenyFragments normalizes FSDeny entries to slash-separated paths relative
// to a root. Empty entries are dropped; "." names the root itself.
func fsDenyFragments(deny []string) []string {
	var out []string
	for _, f := range deny {
		f = strings.ReplaceAll(strings.TrimSpace(f), "\\", "/")
		if f == "" {
			continue
		}
		clean := strings.TrimPrefix(path.Clean(f), "/")
		if clean == "." {
			clean = ""
		}
		out = append(out, clean)
	}
	return out
}

// fsSlashRel cleans a path into the slash-separated form the fragments use.
func fsSlashRel(rel string) string {
	rel = filepath.ToSlash(filepath.Clean(strings.TrimSpace(rel)))
	for strings.HasPrefix(rel, "./") {
		rel = strings.TrimPrefix(rel, "./")
	}
	return rel
}

// fsDenyMatches reports whether rel equals a fragment or lies under one. The
// match is on whole path segments, so "secret" does not deny "secretary.md".
func fsDenyMatches(fragments []string, rel string) bool {
	rel = fsSlashRel(rel)
	for _, f := range fragments {
		if f == "" || rel == f || strings.HasPrefix(rel, f+"/") {
			return true
		}
	}
	return false
}

// fsDenyResolvedRel is the symlink-resolved path of rel under root, in the
// slash-separated form used by the deny fragments. fsResolve rejects links
// that leave the root; this is best-effort for walking tools, which do not
// otherwise resolve the files they visit.
func fsDenyResolvedRel(root, rel string) string {
	p := filepath.Join(root, filepath.FromSlash(rel))
	if target, err := filepath.EvalSymlinks(p); err == nil {
		if r, err := filepath.Rel(root, target); err == nil {
			return filepath.ToSlash(r)
		}
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

// fsDenyTouches reports whether a path, as supplied or as resolved through
// symlinks, is denied.
func fsDenyTouches(fragments []string, root, rel string) bool {
	if len(fragments) == 0 {
		return false
	}
	return fsDenyMatches(fragments, rel) || fsDenyMatches(fragments, fsDenyResolvedRel(root, rel))
}

// fsDenyResolved matches the resolved path fsResolve already returned.
func fsDenyResolved(fragments []string, root, rel, resolved string) bool {
	if len(fragments) == 0 {
		return false
	}
	if fsDenyMatches(fragments, rel) {
		return true
	}
	r, err := filepath.Rel(root, resolved)
	if err != nil {
		return false
	}
	return fsDenyMatches(fragments, r)
}

// fsDenyError is the error a denied tool returns. The denial is reported as a
// "denied" event by reportedTools, not as an ordinary tool error.
func fsDenyError(tool, input string) error {
	return fmt.Errorf("%s %q: %w", tool, input, errFSDenied)
}

// fsDenyGlob reports whether a pattern's fixed directory prefix is denied,
// even when no file in it matches the pattern.
func fsDenyGlob(fragments []string, pattern string) bool {
	if len(fragments) == 0 {
		return false
	}
	prefix := fsSlashRel(pattern)
	if i := strings.IndexAny(prefix, "*?"); i >= 0 {
		prefix = prefix[:i]
	}
	if i := strings.LastIndex(prefix, "/"); i >= 0 {
		prefix = prefix[:i]
	} else {
		prefix = ""
	}
	return prefix != "" && fsDenyMatches(fragments, prefix)
}

// fsTools builds read-only tools scoped to one root. Every path is resolved
// inside the root, including through symlinks, so the agent cannot read
// outside the indexed workspace. deny holds FSDeny fragments relative to the
// root. A root that does not exist or is not a directory yields no tools; the
// kb_search tool still works.
func fsTools(root string, deny ...string) []coretools.Tool {
	return fsToolsMulti([]Root{{Path: root}}, deny...)
}

// fsToolsMulti builds the same tools across several roots. With more than one
// root every path must name one of them (`docs/README.md`); `ls` with an empty
// input lists the root IDs. With one root the tools keep taking bare paths.
// Deny fragments are relative to each root, whatever the form of the tool's
// path. An empty deny keeps the fixed skip lists below.
func fsToolsMulti(roots []Root, deny ...string) []coretools.Tool {
	fragments := fsDenyFragments(deny)
	var valid []fsRoot
	for _, r := range roots {
		abs, err := filepath.Abs(r.Path)
		if err != nil {
			continue
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			continue
		}
		if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
			continue
		}
		valid = append(valid, fsRoot{id: r.ID, path: resolved})
	}
	if len(valid) == 0 {
		return nil
	}
	multi := len(valid) > 1
	var tools []coretools.Tool
	add := func(name, desc string, fn func(context.Context, string) (coretools.Result, error)) {
		t, err := coretools.NewSimple(name, desc, fn)
		if err == nil {
			tools = append(tools, t)
		}
	}

	resolve := func(input string) (fsRoot, string, error) {
		if !multi {
			return valid[0], input, nil
		}
		trimmed := strings.TrimSpace(input)
		id, rel := trimmed, ""
		if i := strings.Index(trimmed, "/"); i >= 0 {
			id, rel = trimmed[:i], trimmed[i+1:]
		}
		ids := make([]string, 0, len(valid))
		for _, r := range valid {
			ids = append(ids, r.id)
			if r.id == id {
				return r, rel, nil
			}
		}
		return fsRoot{}, "", fmt.Errorf("path %q must start with a knowledge-base ID (%s)", input, strings.Join(ids, ", "))
	}

	add("ls",
		"List one directory of the workspace. Input is a relative directory path; an empty input lists the workspace root. With several knowledge bases, start the path with its ID. Read only.",
		func(ctx context.Context, input string) (coretools.Result, error) {
			if multi && strings.TrimSpace(input) == "" {
				var b strings.Builder
				for _, r := range valid {
					fmt.Fprintf(&b, "%s\tdir\n", r.id)
				}
				return coretools.Result{Content: strings.TrimRight(b.String(), "\n")}, nil
			}
			root, rel, err := resolve(input)
			if err != nil {
				return coretools.Result{}, err
			}
			dir, err := fsResolve(root.path, rel)
			if err != nil {
				return coretools.Result{}, err
			}
			if fsDenyResolved(fragments, root.path, rel, dir) {
				return coretools.Result{}, fsDenyError("ls", input)
			}
			return fsList(dir, input)
		})

	add("read_file",
		"Read one workspace file. Input is a relative file path. With several knowledge bases, start the path with its ID. Returns up to 64 KiB of text; binary files are rejected. Read only.",
		func(ctx context.Context, input string) (coretools.Result, error) {
			root, rel, err := resolve(input)
			if err != nil {
				return coretools.Result{}, err
			}
			p, err := fsResolve(root.path, rel)
			if err != nil {
				return coretools.Result{}, err
			}
			if fsDenyResolved(fragments, root.path, rel, p) {
				return coretools.Result{}, fsDenyError("read_file", input)
			}
			return fsRead(p, input)
		})

	add("glob",
		"Find workspace files by name pattern. Input is a relative glob such as **/*.md or docs/*.txt. With several knowledge bases, start the pattern with its ID. Read only.",
		func(ctx context.Context, input string) (coretools.Result, error) {
			pattern := strings.TrimSpace(input)
			root, rel, err := resolve(pattern)
			if err != nil {
				return coretools.Result{}, err
			}
			if rel == "" {
				return coretools.Result{}, fmt.Errorf("glob: pattern is empty")
			}
			if filepath.IsAbs(rel) {
				return coretools.Result{}, fmt.Errorf("glob: absolute patterns are not allowed")
			}
			re, err := fsGlobRegexp(rel)
			if err != nil {
				return coretools.Result{}, err
			}
			if fsDenyGlob(fragments, rel) {
				return coretools.Result{}, fsDenyError("glob", input)
			}
			prefix := ""
			if multi {
				prefix = root.id + "/"
			}
			var out []string
			seen := 0
			denied := false
			_ = filepath.WalkDir(root.path, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				relPath, err := filepath.Rel(root.path, p)
				if err != nil || relPath == "." {
					return nil
				}
				if d.IsDir() {
					if fsSkipDir(relPath) {
						return filepath.SkipDir
					}
					return nil
				}
				seen++
				if seen > fsMaxWalkFiles || len(out) >= fsMaxEntries {
					return filepath.SkipAll
				}
				relSlash := filepath.ToSlash(relPath)
				if fsSkipFile(filepath.Base(relSlash)) {
					return nil
				}
				if re.MatchString(relSlash) {
					if fsDenyTouches(fragments, root.path, relPath) {
						denied = true
						return filepath.SkipAll
					}
					out = append(out, prefix+relSlash)
				}
				return nil
			})
			if denied {
				return coretools.Result{}, fsDenyError("glob", input)
			}
			if len(out) == 0 {
				return coretools.Result{Content: "(no matching files)"}, nil
			}
			return coretools.Result{Content: strings.Join(out, "\n")}, nil
		})

	add("grep",
		"Search workspace file contents with a regular expression. Input is the pattern, optionally followed by a tab and a relative path to scope the search. With several knowledge bases, that path starts with its ID. Read only.",
		func(ctx context.Context, input string) (coretools.Result, error) {
			parts := strings.SplitN(input, "\t", 2)
			pat := strings.TrimSpace(parts[0])
			scope := ""
			if len(parts) == 2 {
				scope = strings.TrimSpace(parts[1])
			}
			if pat == "" {
				return coretools.Result{}, fmt.Errorf("grep: pattern is empty")
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				return coretools.Result{}, fmt.Errorf("grep pattern: %w", err)
			}
			root, rel, err := resolve(scope)
			if err != nil {
				return coretools.Result{}, err
			}
			base, err := fsResolve(root.path, rel)
			if err != nil {
				return coretools.Result{}, err
			}
			if fsDenyResolved(fragments, root.path, rel, base) {
				return coretools.Result{}, fsDenyError("grep", input)
			}
			prefix := ""
			if multi {
				prefix = root.id + "/"
			}
			var b strings.Builder
			matches := 0
			seen := 0
			denied := false
			_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.IsDir() {
					relPath, err := filepath.Rel(root.path, p)
					if err == nil && fsSkipDir(relPath) {
						return filepath.SkipDir
					}
					if err == nil && fsDenyTouches(fragments, root.path, relPath) {
						denied = true
						return filepath.SkipAll
					}
					return nil
				}
				seen++
				if seen > fsMaxWalkFiles || matches >= fsMaxGrepMatches {
					return filepath.SkipAll
				}
				relPath, err := filepath.Rel(root.path, p)
				if err != nil || fsSkipFile(filepath.Base(relPath)) {
					return nil
				}
				if fsDenyTouches(fragments, root.path, relPath) {
					denied = true
					return filepath.SkipAll
				}
				data, err := os.ReadFile(p)
				if err != nil || fsIsBinary(data) {
					return nil
				}
				for i, line := range strings.Split(string(data), "\n") {
					if !re.MatchString(line) {
						continue
					}
					if matches >= fsMaxGrepMatches {
						return filepath.SkipAll
					}
					fmt.Fprintf(&b, "%s%s:%d: %s\n", prefix, filepath.ToSlash(relPath), i+1, truncateRunes(line, fsMaxLineRunes))
					matches++
				}
				return nil
			})
			if denied {
				return coretools.Result{}, fsDenyError("grep", input)
			}
			if matches == 0 {
				return coretools.Result{Content: "(no matches)"}, nil
			}
			return coretools.Result{Content: strings.TrimRight(b.String(), "\n")}, nil
		})

	return tools
}

// fsList lists one directory without crossing the tool's byte budget.
func fsList(dir, input string) (coretools.Result, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return coretools.Result{}, fmt.Errorf("ls %q: %w", input, err)
	}
	var b strings.Builder
	n := 0
	for _, e := range entries {
		if fsSkipFile(e.Name()) {
			continue
		}
		if n >= fsMaxEntries {
			b.WriteString("... (truncated)\n")
			break
		}
		kind := "file"
		size := ""
		if info, err := e.Info(); err == nil {
			if e.IsDir() {
				kind = "dir"
			} else {
				size = fmt.Sprintf("\t%d", info.Size())
			}
		}
		fmt.Fprintf(&b, "%s\t%s%s\n", e.Name(), kind, size)
		n++
	}
	if n == 0 {
		return coretools.Result{Content: "(empty directory)"}, nil
	}
	return coretools.Result{Content: strings.TrimRight(b.String(), "\n")}, nil
}

// fsRead reads one text file, bounded by the tool's read limit.
func fsRead(p, input string) (coretools.Result, error) {
	info, err := os.Stat(p)
	if err != nil {
		return coretools.Result{}, fmt.Errorf("read_file %q: %w", input, err)
	}
	if info.IsDir() {
		return coretools.Result{}, fmt.Errorf("read_file %q: is a directory", input)
	}
	f, err := os.Open(p)
	if err != nil {
		return coretools.Result{}, fmt.Errorf("read_file %q: %w", input, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fsMaxReadBytes+1))
	if err != nil {
		return coretools.Result{}, fmt.Errorf("read_file %q: %w", input, err)
	}
	if fsIsBinary(data) {
		return coretools.Result{}, fmt.Errorf("read_file %q: binary file", input)
	}
	truncated := len(data) > fsMaxReadBytes
	if truncated {
		data = data[:fsMaxReadBytes]
	}
	text := string(data)
	if truncated {
		text += "\n\n... (truncated at 64 KiB)"
	}
	return coretools.Result{Content: text}, nil
}

// fsResolve maps a user-supplied relative path to an absolute path inside
// root. It rejects absolute paths, .. escapes and symlinks that leave root.
func fsResolve(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		rel = "."
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute paths are not allowed: %q", rel)
	}
	clean := filepath.Clean(rel)
	sep := string(filepath.Separator)
	if clean == ".." || strings.HasPrefix(clean, ".."+sep) {
		return "", fmt.Errorf("path escapes the workspace: %q", rel)
	}
	p := filepath.Join(root, clean)
	if target, err := filepath.EvalSymlinks(p); err == nil {
		if r, err := filepath.Rel(root, target); err != nil || r == ".." || strings.HasPrefix(r, ".."+sep) {
			return "", fmt.Errorf("path escapes the workspace: %q", rel)
		}
		return target, nil
	}
	if r, err := filepath.Rel(root, p); err != nil || r == ".." || strings.HasPrefix(r, ".."+sep) {
		return "", fmt.Errorf("path escapes the workspace: %q", rel)
	}
	return p, nil
}

// fsGlobRegexp converts a glob with * and ** into an anchored regexp matched
// against slash-separated relative paths.
func fsGlobRegexp(pattern string) (*regexp.Regexp, error) {
	pattern = filepath.ToSlash(pattern)
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 3
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i += 2
		case pattern[i] == '*':
			b.WriteString("[^/]*")
			i++
		case pattern[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			r, size := utf8.DecodeRuneInString(pattern[i:])
			b.WriteString(regexp.QuoteMeta(string(r)))
			i += size
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func fsIsBinary(data []byte) bool {
	n := len(data)
	if n > 512 {
		n = 512
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func fsSkipDir(rel string) bool {
	switch filepath.Base(rel) {
	case ".git", "node_modules", ".kbcli":
		return true
	}
	return false
}

func fsSkipFile(name string) bool {
	return name == ".kbvec" || name == ".kbcli.kbvec" || strings.HasPrefix(name, ".kbvec")
}
