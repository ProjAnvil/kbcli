package index

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/sparse"
)

// Revision is one published state of a knowledge base. Every field is
// immutable once the revision is published: a writer builds a Staged copy and
// swaps a new Revision in, while a search holds one pointer for its whole run.
type Revision struct {
	num             uint64
	chunks          []Chunk // append-only slots; removed slots keep their place
	byID            map[string]int
	sources         map[string]FileState
	removed         []bool
	live            int
	totalLen        int
	sparse          *sparse.Index
	root            string
	embedderVersion string
	buildSignature  string
	sourceTag       string

	langOnce sync.Once
	lang     string
}

// NewRevision builds an immutable in-memory revision from chunks, with its
// sparse index already built. It is the source a fake Store can publish in
// tests; an index built from a file uses loadStore instead.
func NewRevision(chunks []Chunk) *Revision {
	live := make([]Chunk, len(chunks))
	removed := make([]bool, len(chunks))
	texts := make([]string, len(chunks))
	totalLen := 0
	byID := make(map[string]int, len(chunks))
	for i, c := range chunks {
		live[i] = c
		byID[c.ID] = i
		texts[i] = chunkText(c)
		totalLen += len(sparse.Tokenize(texts[i]))
	}
	return &Revision{
		num:      1,
		chunks:   live,
		byID:     byID,
		sources:  make(map[string]FileState),
		removed:  removed,
		live:     len(chunks),
		totalLen: totalLen,
		sparse:   sparse.New().Add(texts),
	}
}

// Num is the revision number.
func (r *Revision) Num() uint64 { return r.num }

// Len is the number of live chunks.
func (r *Revision) Len() int { return r.live }

// Chunks returns a deep copy of the live chunks, preserving the store's
// historical contract.
func (r *Revision) Chunks() []Chunk {
	out := make([]Chunk, 0, r.live)
	for i, c := range r.chunks {
		if r.removed[i] {
			continue
		}
		out = append(out, cloneChunk(c))
	}
	return out
}

// Sources returns a copy of the recorded source states.
func (r *Revision) Sources() map[string]FileState {
	out := make(map[string]FileState, len(r.sources))
	for path, state := range r.sources {
		out[path] = state
	}
	return out
}

// Root is the directory paths in this revision are relative to.
func (r *Revision) Root() string { return r.root }

// Vector returns the k nearest live chunks by L2 distance, using emb for the
// query. Score is 1/(1+dist): higher is better. It is the backward-compatible
// form: no context and no request-scoped cache.
func (r *Revision) Vector(emb embed.Embedder, query string, k int) ([]Hit, error) {
	return r.VectorCtx(context.Background(), nil, emb, query, k)
}

// VectorCtx is Vector with a caller context and a request-scoped query cache.
// A search creates one cache and passes it to every lane, so a retrieval
// domain shared by several knowledge bases embeds its query once.
func (r *Revision) VectorCtx(ctx context.Context, cache *QueryCache, emb embed.Embedder, query string, k int) ([]Hit, error) {
	if k <= 0 {
		k = defaultTopK
	}
	dim := emb.Dim()
	qvec, err := QueryVector(ctx, emb, cache, query)
	if err != nil {
		return nil, fmt.Errorf("index: embed query: %w", err)
	}
	if len(qvec) != dim {
		return nil, fmt.Errorf("index: query vector has dim %d, want %d", len(qvec), dim)
	}
	type scored struct {
		chunk Chunk
		dist  float64
		score float64
	}
	candidates := make([]scored, 0, r.live)
	for i, c := range r.chunks {
		if r.removed[i] || len(c.Vector) != dim {
			continue
		}
		var sum float64
		for j := 0; j < dim; j++ {
			d := float64(qvec[j]) - float64(c.Vector[j])
			sum += d * d
		}
		dist := math.Sqrt(sum)
		candidates = append(candidates, scored{chunk: c, dist: dist, score: 1.0 / (1.0 + dist)})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].chunk.ID < candidates[j].chunk.ID
	})
	if k > len(candidates) {
		k = len(candidates)
	}
	hits := make([]Hit, 0, k)
	for i := 0; i < k; i++ {
		c := candidates[i]
		hits = append(hits, Hit{
			Rank:  i + 1,
			Score: c.score,
			Dist:  c.dist,
			Chunk: cloneChunk(c.chunk),
		})
	}
	return hits, nil
}

// Sparse scores live documents with Lucene BM25. The postings belong to this
// revision and are never rebuilt by a search.
func (r *Revision) Sparse(query string, k int, k1, b float64) []Hit {
	if r == nil || r.live == 0 || k <= 0 {
		return []Hit{}
	}
	scored := r.sparse.Search(r.removed, r.live, r.totalLen, query, k, k1, b)
	hits := make([]Hit, 0, len(scored))
	for i, s := range scored {
		hits = append(hits, Hit{
			Rank:  i + 1,
			Score: s.Score,
			Chunk: cloneChunk(r.chunks[s.Doc]),
		})
	}
	return hits
}

// CorpusLanguage infers the dominant language once, on first use, from the
// live chunks. The result is cached on the immutable revision.
func (r *Revision) CorpusLanguage() string {
	if r == nil {
		return ""
	}
	r.langOnce.Do(func() { r.lang = corpusLanguage(r.chunks, r.removed) })
	return r.lang
}

// Neighbours appends the chunks within n places of each hit in its own source.
// It is the retriever's context expansion without a deep copy of the corpus.
func (r *Revision) Neighbours(hits []Hit, n int) []Hit {
	if len(hits) == 0 || n <= 0 {
		return hits
	}
	bySource := make(map[string][]int)
	for i, c := range r.chunks {
		if !r.removed[i] {
			bySource[c.Source] = append(bySource[c.Source], i)
		}
	}
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h.Chunk.ID] = true
	}
	out := append([]Hit{}, hits...)
	for _, h := range hits {
		for _, pos := range bySource[h.Chunk.Source] {
			c := r.chunks[pos]
			if seen[c.ID] {
				continue
			}
			delta := c.Ordinal - h.Chunk.Ordinal
			if delta < -n || delta > n {
				continue
			}
			seen[c.ID] = true
			out = append(out, Hit{
				Score: h.Score * 0.5,
				Dist:  h.Dist,
				Chunk: cloneChunk(c),
			})
		}
	}
	return out
}

// Staged is the next revision, built off to the side. Its fields are a copy
// of the published revision; vectors and untouched postings are shared.
type Staged struct {
	rev             *Revision
	emb             embed.Embedder
	chunks          []Chunk
	byID            map[string]int
	sources         map[string]FileState
	removed         []bool
	live            int
	totalLen        int
	sparse          *sparse.Index
	root            string
	embedderVersion string
	buildSignature  string
	sourceTag       string
	changed         bool
}

// newStaged copies the published revision. When the lineage holds more
// removed slots than live chunks it compacts first: the sparse index is
// rebuilt from the live chunks and slots are renumbered. That is the only
// whole rebuild, and it happens in a writer never on a search.
func newStaged(rev *Revision, emb embed.Embedder) *Staged {
	st := &Staged{
		rev:             rev,
		emb:             emb,
		byID:            make(map[string]int, len(rev.byID)),
		sources:         make(map[string]FileState, len(rev.sources)),
		sparse:          rev.sparse,
		root:            rev.root,
		embedderVersion: rev.embedderVersion,
		buildSignature:  rev.buildSignature,
		sourceTag:       rev.sourceTag,
		live:            rev.live,
		totalLen:        rev.totalLen,
	}
	for path, state := range rev.sources {
		st.sources[path] = state
	}
	for id, pos := range rev.byID {
		st.byID[id] = pos
	}
	if len(rev.removed) > rev.live && len(rev.chunks) > 0 {
		st.compact()
		return st
	}
	st.chunks = append([]Chunk(nil), rev.chunks...)
	st.removed = append([]bool(nil), rev.removed...)
	return st
}

func (st *Staged) compact() {
	st.chunks = make([]Chunk, 0, st.live)
	st.removed = make([]bool, 0, st.live)
	st.byID = make(map[string]int, st.live)
	ix := sparse.New()
	texts := make([]string, 0, st.live)
	for i, c := range st.rev.chunks {
		if st.rev.removed[i] {
			continue
		}
		st.byID[c.ID] = len(st.chunks)
		st.chunks = append(st.chunks, c)
		st.removed = append(st.removed, false)
		texts = append(texts, chunkText(c))
	}
	st.sparse = ix.Add(texts)
}

// Add embeds chunks without holding a store lock, then patches the staged
// copy: replaced and removed documents keep their slots but are marked dead,
// and the new documents are appended with fresh postings.
func (st *Staged) Add(chunks []Chunk) error {
	if len(chunks) == 0 {
		return nil
	}
	texts := make([]string, len(chunks))
	for i := range chunks {
		texts[i] = chunks[i].Text
	}
	dim := st.emb.Dim()
	vectors := make([][]float32, len(chunks))
	for start := 0; start < len(texts); start += addBatchSize {
		end := start + addBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch, err := embed.EmbedDocuments(st.emb, texts[start:end])
		if err != nil {
			return fmt.Errorf("index: embed batch [%d:%d]: %w", start, end, err)
		}
		if len(batch) != end-start {
			return fmt.Errorf("index: embed batch [%d:%d]: got %d vectors, want %d", start, end, len(batch), end-start)
		}
		for i, v := range batch {
			if len(v) != dim {
				return fmt.Errorf("index: embed batch [%d:%d]: vector %d has dim %d, want %d", start, end, i, len(v), dim)
			}
			vectors[start+i] = append([]float32(nil), v...)
		}
	}
	prepared := make([]Chunk, len(chunks))
	for i := range chunks {
		prepared[i] = cloneChunk(chunks[i])
		prepared[i].Vector = vectors[i]
	}
	for _, c := range prepared {
		st.retire(c.ID)
		pos := len(st.chunks)
		st.chunks = append(st.chunks, c)
		st.removed = append(st.removed, false)
		st.byID[c.ID] = pos
		text := chunkText(c)
		st.sparse = st.sparse.Add([]string{text})
		st.live++
		st.totalLen += len(sparse.Tokenize(text))
		st.changed = true
	}
	return nil
}

// retire marks the current document of id, if any, as removed.
func (st *Staged) retire(id string) {
	pos, ok := st.byID[id]
	if !ok || st.removed[pos] {
		return
	}
	st.removed[pos] = true
	st.live--
	st.totalLen -= int(st.sparse.DocLen(pos))
	delete(st.byID, id)
}

// DropSource retires every live chunk of path and drops its recorded state.
func (st *Staged) DropSource(path string) {
	delete(st.sources, path)
	for i, c := range st.chunks {
		if st.removed[i] || c.Source != path {
			continue
		}
		st.retire(c.ID)
		st.changed = true
	}
}

// SetSource records a file state. It never changes the chunk set.
func (st *Staged) SetSource(state FileState) {
	st.sources[state.Path] = state
}

// SetBuildSignature records the build signature of the staged revision.
func (st *Staged) SetBuildSignature(sig string) { st.buildSignature = sig }

// SetSourceTag records the host's fingerprint of the staged revision.
func (st *Staged) SetSourceTag(tag string) { st.sourceTag = tag }

// Len is the number of live chunks in the staged revision.
func (st *Staged) Len() int { return st.live }

// SetRevisionBase carries the number of a previous published revision into
// this staged copy, so a rebuild from a fresh store continues the lineage.
func (st *Staged) SetRevisionBase(num uint64) {
	st.rev = &Revision{num: num}
}

// freeze turns the staged copy into an immutable revision. Metadata-only
// changes keep the number; a change to the chunk set advances it.
func (st *Staged) freeze() *Revision {
	num := st.rev.num
	if st.changed {
		num++
	}
	return &Revision{
		num:             num,
		chunks:          st.chunks,
		byID:            st.byID,
		sources:         st.sources,
		removed:         st.removed,
		live:            st.live,
		totalLen:        st.totalLen,
		sparse:          st.sparse,
		root:            st.root,
		embedderVersion: st.embedderVersion,
		buildSignature:  st.buildSignature,
		sourceTag:       st.sourceTag,
	}
}

// chunkText is the text a chunk is indexed by for BM25.
func chunkText(c Chunk) string {
	if c.Body != "" {
		return c.Body
	}
	return c.Text
}

// truncateRunes clips s to at most n runes.
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// corpusLanguage infers the dominant language from the live chunks of a
// corpus. It samples chunk bodies, so an existing index needs no new metadata.
func corpusLanguage(chunks []Chunk, removed []bool) string {
	votes := map[string]float64{}
	for i := range chunks {
		if len(removed) > i && removed[i] {
			continue
		}
		lang := chunkLanguage(chunks[i])
		switch lang {
		case "en", "zh":
			votes[lang]++
		}
	}
	en, zh := votes["en"], votes["zh"]
	if en == 0 && zh == 0 {
		return ""
	}
	if zh >= en {
		return "zh"
	}
	return "en"
}

// chunkLanguage uses explicit metadata when present, otherwise classifies the
// chunk by dominant script. Chunk-level votes avoid long code samples and
// identifier-heavy files skewing the whole corpus toward English.
func chunkLanguage(chunk Chunk) string {
	for _, key := range []string{"language", "lang"} {
		if lang := strings.ToLower(strings.TrimSpace(chunk.Metadata[key])); lang != "" {
			switch {
			case lang == "zh", strings.HasPrefix(lang, "zh-"), lang == "cmn", strings.HasPrefix(lang, "cmn-"):
				return "zh"
			case lang == "en", strings.HasPrefix(lang, "en-"):
				return "en"
			}
		}
	}
	text := truncateRunes(chunkText(chunk), 400)
	han, latin := 0, 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.IsLetter(r):
			latin++
		}
	}
	if han == 0 && latin == 0 {
		return ""
	}
	if han >= 3 && float64(han)/float64(han+latin) > 0.15 {
		return "zh"
	}
	if latin >= 10 {
		return "en"
	}
	return ""
}
