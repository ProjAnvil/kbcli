package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// hitRoot indexes one root and searches it for query, returning the request's
// knowledge base and the outcome.
func hitRoot(t *testing.T, files map[string]string, query string) (KB, SearchOutcome) {
	t.Helper()
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), files)
	kb := KB{ID: "kb", Root: root}
	indexed(t, e, root, "v1")
	return kb, mustSearch(t, e, lenient(kb, query))
}

// TestHitsReportLineRanges pins spec §13 for text sources: a Markdown hit
// reports the 1-based range of its passage.
func TestHitsReportLineRanges(t *testing.T) {
	kb, out := hitRoot(t, map[string]string{
		"guide.md": "# Retry\n\nThe retry policy waits 200 milliseconds.\n\n## Details\n\nTwo attempts are made.\n",
	}, "retry policy")
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits for the Markdown document")
	}
	for i, h := range out.Hits {
		if h.KB != kb.ID {
			t.Errorf("hit %d names KB %q, want %q", i, h.KB, kb.ID)
		}
		if h.Lines.Start < 1 || h.Lines.End < h.Lines.Start {
			t.Errorf("hit %d has the range %+v, want Start >= 1 and End >= Start", i, h.Lines)
		}
	}
}

// TestHitsReportPDFPages pins that a PDF hit cites a page and leaves its line
// range at zero. The PDF is a one-page fixture with one text draw.
func TestHitsReportPDFPages(t *testing.T) {
	_, out := hitRoot(t, map[string]string{
		"manual.pdf": string(onePagePDF("PDF passage about retry")),
	}, "PDF passage")
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits for the PDF document")
	}
	for i, h := range out.Hits {
		if h.Page < 1 {
			t.Errorf("hit %d has page %d, want a 1-based PDF page", i, h.Page)
		}
		if h.Lines != (LineRange{}) {
			t.Errorf("hit %d has the range %+v, want the zero range for a PDF", i, h.Lines)
		}
	}
}

// TestHitPathIsAbsoluteAndExists pins that a hit's path is the source under
// the knowledge base's root, as the contract promises.
func TestHitPathIsAbsoluteAndExists(t *testing.T) {
	_, out := hitRoot(t, map[string]string{
		"guide.md": "# Retry\n\nThe retry policy waits 200 milliseconds.\n",
	}, "retry policy")
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits")
	}
	h := out.Hits[0]
	if !filepath.IsAbs(h.Path) {
		t.Errorf("hit path %q is not absolute", h.Path)
	}
	if _, err := os.Stat(h.Path); err != nil {
		t.Errorf("hit path %q cannot be read: %v", h.Path, err)
	}
	root, err := filepath.Abs(filepath.Dir(h.Path))
	if err != nil {
		t.Fatal(err)
	}
	if h.Source == "" || filepath.IsAbs(h.Source) {
		t.Errorf("hit source %q is not relative to the root", h.Source)
	}
	if got := filepath.Join(root, filepath.FromSlash(h.Source)); got != h.Path {
		t.Errorf("hit path %q does not match root plus source %q", h.Path, h.Source)
	}
}

// TestHitsFromAnOldIndexHaveNoLines pins that a version-2 file written before
// task 5.1 still loads and yields a zero line range, with no error.
func TestHitsFromAnOldIndexHaveNoLines(t *testing.T) {
	emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer emb.Close()
	st, err := index.Load(filepath.Join("index", "testdata", "v2.kbvec"), emb)
	if err != nil {
		t.Fatal(err)
	}
	chunks := st.Chunks()
	if len(chunks) == 0 {
		t.Fatal("the version-2 fixture has no chunks")
	}
	for i, c := range chunks {
		h := hitFrom("old", index.Hit{Chunk: c, Rank: i + 1}, st.Root())
		if h.Lines != (LineRange{}) {
			t.Errorf("chunk %d produced the range %+v, want the zero range", i, h.Lines)
		}
		if h.Path == "" {
			t.Errorf("chunk %d produced no path", i)
		}
	}
}

// onePagePDF builds a minimal single-page PDF with one text draw. It is the
// engine-side counterpart of the ingest test fixture of the same purpose.
func onePagePDF(text string) []byte {
	stream := fmt.Sprintf("BT /F1 24 Tf 72 700 Td (%s) Tj ET", text)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var out []byte
	out = append(out, []byte("%PDF-1.4\n")...)
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = len(out)
		out = append(out, []byte(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, obj))...)
	}
	xref := len(out)
	out = append(out, []byte(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1))...)
	for _, off := range offsets {
		out = append(out, []byte(fmt.Sprintf("%010d 00000 n \n", off))...)
	}
	out = append(out, []byte(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref))...)
	return out
}
