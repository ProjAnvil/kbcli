package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	coretools "github.com/projanvil/langchain-golang/core/tools"
)

func fsMultiRoots(t *testing.T) (string, string, []coretools.Tool) {
	t.Helper()
	docs, code := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(docs, "README.md"), []byte("docs readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(code, "README.md"), []byte("code readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := fsToolsMulti([]Root{{ID: "docs", Path: docs}, {ID: "code", Path: code}})
	if len(tools) != 4 {
		t.Fatalf("fsToolsMulti returned %d tools, want ls, glob, grep and read_file", len(tools))
	}
	return docs, code, tools
}

func TestFileToolsResolveKBPrefixedPaths(t *testing.T) {
	_, _, tools := fsMultiRoots(t)
	for _, tc := range []struct{ input, want string }{
		{"code/README.md", "code readme"},
		{"docs/README.md", "docs readme"},
	} {
		got, err := fsInvoke(t, tools, "read_file", tc.input)
		if err != nil {
			t.Fatalf("read_file %q: %v", tc.input, err)
		}
		if !strings.Contains(got, tc.want) {
			t.Errorf("read_file %q = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestFileToolsNeedThePrefixWithSeveralRoots(t *testing.T) {
	_, _, tools := fsMultiRoots(t)
	for _, tc := range []struct{ tool, input string }{
		{"read_file", "README.md"},
		{"ls", "docs2"},
		{"glob", "*.md"},
		{"grep", "readme\tREADME.md"},
	} {
		_, err := fsInvoke(t, tools, tc.tool, tc.input)
		if err == nil {
			t.Errorf("%s %q succeeded, want an error naming the root IDs", tc.tool, tc.input)
			continue
		}
		if !strings.Contains(err.Error(), "docs") || !strings.Contains(err.Error(), "code") {
			t.Errorf("%s %q failed with %v, want the error to name docs and code", tc.tool, tc.input, err)
		}
	}
}

func TestFileToolsListRootNames(t *testing.T) {
	_, _, tools := fsMultiRoots(t)
	got, err := fsInvoke(t, tools, "ls", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"docs", "code"} {
		if !strings.Contains(got, want) {
			t.Errorf("ls \"\" = %q, want it to list %q", got, want)
		}
	}
}

func TestFileToolsSingleRootIsUnchanged(t *testing.T) {
	_, tools := fsTestRoot(t)
	got, err := fsInvoke(t, tools, "ls", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "a.md") {
		t.Errorf("single-root ls = %q, want the root's files, not root names", got)
	}
	body, err := fsInvoke(t, tools, "read_file", "a.md")
	if err != nil || !strings.Contains(body, "Alpha") {
		t.Errorf("single-root read_file a.md = %q, %v; bare paths must still work", body, err)
	}
}
