package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/i18n"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/projanvil/langchain-golang/langchain/agents/middleware"
)

// These tests cover the deterministic helper branches that the streaming
// tests do not reach. They keep the agent package above the release coverage
// floor without relying on a network or a live model.

func TestFSDenyFragmentsNormalizesEntries(t *testing.T) {
	got := fsDenyFragments([]string{"", "  ", ".", `a\b`, " /secret/ "})
	want := []string{"", "a/b", "secret"}
	if len(got) != len(want) {
		t.Fatalf("fsDenyFragments = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fragment %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestFSSlashRelStripsDotPrefixes(t *testing.T) {
	if got := fsSlashRel("././a/b"); got != "a/b" {
		t.Fatalf("fsSlashRel = %q, want %q", got, "a/b")
	}
}

func TestFSDenyResolvedRelFallsBackForMissingPath(t *testing.T) {
	if got := fsDenyResolvedRel(t.TempDir(), "missing/link"); got != "missing/link" {
		t.Fatalf("fsDenyResolvedRel = %q, want the cleaned relative path", got)
	}
}

func TestFSDenyResolvedRejectsUnrelatedResolvedPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if fsDenyResolved([]string{"secret"}, root, "public/x", "elsewhere/resolved") {
		t.Fatal("a resolved path outside the root must not be denied")
	}
}

func TestFSResolveRejectsParentEscapes(t *testing.T) {
	if _, err := fsResolve(t.TempDir(), "../outside"); err == nil {
		t.Fatal("fsResolve accepted a parent-directory escape")
	}
}

func TestFSGlobRegexpHandlesWildcards(t *testing.T) {
	re, err := fsGlobRegexp("**/docs/*.md")
	if err != nil {
		t.Fatalf("fsGlobRegexp: %v", err)
	}
	if !re.MatchString("a/b/docs/readme.md") {
		t.Fatal("the **/ and * branches did not match a nested path")
	}
	tail, err := fsGlobRegexp("a**b?")
	if err != nil {
		t.Fatalf("fsGlobRegexp: %v", err)
	}
	if !tail.MatchString("axxb7") {
		t.Fatal("the ** and ? branches did not match")
	}
}

func TestFSIsBinaryChecksOnlyTheFirst512Bytes(t *testing.T) {
	data := make([]byte, 600)
	for i := range data {
		data[i] = 'a'
	}
	data[550] = 0
	if fsIsBinary(data) {
		t.Fatal("a NUL byte beyond the first 512 bytes must be ignored")
	}
	data[10] = 0
	if !fsIsBinary(data) {
		t.Fatal("a NUL byte within the first 512 bytes must be detected")
	}
}

func TestFSSkipDirRecognizesVendoredDirectories(t *testing.T) {
	for _, rel := range []string{".git", "work/node_modules", "docs/.kbcli"} {
		if !fsSkipDir(rel) {
			t.Fatalf("fsSkipDir(%q) = false, want true", rel)
		}
	}
}

func TestEvidenceBodyPrefersTheDisplayBody(t *testing.T) {
	h := index.Hit{Chunk: index.Chunk{Body: "body", Text: "text"}}
	if got := evidenceBody(h); got != "body" {
		t.Fatalf("evidenceBody = %q, want %q", got, "body")
	}
}

func TestTruncateRunesCutsLongStrings(t *testing.T) {
	if got := truncateRunes("abcdef", 3); got != "abc" {
		t.Fatalf("truncateRunes = %q, want %q", got, "abc")
	}
}

func TestSearchToolDefaultsNilCallbacks(t *testing.T) {
	if _, err := searchTool(testTopK, &fakeRetriever{}, nil, nil, nil); err != nil {
		t.Fatalf("searchTool with nil callbacks: %v", err)
	}
}

func TestDedupeMiddlewarePropagatesModelErrors(t *testing.T) {
	want := errors.New("model failed")
	next := func(context.Context, middleware.ModelRequest) (middleware.ModelResponse, error) {
		return middleware.ModelResponse{}, want
	}
	_, err := dedupeToolCallsMiddleware{}.WrapModelCall(
		context.Background(), middleware.ModelRequest{}, next)
	if !errors.Is(err, want) {
		t.Fatalf("WrapModelCall error = %v, want %v", err, want)
	}
}

func TestDetectQuestionLanguageUsesLeadingScriptForMixedText(t *testing.T) {
	cases := []struct {
		question string
		want     i18n.Lang
	}{
		{"重试 policy", i18n.LangZh},
		{"retry 策略", i18n.LangEn},
	}
	for _, tc := range cases {
		got, ok := detectQuestionLanguage(tc.question)
		if !ok || got != tc.want {
			t.Fatalf("detectQuestionLanguage(%q) = (%q, %v), want (%q, true)",
				tc.question, got, ok, tc.want)
		}
	}
}

func TestFSListReportsEmptyAndTruncatedDirectories(t *testing.T) {
	dir := t.TempDir()
	got, err := fsList(dir, "")
	if err != nil || got.Content != "(empty directory)" {
		t.Fatalf("fsList(empty) = %q, %v", got.Content, err)
	}
	for i := 0; i < fsMaxEntries+1; i++ {
		p := filepath.Join(dir, fmt.Sprintf("f%03d", i))
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err = fsList(dir, "")
	if err != nil {
		t.Fatalf("fsList: %v", err)
	}
	if !strings.Contains(got.Content, "... (truncated)") {
		t.Fatalf("fsList did not mark a truncated listing: %q", got.Content)
	}
}

func TestFSReadReportsMissingAndTruncatedFiles(t *testing.T) {
	if _, err := fsRead(filepath.Join(t.TempDir(), "missing"), "missing"); err == nil {
		t.Fatal("fsRead accepted a missing file")
	}
	p := filepath.Join(t.TempDir(), "big.txt")
	body := strings.Repeat("a", fsMaxReadBytes+16)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := fsRead(p, "big.txt")
	if err != nil {
		t.Fatalf("fsRead: %v", err)
	}
	if !strings.Contains(got.Content, "truncated at 64 KiB") {
		t.Fatal("fsRead did not mark a truncated file")
	}
}

func TestFSToolEmptyResultsAndInvalidPattern(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tools := fsTools(root)
	if got, err := fsInvoke(t, tools, "glob", "*.zzz"); err != nil || got != "(no matching files)" {
		t.Fatalf("glob = %q, %v", got, err)
	}
	if got, err := fsInvoke(t, tools, "grep", "nomatchpattern"); err != nil || got != "(no matches)" {
		t.Fatalf("grep = %q, %v", got, err)
	}
	if _, err := fsInvoke(t, tools, "grep", "["); err == nil {
		t.Fatal("grep accepted an invalid regular expression")
	}
}
