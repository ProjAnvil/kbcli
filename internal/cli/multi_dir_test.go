package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
)

// multiKBDir writes one indexed knowledge base whose README names it.
func multiKBDir(t *testing.T, cfg *config.Config, name, text string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Retry\n\n"+text+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runCmd(t, cfg, "index", dir, "--yes"); err != nil {
		t.Fatalf("index %s: %v\n%s", name, err, out)
	}
	return dir
}

type searchJSON struct {
	Query  string `json:"query"`
	Result []struct {
		Dir     string  `json:"dir"`
		KB      string  `json:"kb"`
		Rank    int     `json:"rank"`
		Score   float64 `json:"score"`
		Source  string  `json:"source"`
		Path    string  `json:"path"`
		Heading string  `json:"heading"`
		Body    string  `json:"body"`
		ID      string  `json:"id"`
	} `json:"result"`
}

func decodeSearchJSON(t *testing.T, out string) searchJSON {
	t.Helper()
	var got searchJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("search --json is not one object: %v\n%s", err, out)
	}
	if got.Result == nil {
		t.Fatal("search --json returned a null result, want a list")
	}
	return got
}

func TestSearchJSONIsOneObject(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	out, err := runCmd(t, cfg, "search", "retry policy", "--json", "--dir", dir)
	if err != nil {
		t.Fatalf("search: %v\n%s", err, out)
	}
	got := decodeSearchJSON(t, out)
	if got.Query != "retry policy" || len(got.Result) == 0 {
		t.Fatalf("search --json = %+v, want the query and a result list", got)
	}
	h := got.Result[0]
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h.Dir != dir || h.KB != "docs" || h.Rank != 1 || h.Source != "README.md" || h.Path != filepath.Join(resolved, "README.md") || h.ID == "" {
		t.Errorf("first hit = %+v, want dir, kb, rank, source, path and id", h)
	}
}

func TestSearchJSONEmptyResultIsAnEmptyList(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.RetrievalMethod = "bm25"
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	out, err := runCmd(t, cfg, "search", "nothing matches this", "--json", "--dir", dir)
	if err != nil {
		t.Fatalf("search: %v\n%s", err, out)
	}
	got := decodeSearchJSON(t, out)
	if len(got.Result) != 0 {
		t.Fatalf("search --json returned %d hits with bm25 and no matching terms, want []", len(got.Result))
	}
}

func TestSearchJSONSeveralDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	out, err := runCmd(t, cfg, "search", "retry policy", "--json", "--top-k", "4", "--dir", docs, "--dir", code)
	if err != nil {
		t.Fatalf("search over two dirs: %v\n%s", err, out)
	}
	got := decodeSearchJSON(t, out)
	if len(got.Result) < 2 {
		t.Fatalf("search returned %d hits, want hits from both knowledge bases: %s", len(got.Result), out)
	}
	seen := map[string]bool{}
	for i, h := range got.Result {
		if h.Rank != i+1 {
			t.Errorf("hit %d has rank %d, want %d", i, h.Rank, i+1)
		}
		seen[h.KB] = true
	}
	if !seen["docs"] || !seen["code"] {
		t.Fatalf("search named %v, want docs and code", seen)
	}
}

func TestSearchTextSeveralDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	out, err := runCmd(t, cfg, "search", "retry policy", "--dir", docs, "--dir", code)
	if err != nil {
		t.Fatalf("search over two dirs: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.Contains(line, "docs/README.md") && !strings.Contains(line, "code/README.md") {
			t.Errorf("hit line %q has no knowledge-base name before its source", line)
		}
	}
}

func TestAskJSONSeveralDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	out, err := runCmd(t, cfg, "ask", "what is the retry policy?", "--json", "--dir", docs, "--dir", code)
	if err != nil {
		t.Fatalf("ask over two dirs: %v\n%s", err, out)
	}
	var payload askResult
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("ask --json: %v\n%s", err, out)
	}
	if len(payload.Hits) < 2 {
		t.Fatalf("ask returned %d hits, want evidence from both dirs: %s", len(payload.Hits), out)
	}
	seen := map[string]bool{}
	for _, h := range payload.Hits {
		if h.KB == "" || h.Path == "" {
			t.Errorf("ask hit %+v has no kb and path", h)
		}
		seen[h.KB] = true
	}
	if !seen["docs"] || !seen["code"] {
		t.Fatalf("ask named %v, want docs and code", seen)
	}
}

func TestReindexSeveralDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	out, err := runCmd(t, cfg, "reindex", "--dir", docs, "--dir", code)
	if err != nil {
		t.Fatalf("reindex over two dirs: %v\n%s", err, out)
	}
	if strings.Count(out, "chunks indexed:") != 2 || strings.Count(out, "index:") != 2 {
		t.Fatalf("reindex printed %q, want one summary block per directory", out)
	}
}

func TestReindexStopsAtTheFirstFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	if err := os.Remove(filepath.Join(code, ".kbvec")); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, cfg, "reindex", "--dir", docs, "--dir", code)
	if err == nil || ExitCode(err) != 3 {
		t.Fatalf("reindex with a missing index: err=%v code=%d out=%s", err, ExitCode(err), out)
	}
	if !strings.Contains(out, code) {
		t.Errorf("reindex error %q does not name the directory %s", out, code)
	}
	if !strings.Contains(out, "chunks indexed:") {
		t.Error("reindex did not rebuild the first directory before it failed on the second")
	}
}

func TestSearchDirWithoutIndexExitsThree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	dir := t.TempDir()
	_, err := runCmd(t, cfg, "search", "retry", "--dir", dir)
	if err == nil || ExitCode(err) != 3 {
		t.Fatalf("search without an index: err=%v code=%d", err, ExitCode(err))
	}
}

func TestOtherCommandsRejectTwoDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	first, second := t.TempDir(), t.TempDir()
	const want = `--dir may be given more than once only for "kbcli search", "kbcli ask" and "kbcli reindex"`
	for _, args := range [][]string{
		{"update", "--dir", first, "--dir", second},
		{"settings", "list", "--dir", first, "--dir", second},
		{"eval", "--dir", first, "--dir", second},
		{"--dir", first, "--dir", second},
	} {
		out, err := runCmd(t, cfg, args...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q (out %s)", args, err, want, out)
		}
	}
}

func TestIndexAndOutRejectTwoDirs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	first, second := t.TempDir(), t.TempDir()
	const want = "--index and --out cannot be combined with more than one --dir"
	for _, args := range [][]string{
		{"search", "retry", "--index", filepath.Join(first, ".kbvec"), "--dir", first, "--dir", second},
		{"reindex", "--out", filepath.Join(first, "other.kbvec"), "--dir", first, "--dir", second},
	} {
		out, err := runCmd(t, cfg, args...)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q (out %s)", args, err, want, out)
		}
	}
}
