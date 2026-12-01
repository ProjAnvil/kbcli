package retrieval

import "github.com/ProjAnvil/kbcli/engine/sparse"

// tokenize keeps the retrieval-level name for the tokenizer that now lives
// beside the BM25 postings in the sparse package. A revision owns its postings;
// the pipeline only tokenizes queries and passes parameters at search time.
func tokenize(text string) []string {
	return sparse.Tokenize(text)
}
