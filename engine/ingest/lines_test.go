package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// chunkTestFile writes text under a temporary root and returns the chunks of
// the single file named name.
func chunkTestFile(t *testing.T, name, text string, opts Options) []index.Chunk {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ChunkFile(dir, path, opts)
	if err != nil {
		t.Fatalf("ChunkFile(%s): %v", name, err)
	}
	return res.Chunks
}

// TestMarkdownChunksCarryLineRanges pins the section rule of spec §5: each
// Markdown chunk carries the 1-based line of its heading and of its last body
// line. The heading is stripped from Chunk.Body, but not from the range.
func TestMarkdownChunksCarryLineRanges(t *testing.T) {
	text := "# Alpha\n\nFirst paragraph with enough words to be stable.\n\n" +
		"## Beta\n\nSecond paragraph here.\n\n" +
		"## Gamma\n\nThird paragraph here.\n"
	headingLines := map[string]int{"Alpha": 1, "Beta": 5, "Gamma": 9}

	chunks := chunkTestFile(t, "doc.md", text, DefaultOptions())
	if len(chunks) != len(headingLines) {
		t.Fatalf("chunked %d sections, want %d", len(chunks), len(headingLines))
	}
	wantHeadings := []string{"Alpha", "Alpha > Beta", "Alpha > Gamma"}
	for i, c := range chunks {
		if c.Heading != wantHeadings[i] {
			t.Fatalf("chunk %d heading = %q, want %q", i, c.Heading, wantHeadings[i])
		}
		if i > 0 && (c.LineStart < chunks[i-1].LineStart) {
			t.Errorf("chunk %d starts at %d, after chunk %d at %d: ranges must ascend", i, c.LineStart, i-1, chunks[i-1].LineStart)
		}
		if c.LineStart < 1 || c.LineEnd < c.LineStart {
			t.Errorf("chunk %d has the range %d-%d, want a 1-based ordered range", i, c.LineStart, c.LineEnd)
		}
		name := strings.TrimPrefix(c.Heading, "Alpha > ")
		line := headingLines[name]
		if c.LineStart > line || c.LineEnd < line {
			t.Errorf("chunk %d (%s) has the range %d-%d, which does not contain its heading at line %d", i, c.Heading, c.LineStart, c.LineEnd, line)
		}
	}
	if chunks[0].LineStart != 1 {
		t.Errorf("the first chunk starts at line %d, want 1", chunks[0].LineStart)
	}
}

// TestTextChunksCoverTheFile pins that a plain-text file is covered end to end
// by the ranges of its chunks, with adjacent ranges touching.
func TestTextChunksCoverTheFile(t *testing.T) {
	lines := []string{
		"aaaaaaaaaa", "bbbbbbbbbb", "cccccccccc", "dddddddddd",
		"eeeeeeeeee", "ffffffffff", "gggggggggg", "hhhhhhhhhh",
		"iiiiiiiiii", "jjjjjjjjjj", "kkkkkkkkkk", "llllllllll",
		"mmmmmmmmmm", "nnnnnnnnnn", "oooooooooo", "pppppppppp",
	}
	text := strings.Join(lines, "\n") + "\n"
	opts := DefaultOptions()
	opts.ChunkSize = 44 // four ten-rune lines plus three separators
	opts.ChunkOverlap = 0
	opts.SectionSize = 0

	chunks := chunkTestFile(t, "doc.txt", text, opts)
	if len(chunks) != 4 {
		t.Fatalf("chunked %d pieces, want 4", len(chunks))
	}
	for i, c := range chunks {
		if c.LineStart < 1 || c.LineEnd > len(lines) || c.LineEnd < c.LineStart {
			t.Errorf("chunk %d has the range %d-%d outside 1-%d", i, c.LineStart, c.LineEnd, len(lines))
		}
		if i > 0 && c.LineStart > chunks[i-1].LineEnd+1 {
			t.Errorf("chunks %d and %d leave a gap: %d-%d then %d-%d", i-1, i, chunks[i-1].LineStart, chunks[i-1].LineEnd, c.LineStart, c.LineEnd)
		}
	}
	if got := chunks[0].LineStart; got != 1 {
		t.Errorf("the first chunk starts at line %d, want 1", got)
	}
	if got := chunks[len(chunks)-1].LineEnd; got != len(lines) {
		t.Errorf("the last chunk ends at line %d, want %d", got, len(lines))
	}
}

// TestCSVAndHTMLChunksCarryLines covers the two structured text strategies:
// both split transformed text and must still report ordered, 1-based lines.
func TestCSVAndHTMLChunksCarryLines(t *testing.T) {
	t.Run("csv", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("name,value\n")
		for i := 0; i < 12; i++ {
			b.WriteString("item,long-value-here\n")
		}
		opts := DefaultOptions()
		opts.SectionSize = 60
		chunks := chunkTestFile(t, "data.csv", b.String(), opts)
		if len(chunks) < 2 {
			t.Fatalf("chunked %d CSV pieces, want at least 2", len(chunks))
		}
		for i, c := range chunks {
			if c.LineStart < 1 || c.LineEnd < c.LineStart {
				t.Errorf("CSV chunk %d has the range %d-%d", i, c.LineStart, c.LineEnd)
			}
			if i > 0 && c.LineStart <= chunks[i-1].LineStart {
				t.Errorf("CSV chunk %d starts at %d, not after chunk %d at %d", i, c.LineStart, i-1, chunks[i-1].LineStart)
			}
		}
	})

	t.Run("html", func(t *testing.T) {
		text := "<html><body><h1>Guide</h1><p>" + strings.Repeat("Some prose. ", 8) +
			"</p><h2>More</h2><p>" + strings.Repeat("Other prose. ", 8) + "</p></body></html>"
		opts := DefaultOptions()
		opts.SectionSize = 60
		chunks := chunkTestFile(t, "page.html", text, opts)
		if len(chunks) == 0 {
			t.Fatal("HTML produced no chunks")
		}
		for i, c := range chunks {
			if c.LineStart < 1 || c.LineEnd < c.LineStart {
				t.Errorf("HTML chunk %d has the range %d-%d", i, c.LineStart, c.LineEnd)
			}
			if i > 0 && c.LineStart < chunks[i-1].LineStart {
				t.Errorf("HTML chunk %d starts at %d, before chunk %d at %d", i, c.LineStart, i-1, chunks[i-1].LineStart)
			}
		}
	})
}

// TestPDFChunksReportPageNotLines pins that a PDF is located by page only.
func TestPDFChunksReportPageNotLines(t *testing.T) {
	chunks := chunkTestFile(t, "doc.pdf", string(buildTestPDF("PDF passage")), DefaultOptions())
	if len(chunks) != 1 {
		t.Fatalf("chunked %d PDF pieces, want 1", len(chunks))
	}
	c := chunks[0]
	if c.Page < 1 {
		t.Errorf("PDF chunk has page %d, want a 1-based page", c.Page)
	}
	if c.LineStart != 0 || c.LineEnd != 0 {
		t.Errorf("PDF chunk has the range %d-%d, want 0-0", c.LineStart, c.LineEnd)
	}
}

// TestChunkTextIsUnchanged is the no-change guard of spec §5: the text, body
// and ID recorded from v0.4.1 behaviour must survive the line-range addition.
func TestChunkTextIsUnchanged(t *testing.T) {
	text := "# Alpha\n\nFirst paragraph with enough words to be stable.\n\n" +
		"## Beta\n\nSecond paragraph here.\n\n" +
		"## Gamma\n\nThird paragraph here.\n"
	type want struct{ id, text, body string }
	wants := []want{
		{"0bb0d185ddad905e", "doc\nAlpha\nFirst paragraph with enough words to be stable.", "First paragraph with enough words to be stable."},
		{"1d7a782b65272928", "doc\nAlpha > Beta\nSecond paragraph here.", "Second paragraph here."},
		{"4dd2a685acf8ced7", "doc\nAlpha > Gamma\nThird paragraph here.", "Third paragraph here."},
	}
	chunks := chunkTestFile(t, "doc.md", text, DefaultOptions())
	if len(chunks) != len(wants) {
		t.Fatalf("chunked %d pieces, want %d", len(chunks), len(wants))
	}
	for i, c := range chunks {
		if c.ID != wants[i].id || c.Text != wants[i].text || c.Body != wants[i].body {
			t.Errorf("chunk %d = (ID %q, Text %q, Body %q), want (ID %q, Text %q, Body %q)",
				i, c.ID, c.Text, c.Body, wants[i].id, wants[i].text, wants[i].body)
		}
	}
}
