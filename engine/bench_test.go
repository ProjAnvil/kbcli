package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkEngineMultiKBSearch measures one search over two knowledge bases
// of 1,062 chunks each, as the §12 "Search over several knowledge bases" row
// asks. Indexing is setup, not part of each op: one op is the whole fan-out,
// fusion and single-rerank path with the lite profile.
func BenchmarkEngineMultiKBSearch(b *testing.B) {
	ctx := context.Background()
	e, err := Open(Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = e.Close() }()

	kbs := make([]KB, 0, 2)
	for _, name := range []string{"docs", "code"} {
		root := filepath.Join(b.TempDir(), name)
		if err := os.MkdirAll(root, 0o755); err != nil {
			b.Fatal(err)
		}
		for i := 0; i < 1062; i++ {
			text := fmt.Sprintf("# Passage %d\n\nThe retry policy waits %d milliseconds before the next attempt.\n", i, i)
			if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("passage-%04d.md", i)), []byte(text), 0o644); err != nil {
				b.Fatal(err)
			}
		}
		kb := KB{ID: name, Root: root}
		if _, err := e.Index(ctx, kb, IndexOptions{SourceTag: "v1"}, nil); err != nil {
			b.Fatal(err)
		}
		kbs = append(kbs, kb)
	}

	req := SearchRequest{KBs: kbs, Query: "retry policy", Policy: PolicyLenient}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := e.Search(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}
