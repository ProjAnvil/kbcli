// Package retrieval ports the Porto RAG retrieval optimizations to Go:
// BM25 sparse search with CJK bigram tokenization, weighted RRF fusion,
// query transforms, reranking, and context budget trimming.
package retrieval

import (
	"context"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// CompleteFunc is one LLM completion. A nil CompleteFunc disables every
// LLM-backed optimization and the pipeline fails open to plain retrieval.
type CompleteFunc func(ctx context.Context, system, user string) (string, error)

// Source is one knowledge base's published state. ID is "" for a
// single-source retriever; otherwise it tags every hit from that source.
// Embedder is the one the source's vectors were built with: each source
// embeds its queries with it (spec §19 ruling 3).
type Source interface {
	Published() *index.Revision
	ID() string
	Embedder() embed.Embedder
}

// Single wraps a Store as a source with no ID. A store that exposes a
// published revision supplies it; any other store is sampled once per Run.
func Single(store index.Store) Source {
	return singleSource{store: store}
}

type singleSource struct{ store index.Store }

func (s singleSource) Published() *index.Revision {
	if src, ok := s.store.(index.Source); ok {
		return src.Published()
	}
	return index.NewRevision(s.store.Chunks())
}

func (s singleSource) ID() string { return "" }

func (s singleSource) Embedder() embed.Embedder {
	if src, ok := s.store.(interface{ Embedder() embed.Embedder }); ok {
		return src.Embedder()
	}
	return nil
}

// Search is the vector lane of a source that has one. A source without a
// Search method is searched from its published revision alone.
func (s singleSource) Search(query string, k int) ([]index.Hit, error) {
	return s.store.Search(query, k)
}

// Options configures a Retriever.
type Options struct {
	// Settings drives the pipeline. New fills the fields that are left unset
	// (see WithDefaults).
	Settings Settings
	Sources  []Source // one or more
	Complete CompleteFunc
	// Embedder is the request's embedder: when it supports token embeddings,
	// the single local MaxSim reranker can reuse it instead of loading a
	// second model. It never embeds a knowledge base's queries.
	Embedder embed.Embedder
}

// CondenseMeta describes one anaphora-resolution step. Method is "llm",
// "rule" or empty when no rewrite happened.
type CondenseMeta struct {
	Applied       bool
	Original      string
	Rewritten     string
	Method        string
	SearchQuery   string
	QueryLang     string
	KBLang        string
	Translated    bool
	TranslateFrom string
	TranslateTo   string
}

// CondenseReporter is an optional Retriever extension. The agent uses it to
// surface the rewrite in the TUI without changing the Retriever interface.
type CondenseReporter interface {
	LastCondense() CondenseMeta
}

// QuickRetriever is an optional Retriever extension for Porto's quick_rag
// route. It skips condense and query transforms and searches the original
// question verbatim. Retrievers without this method fall back to Search.
type QuickRetriever interface {
	SearchQuick(ctx context.Context, query string, k int) ([]index.Hit, error)
}

// Turn is one chat message used by the condense query transform.
type Turn struct {
	Role    string
	Content string
}

// Retriever returns ranked evidence for a query.
type Retriever interface {
	// Search runs the full optimization pipeline for a standalone query.
	Search(ctx context.Context, query string, k int) ([]index.Hit, error)
	// SearchWithHistory also enables the condense transform, which resolves
	// pronouns from recent turns. Role is "user" or "assistant".
	SearchWithHistory(ctx context.Context, query string, k int, history []Turn) ([]index.Hit, error)
}

// New builds a retriever that reports how each stage ran (TracedRetriever).
// Implemented in retriever.go.
func New(opts Options) (TracedRetriever, error) {
	return newRetriever(opts)
}

// Tokenize splits text into lowercase word tokens plus, for CJK runs, single
// characters and adjacent bigrams. Implemented in bm25.go.
func Tokenize(text string) []string {
	return tokenize(text)
}

// FuseRRF merges ranked lists with weighted reciprocal rank fusion. Rankings
// and weights must have the same length. Implemented in rrf.go.
func FuseRRF(rankings [][]index.Hit, weights []float64, k int) []index.Hit {
	return fuseRRF(rankings, weights, k)
}

// TrimToBudget drops and truncates parts from the end until the joined text
// fits budget runes. Implemented in context.go.
func TrimToBudget(parts []string, budget int) []string {
	return trimToBudget(parts, budget)
}

// FormatSources renders hits as numbered citations for the agent prompt.
// Implemented in context.go.
func FormatSources(hits []index.Hit, perChunk int) string {
	return formatSources(hits, perChunk)
}

// FormatCitations renders hits with stable 1-based citation numbers supplied
// by the agent's citation ledger. Both the grounded prompt and the kb_search
// tool use it, so a [n] in an answer always refers to the same chunk.
// Implemented in context.go.
func FormatCitations(hits []index.Hit, numbers []int, perChunk int) string {
	return formatCitations(hits, numbers, perChunk)
}

// FormatCitationParts returns one prompt part per citation. Passing these as
// separate parts to TrimToBudget preserves numbering when the budget trims.
// Implemented in context.go.
func FormatCitationParts(hits []index.Hit, numbers []int, perChunk int) []string {
	return formatCitationParts(hits, numbers, perChunk)
}
