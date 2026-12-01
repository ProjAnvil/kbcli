package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	coretools "github.com/projanvil/langchain-golang/core/tools"
)

// denyWorkspace is a root with a denied folder, a nested file under it and a
// sibling whose name shares the fragment's prefix but is not under it.
func denyWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"a.md":                "public alpha\n",
		"secretary.md":        "public secretary\n",
		"secret/keys.txt":     "SECRET TOKEN\n",
		"secret/deep/note.md": "DEEP SECRET NOTE\n",
		"docs/readme.md":      "public readme\n",
		"docs/secret/priv.md": "PRIVATE DOC\n",
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// denyTools builds the file tools of one root with the given FSDeny list.
// It goes through an answer so the tests pin the wiring from AnswerOptions,
// not just a helper that nobody calls.
func denyTools(t *testing.T, root string, deny []string) []coretools.Tool {
	t.Helper()
	return denyAnswerTools(t, AnswerOptions{Root: root}, deny)
}

func denyAnswerTools(t *testing.T, opts AnswerOptions, deny []string) []coretools.Tool {
	t.Helper()
	opts.FSDeny = deny
	a, err := newAnswerWith(opts, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := a.fsTools()
	if len(tools) == 0 {
		t.Fatal("no file tools were built")
	}
	return tools
}

func assertDenied(t *testing.T, tools []coretools.Tool, tool, input string) {
	t.Helper()
	out, err := fsInvoke(t, tools, tool, input)
	if err == nil {
		t.Fatalf("%s %q succeeded with %q, want a denial", tool, input, out)
	}
	if !strings.Contains(err.Error(), "denied") {
		t.Fatalf("%s %q failed with %v, want an error that says denied", tool, input, err)
	}
	if strings.Contains(out, "SECRET") || strings.Contains(out, "PRIVATE") {
		t.Fatalf("%s %q returned denied content %q", tool, input, out)
	}
}

func TestFSDenyRejectsExactFragmentAndDescendantForAllTools(t *testing.T) {
	root := denyWorkspace(t)
	tools := denyTools(t, root, []string{"secret"})
	for _, tc := range []struct{ tool, input string }{
		{"read_file", "secret/keys.txt"},
		{"read_file", "secret/deep/note.md"},
		{"ls", "secret"},
		{"ls", "secret/deep"},
		{"glob", "secret/*.txt"},
		{"glob", "**/*.md"},
		{"grep", "SECRET\tsecret"},
		{"grep", "SECRET"},
	} {
		t.Run(tc.tool+"/"+tc.input, func(t *testing.T) {
			assertDenied(t, tools, tc.tool, tc.input)
		})
	}
}

func TestFSDenyLeavesUnlistedPathsReadable(t *testing.T) {
	root := denyWorkspace(t)
	tools := denyTools(t, root, []string{"secret"})
	if got, err := fsInvoke(t, tools, "read_file", "secretary.md"); err != nil || !strings.Contains(got, "public secretary") {
		t.Fatalf("a sibling with the same prefix was denied: %q, %v", got, err)
	}
	if got, err := fsInvoke(t, tools, "read_file", "docs/secret/priv.md"); err != nil || !strings.Contains(got, "PRIVATE DOC") {
		t.Fatalf("a nested path outside the denied fragment was denied: %q, %v", got, err)
	}
	if got, err := fsInvoke(t, tools, "glob", "docs/*.md"); err != nil || !strings.Contains(got, "docs/readme.md") {
		t.Fatalf("glob outside the denied fragment: %q, %v", got, err)
	}
}

func TestFSDenyEmptyKeepsCurrentBehavior(t *testing.T) {
	root := denyWorkspace(t)
	withDeny := denyTools(t, root, nil)
	plain := fsTools(root)
	for _, tc := range []struct{ tool, input string }{
		{"ls", ""},
		{"read_file", "secret/keys.txt"},
		{"glob", "**/*.md"},
		{"grep", "SECRET"},
	} {
		got, err := fsInvoke(t, withDeny, tc.tool, tc.input)
		if err != nil {
			t.Fatalf("%s %q with an empty FSDeny: %v", tc.tool, tc.input, err)
		}
		want, err := fsInvoke(t, plain, tc.tool, tc.input)
		if err != nil {
			t.Fatalf("plain %s %q: %v", tc.tool, tc.input, err)
		}
		if got != want {
			t.Errorf("%s %q = %q, want the unchanged %q", tc.tool, tc.input, got, want)
		}
	}
}

func TestFSDenyNormalizesFragments(t *testing.T) {
	root := denyWorkspace(t)
	tools := denyTools(t, root, []string{"./secret/", "docs//secret//"})
	for _, tc := range []struct{ tool, input string }{
		{"read_file", "secret/keys.txt"},
		{"read_file", "docs/secret/priv.md"},
		{"ls", "secret"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			assertDenied(t, tools, tc.tool, tc.input)
		})
	}
}

func TestFSDenyFollowsSymlinkResolution(t *testing.T) {
	root := denyWorkspace(t)
	if err := os.Symlink(filepath.Join(root, "secret"), filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	tools := denyTools(t, root, []string{"secret"})
	for _, tc := range []struct{ tool, input string }{
		{"read_file", "alias/keys.txt"},
		{"ls", "alias"},
		{"grep", "SECRET\talias"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			assertDenied(t, tools, tc.tool, tc.input)
		})
	}
}

func TestFSDenyWithMultiKBRootedPaths(t *testing.T) {
	docs, code := t.TempDir(), t.TempDir()
	files := map[string]string{
		"README.md":       "public readme\n",
		"secret/keys.txt": "SECRET TOKEN\n",
	}
	for _, root := range []string{docs, code} {
		for name, content := range files {
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	roots := []Root{{ID: "docs", Path: docs}, {ID: "code", Path: code}}
	tools := denyAnswerTools(t, AnswerOptions{Roots: roots}, []string{"secret"})
	for _, tc := range []struct{ tool, input string }{
		{"read_file", "docs/secret/keys.txt"},
		{"read_file", "code/secret/keys.txt"},
		{"ls", "docs/secret"},
		{"glob", "code/secret/*"},
		{"grep", "SECRET\tdocs/secret"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			assertDenied(t, tools, tc.tool, tc.input)
		})
	}
	if got, err := fsInvoke(t, tools, "read_file", "docs/README.md"); err != nil || !strings.Contains(got, "public readme") {
		t.Fatalf("an undenied KB path was denied: %q, %v", got, err)
	}
}
