package index

// defaultTopK is used when callers pass k <= 0.
const defaultTopK = 6

// Search embeds the query and returns the k nearest chunks by L2 distance.
//
// Retrieval is a brute-force linear scan: every stored vector is compared to
// the query vector, so a query costs O(n*d) where n is the number of chunks
// and d the vector width. This is deliberately simple (no index-build step,
// exact results). Cost grows linearly with the corpus; larger corpora may need
// an approximate-nearest-neighbour structure (HNSW/IVF), at the cost of extra
// complexity and a recall trade-off. Following the Sentia convention,
// score = 1/(1+dist): higher is better. An empty query is a valid string and
// is embedded normally.
func (s *store) Search(query string, k int) ([]Hit, error) {
	// A search takes the published revision once and reads only it. The
	// embedder works off to the side of that immutable snapshot.
	return s.Published().Vector(s.emb, query, k)
}
