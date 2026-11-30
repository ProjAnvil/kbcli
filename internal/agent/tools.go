package agent

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	coretools "github.com/projanvil/langchain-golang/core/tools"
)

const (
	// maxEvidenceRunes bounds each snippet shown to the model.
	maxEvidenceRunes = 400
	toolName         = "kb_search"
	toolDescription  = "Search the local knowledge base for passages relevant to a query. Input is a plain-text query."
)

// searchTool builds the kb_search tool over ret. Every call runs a fresh
// retrieval of at most topK hits, registers them under stable [n] numbers in
// ledger, publishes the FULL ordered evidence list through publish (so the
// host never shows a different ranking than the model cites), and returns the
// formatted snippets as the tool result.
//
// report, when it is not nil, is told of the call as it starts and as it ends
// or fails: kb_search start, then end or error. The tool does not call it
// from the caller's goroutine: an answer hands its callbacks over.
func searchTool(topK int, ret retrieval.Retriever, ledger *citationLedger, publish func([]index.Hit), report func(input, phase string, err error)) (coretools.Tool, error) {
	if ledger == nil {
		ledger = newCitationLedger()
	}
	if publish == nil {
		publish = func([]index.Hit) {}
	}
	if report == nil {
		report = func(string, string, error) {}
	}
	fn := func(ctx context.Context, query string) (coretools.Result, error) {
		report(query, toolStart, nil)
		hits, err := ret.Search(ctx, query, topK)
		if err != nil {
			err = fmt.Errorf("agent: kb_search %q: %w", query, err)
			report(query, toolError, err)
			return coretools.Result{}, err
		}
		numbers, all := ledger.Register(hits)
		publish(all)
		report(query, toolEnd, nil)
		if len(hits) == 0 {
			return coretools.Result{Content: "(no matching evidence)"}, nil
		}
		return coretools.Result{Content: retrieval.FormatCitations(hits, numbers, maxEvidenceRunes)}, nil
	}
	t, err := coretools.NewSimple(toolName, toolDescription, fn)
	if err != nil {
		return nil, fmt.Errorf("agent: build %s tool: %w", toolName, err)
	}
	return t, nil
}

// formatEvidence renders up to limit hits with the SAME numbering format as
// the grounded prompt. An empty result yields a stable sentinel string.
func formatEvidence(hits []index.Hit, limit int) string {
	if len(hits) == 0 {
		return "(no matching evidence)"
	}
	if limit > len(hits) {
		limit = len(hits)
	}
	return retrieval.FormatCitations(hits[:limit], sequentialNumbers(limit), maxEvidenceRunes)
}

// evidenceBody prefers the display body, falling back to the embedded text
// when a store only populated Text.
func evidenceBody(h index.Hit) string {
	if h.Chunk.Body != "" {
		return h.Chunk.Body
	}
	return h.Chunk.Text
}

// truncateRunes cuts s to at most limit runes (not bytes), so multi-byte text
// is never split mid-character.
func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
