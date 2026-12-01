package retrieval

import (
	"sort"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// defaultRRFK is Porto's reciprocal-rank smoothing constant.
const defaultRRFK = 60

// hitKey is the identity of a hit: a chunk ID is unique only inside its
// knowledge base, so the pair is needed when several are searched.
func hitKey(h index.Hit) string {
	return h.KB + "\x00" + h.Chunk.ID
}

// lessHit orders hits by descending score, then by knowledge base and chunk
// ID so equal scores have one deterministic order.
func lessHit(a, b index.Hit) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.KB != b.KB {
		return a.KB < b.KB
	}
	return a.Chunk.ID < b.Chunk.ID
}

type fusedHit struct {
	hit   index.Hit
	score float64
}

// fuseRRF merges ranked lists with weighted reciprocal rank fusion. Porto
// amplifies the candidate pool before this step and uses 1/(k+rank) per list.
// Scores are normalized by the maximum into (0, 1].
func fuseRRF(rankings [][]index.Hit, weights []float64, k int) []index.Hit {
	if len(rankings) == 0 {
		return []index.Hit{}
	}
	if k <= 0 {
		k = defaultRRFK
	}
	if len(weights) != len(rankings) {
		weights = make([]float64, len(rankings))
		for i := range weights {
			weights[i] = 1
		}
	}

	byID := make(map[string]*fusedHit)
	var order []string
	for i, list := range rankings {
		w := weights[i]
		for j, h := range list {
			id := hitKey(h)
			rank := h.Rank
			if rank <= 0 {
				rank = j + 1
			}
			acc := byID[id]
			if acc == nil {
				acc = &fusedHit{hit: h}
				byID[id] = acc
				order = append(order, id)
			}
			acc.score += w / float64(k+rank)
		}
	}

	out := make([]fusedHit, 0, len(order))
	maxScore := 0.0
	for _, id := range order {
		acc := byID[id]
		if acc.score > maxScore {
			maxScore = acc.score
		}
		out = append(out, *acc)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score == out[j].score {
			return lessHit(out[i].hit, out[j].hit)
		}
		return out[i].score > out[j].score
	})

	hits := make([]index.Hit, 0, len(out))
	for i, f := range out {
		score := 0.0
		if maxScore > 0 {
			score = f.score / maxScore
		}
		h := f.hit
		h.Rank = i + 1
		h.Score = score
		hits = append(hits, h)
	}
	return hits
}

// take returns at most n hits. A non-positive n means no truncation.
func take(hits []index.Hit, n int) []index.Hit {
	if n <= 0 || n >= len(hits) {
		return hits
	}
	return hits[:n]
}

// rankHits assigns a dense 1-based rank after any ordering change.
func rankHits(hits []index.Hit) {
	for i := range hits {
		hits[i].Rank = i + 1
	}
}

// sortByScore orders hits by descending score. Ties break on the (KB, chunk
// ID) pair so the order is deterministic across runs and platforms.
func sortByScore(hits []index.Hit) {
	sort.SliceStable(hits, func(i, j int) bool { return lessHit(hits[i], hits[j]) })
}
