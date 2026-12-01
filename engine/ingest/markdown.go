package ingest

import (
	"fmt"
	"strings"

	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/projanvil/langchain-golang/core/documents"
	"github.com/projanvil/langchain-golang/textsplitters"
)

// chunkMarkdown is the legacy wrapper: it splits with the configured ChunkSize.
func chunkMarkdown(text string, meta chunkMeta, opts Options) ([]index.Chunk, error) {
	return chunkMarkdownWithSize(text, meta, chunkSize(opts), opts.ChunkOverlap)
}

// chunkMarkdownWithSize splits Markdown with the remote langchain-golang
// splitters using an explicit rune cap. It header-splits first with
// stripHeaders=true so headings stay in metadata (and therefore Chunk.Heading)
// rather than in Chunk.Body, then recursively splits any section longer than
// size while keeping short sections intact.
func chunkMarkdownWithSize(text string, meta chunkMeta, size, overlap int) ([]index.Chunk, error) {
	headers := []textsplitters.Header{
		{Marker: "#", Name: "h1"},
		{Marker: "##", Name: "h2"},
		{Marker: "###", Name: "h3"},
		{Marker: "####", Name: "h4"},
	}
	headerSplitter := textsplitters.NewMarkdownHeader(headers, false, true)

	if overlap < 0 || overlap >= size {
		overlap = 0
	}
	recursive, err := textsplitters.NewMarkdown(textsplitters.Config{
		ChunkSize:    size,
		ChunkOverlap: overlap,
	})
	if err != nil {
		return nil, fmt.Errorf("create markdown splitter: %w", err)
	}

	passages := markdownPassages(headerSplitter.SplitText(text), recursive, size, text)
	return buildChunks(passages, meta, 0)
}

// markdownPassages turns header-split documents into passages. Overlong
// sections are recursively split; short sections stay intact. Every passage
// keeps the joined active-heading metadata of its section. The heading is
// stripped from the body, so its line is found in text separately and every
// piece of a section starts at that line.
func markdownPassages(docs []documents.Document, recursive *textsplitters.RecursiveCharacterTextSplitter, size int, text string) []passage {
	lines := strings.Split(text, "\n")
	loc := newLineLocator(text)
	headingFrom := 1
	var passages []passage
	for _, doc := range docs {
		heading := joinHeadings(doc.Metadata)
		body := doc.PageContent
		if strings.TrimSpace(body) == "" {
			continue
		}
		sectionLine := 0
		if heading != "" {
			if line := headingStartLine(lines, headingFrom, heading); line > 0 {
				sectionLine = line
				headingFrom = line + 1
			} else if line := headingStartLine(lines, 1, heading); line > 0 {
				sectionLine = line
			}
		}
		pieces := []string{body}
		if runeLen(body) > size {
			pieces = recursive.SplitText(body)
		}
		for _, piece := range pieces {
			if piece == "" {
				continue
			}
			lineStart, lineEnd := loc.span(piece)
			if sectionLine > 0 {
				lineStart = sectionLine
				if lineEnd < lineStart {
					lineEnd = lineStart
				}
			}
			passages = append(passages, passage{heading: heading, body: piece, lineStart: lineStart, lineEnd: lineEnd})
		}
	}
	return passages
}

// headingStartLine finds the 1-based line of the deepest heading of a joined
// heading path, starting at from (1-based). Metadata names the heading text
// but not its line, so the line is recovered from the source.
func headingStartLine(lines []string, from int, headingPath string) int {
	parts := strings.Split(headingPath, " > ")
	want := strings.TrimSpace(parts[len(parts)-1])
	if want == "" {
		return 0
	}
	for i := max(from-1, 0); i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if _, ok := headingLine(line); !ok {
			continue
		}
		if strings.TrimSpace(cleanHeading(line)) == want {
			return i + 1
		}
	}
	return 0
}

// joinHeadings builds the "H1 > H2" style heading from active h1..h4 values.
func joinHeadings(m map[string]any) string {
	var parts []string
	for _, key := range []string{"h1", "h2", "h3", "h4"} {
		if v, ok := m[key].(string); ok && v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " > ")
}
