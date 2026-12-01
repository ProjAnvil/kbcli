// Package sparse holds the append-only BM25 postings of an index revision.
// Adding documents clones the postings map and copies only the term slices the
// new documents touch; untouched slices are shared with earlier revisions.
package sparse

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Posting is one document's term frequency for a term.
type Posting struct {
	Doc int32
	TF  float32
}

// Index is an append-only set of postings and document lengths. The zero value
// is not ready for use: call New.
type Index struct {
	postings map[string][]Posting
	docLens  []int32
}

// New returns an empty index.
func New() *Index {
	return &Index{postings: make(map[string][]Posting)}
}

// Add appends one document per text and returns the next index. The receiver
// never changes; Add of no texts returns the receiver.
func (ix *Index) Add(texts []string) *Index {
	if len(texts) == 0 {
		return ix
	}
	next := &Index{
		postings: make(map[string][]Posting, len(ix.postings)),
		docLens:  append([]int32(nil), ix.docLens...),
	}
	for term, postings := range ix.postings {
		next.postings[term] = postings
	}
	copied := make(map[string]bool)
	for _, text := range texts {
		doc := int32(len(next.docLens))
		tokens := Tokenize(text)
		next.docLens = append(next.docLens, int32(len(tokens)))
		tf := make(map[string]int, len(tokens))
		for _, token := range tokens {
			tf[token]++
		}
		for term, n := range tf {
			if !copied[term] {
				next.postings[term] = append([]Posting(nil), ix.postings[term]...)
				copied[term] = true
			}
			next.postings[term] = append(next.postings[term], Posting{Doc: doc, TF: float32(n)})
		}
	}
	return next
}

// DocLen returns the token length of one document, including removed ones.
func (ix *Index) DocLen(doc int) int32 {
	if ix == nil || doc < 0 || doc >= len(ix.docLens) {
		return 0
	}
	return ix.docLens[doc]
}

// Docs returns the number of documents ever appended, including removed ones.
func (ix *Index) Docs() int {
	if ix == nil {
		return 0
	}
	return len(ix.docLens)
}

// Scored is one document's normalized Lucene BM25 score.
type Scored struct {
	Doc   int32
	Score float64
}

// Search scores live documents and normalizes into (0, 1]. removed is indexed
// by document; live is the number of false entries and totalLen the sum of
// their token lengths. Document frequency is counted from live postings only.
func (ix *Index) Search(removed []bool, live, totalLen int, query string, k int, k1, b float64) []Scored {
	if ix == nil || live <= 0 || k <= 0 {
		return []Scored{}
	}
	if k1 <= 0 {
		k1 = 1.5
	}
	if b < 0 || b > 1 {
		b = 0.75
	}
	n := float64(live)
	avgdl := float64(totalLen) / float64(live)
	scored := make(map[int32]float64)
	for _, term := range Tokenize(query) {
		postings := ix.postings[term]
		df := 0
		for _, p := range postings {
			if int(p.Doc) < len(removed) && removed[p.Doc] {
				continue
			}
			df++
		}
		if df == 0 {
			continue
		}
		idf := math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
		for _, p := range postings {
			if int(p.Doc) < len(removed) && removed[p.Doc] {
				continue
			}
			dl := float64(ix.DocLen(int(p.Doc)))
			denom := float64(p.TF) + k1*(1-b+b*dl/maxFloat(avgdl, 1))
			if denom <= 0 {
				continue
			}
			scored[p.Doc] += idf * (float64(p.TF) * (k1 + 1)) / denom
		}
	}

	docs := make([]int32, 0, len(scored))
	for doc := range scored {
		docs = append(docs, doc)
	}
	sort.Slice(docs, func(i, j int) bool {
		if scored[docs[i]] == scored[docs[j]] {
			return docs[i] < docs[j]
		}
		return scored[docs[i]] > scored[docs[j]]
	})
	if len(docs) > k {
		docs = docs[:k]
	}
	maxScore := 0.0
	for _, doc := range docs {
		if scored[doc] > maxScore {
			maxScore = scored[doc]
		}
	}
	out := make([]Scored, 0, len(docs))
	for _, doc := range docs {
		score := 0.0
		if maxScore > 0 {
			score = scored[doc] / maxScore
		}
		out = append(out, Scored{Doc: doc, Score: score})
	}
	return out
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// isCJK reports whether r is a CJK unified ideograph. Porto's tokenizer
// emits single characters plus adjacent bigrams for these runs so Chinese
// queries match without a word segmenter.
func isCJK(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF
}

// Tokenize splits text into lowercase word tokens. When a token contains CJK
// characters, each character and each adjacent bigram is emitted too. This is
// the portable Go form of Porto's TOKEN_RE + CJK bigram tokenizer.
func Tokenize(text string) []string {
	runes := []rune(strings.ToLower(text))
	var out []string
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		word := string(runes[start:end])
		start = -1
		if word == "" {
			return
		}
		out = append(out, word)
		var cjk []rune
		for _, r := range []rune(word) {
			if isCJK(r) {
				cjk = append(cjk, r)
			}
		}
		if len(cjk) == 0 {
			return
		}
		for _, r := range cjk {
			out = append(out, string(r))
		}
		for i := 0; i+1 < len(cjk); i++ {
			out = append(out, string(cjk[i:i+2]))
		}
	}
	for i, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(runes))
	return out
}
