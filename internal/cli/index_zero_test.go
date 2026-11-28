package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
)

func TestIndexReportsNoIndexWritten(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	empty := t.TempDir()

	out, err := runCmd(t, config.Default(), "index", empty, "--yes")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "chunks indexed: 0") || !strings.Contains(out, "no index written") {
		t.Fatalf("zero-chunk summary is missing: %s", out)
	}
	if strings.Contains(out, "index:") || strings.Contains(out, "elapsed:") {
		t.Fatalf("a zero-chunk build reports a written index: %s", out)
	}
	if _, err := os.Stat(filepath.Join(empty, ".kbvec")); !os.IsNotExist(err) {
		t.Fatal("a zero-chunk build wrote a vector file")
	}
}

func TestReindexReportsNoIndexWritten(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	docs := t.TempDir()
	doc := filepath.Join(docs, "alpha.md")
	if err := os.WriteFile(doc, []byte("# Retry\n\nRetry uses exponential backoff with jitter.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	indexFile := filepath.Join(docs, ".kbvec")
	if out, err := runCmd(t, config.Default(), "index", docs, "--out", indexFile); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	before, err := os.ReadFile(indexFile)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}

	// The only source is emptied, so the rebuild has nothing left to index.
	if err := os.WriteFile(doc, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, config.Default(), "reindex", "--index", indexFile)
	if err != nil {
		t.Fatalf("reindex: %v\n%s", err, out)
	}
	if !strings.Contains(out, "chunks indexed: 0") || !strings.Contains(out, "no index written") {
		t.Fatalf("zero-chunk summary is missing: %s", out)
	}
	if strings.Contains(out, "index:") {
		t.Fatalf("a zero-chunk rebuild reports a written index: %s", out)
	}
	after, err := os.ReadFile(indexFile)
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("reindex overwrote the existing index: %d bytes before, %d after", len(before), len(after))
	}
}
