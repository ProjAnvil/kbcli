package retrieval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/index"
)

type retriever struct {
	cfg      Settings
	store    index.Store
	complete CompleteFunc
	embedder embed.Embedder

	mu     sync.Mutex
	idx    *bm25Index
	metaMu sync.RWMutex
	meta   CondenseMeta

	langMu  sync.RWMutex
	langRev uint64
	lang    string
}

// LastCondense reports the anaphora-resolution result of the last search.
func (r *retriever) LastCondense() CondenseMeta {
	r.metaMu.RLock()
	defer r.metaMu.RUnlock()
	return r.meta
}

func newRetriever(opts Options) (TracedRetriever, error) {
	if opts.Store == nil {
		return nil, errors.New("retrieval: store is nil")
	}
	return &retriever{
		cfg:      opts.Settings.WithDefaults(),
		store:    opts.Store,
		complete: opts.Complete,
		embedder: opts.Embedder,
	}, nil
}

// ensureBM25 returns the sparse index, rebuilt when the store revision or the
// BM25 parameters changed since it was built.
func (r *retriever) ensureBM25(k1, b float64) *bm25Index {
	rev := r.store.Revision()
	k1, b = bm25Params(k1, b)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.idx != nil && r.idx.rev == rev && r.idx.k1 == k1 && r.idx.b == b {
		return r.idx
	}
	r.idx = newBM25Index(r.store.Chunks(), k1, b, rev)
	return r.idx
}

// corpusLanguage is the language of the corpus: kbLanguage when it names one,
// and otherwise the dominant language of the chunks, inferred once per
// revision.
func (r *retriever) corpusLanguage(kbLanguage string) string {
	if r.store == nil {
		return ""
	}
	if kbLanguage != KBLanguageAuto {
		return kbLanguage
	}
	rev := r.store.Revision()
	r.langMu.RLock()
	if r.langRev == rev {
		lang := r.lang
		r.langMu.RUnlock()
		return lang
	}
	r.langMu.RUnlock()

	lang := corpusLanguage(r.store.Chunks())
	r.langMu.Lock()
	r.langRev, r.lang = rev, lang
	r.langMu.Unlock()
	return lang
}

// Search implements Retriever.Search with the settings the retriever was built
// with. Run is the pipeline, and it reports how each stage ran.
func (r *retriever) Search(ctx context.Context, query string, k int) ([]index.Hit, error) {
	res, err := r.Run(ctx, r.cfg, Input{Query: query, K: k})
	return res.Hits, err
}

// SearchQuick implements the quick_rag route: verbatim query, no condense and
// no query transform. Scoring, reranking and context expansion still apply.
func (r *retriever) SearchQuick(ctx context.Context, query string, k int) ([]index.Hit, error) {
	res, err := r.Run(ctx, r.cfg, Input{Query: query, K: k, Quick: true})
	return res.Hits, err
}

func (r *retriever) SearchWithHistory(ctx context.Context, query string, k int, history []Turn) ([]index.Hit, error) {
	res, err := r.Run(ctx, r.cfg, Input{Query: query, K: k, History: history})
	return res.Hits, err
}

// Run is the pipeline behind Search, SearchWithHistory and SearchQuick, and it
// reports how each stage ran: Result.Runs holds one Run per stage, in the
// order the stages ran. s is read as New reads Options.Settings, so one
// retriever serves any settings. A stage that fails falls back as it always
// did; the fallback is in its Run, never in the error.
func (r *retriever) Run(ctx context.Context, s Settings, in Input) (Result, error) {
	s = s.WithDefaults()
	query, history, quick := in.Query, in.History, in.Quick
	k := in.K
	if k <= 0 {
		k = s.TopK
	}
	if k <= 0 {
		k = 6
	}
	// Production RAG widens the candidate pool before reranking: TopK only
	// bounds the final evidence set. With the old candK == k the reranker could
	// only reorder the same handful of hits the vector search already picked,
	// so a miss in the first stage could never be recovered downstream.
	candK := s.CandidateK
	if candK < k {
		candK = k
	}
	if s.RetrievalMethod == RetrievalHybrid && s.BM25TopK > candK {
		candK = s.BM25TopK
	}

	// Every raw search is timed. Their total is the retrieval stage, and what
	// the search phase spends outside them is the transform.
	var searchTime time.Duration
	rawSearch := func(ctx context.Context, q string) ([]index.Hit, error) {
		start := time.Now()
		defer func() { searchTime += time.Since(start) }()
		switch s.RetrievalMethod {
		case RetrievalBM25:
			return r.ensureBM25(s.BM25K1, s.BM25B).search(q, candK), nil
		case RetrievalHybrid:
			vectorHits, err := r.store.Search(q, candK)
			if err != nil {
				return nil, fmt.Errorf("retrieval: vector search: %w", err)
			}
			sparseHits := r.ensureBM25(s.BM25K1, s.BM25B).search(q, candK)
			w := s.HybridVectorWeight
			fused := fuseRRF(
				[][]index.Hit{vectorHits, sparseHits},
				[]float64{w, 1 - w},
				s.RRFK,
			)
			return take(fused, candK), nil
		default:
			hits, err := r.store.Search(q, candK)
			if err != nil {
				return nil, fmt.Errorf("retrieval: vector search: %w", err)
			}
			return hits, nil
		}
	}

	var runs []Run
	// meta is the condense of this run, for Result.Meta. LastCondense keeps
	// reporting r.meta, which is written where it always was.
	meta := CondenseMeta{Original: query}

	// Porto condense gate: resolve pronouns and ellipsis before any retrieval.
	// A nil LLM falls back to a rule-based anchor rewrite, so anaphora handling
	// also works offline. The quick_rag route skips this gate entirely.
	q := query
	condense := Run{Name: "condense", Configured: onOff(s.CondenseEnabled), Ran: "not_needed"}
	if !quick {
		start := time.Now()
		q, meta, condense.Err = resolveQuery(ctx, query, history, s, r.complete)
		condense.Duration = time.Since(start)
		if meta.Applied {
			condense.Ran = meta.Method
		}
		r.metaMu.Lock()
		r.meta = meta
		r.metaMu.Unlock()
	}
	runs = append(runs, condense)

	searchQ := q
	translatedFrom := ""
	translatedTo := ""
	translation := Run{Name: "translation", Configured: s.QueryTranslation, Ran: "same_language"}
	// quick_rag skips condense and query transforms, but query translation is
	// language alignment, not expansion. It must still run in cross-language
	// setups or simple definitional questions silently fail across languages.
	if s.QueryTranslation == QueryTranslationOff {
		translation.Ran = "disabled"
	} else {
		start := time.Now()
		from := textLanguage(q)
		to := r.corpusLanguage(s.KBLanguage)
		meta.QueryLang, meta.KBLang = from, to
		r.metaMu.Lock()
		r.meta.QueryLang, r.meta.KBLang = from, to
		r.metaMu.Unlock()
		if from != "" && to != "" && from != to &&
			(s.QueryTranslation == QueryTranslationOn || s.QueryTranslation == QueryTranslationAuto) {
			translated, terr := translateQuery(ctx, q, from, to, r.complete)
			switch {
			case terr == nil && translated != "":
				searchQ = translated
				translatedFrom, translatedTo = from, to
				meta.SearchQuery, meta.Translated, meta.TranslateFrom, meta.TranslateTo = translated, true, from, to
				r.metaMu.Lock()
				r.meta.SearchQuery = translated
				r.meta.Translated = true
				r.meta.TranslateFrom = translatedFrom
				r.meta.TranslateTo = translatedTo
				r.metaMu.Unlock()
				translation.Ran = "applied"
			case errors.Is(terr, errTranslationUnchanged):
				// The model gave the query back as it was: no translation
				// was needed, which is an outcome, not a fallback.
			default:
				translation.Ran, translation.Err = "skipped", terr
			}
		}
		translation.Duration = time.Since(start)
	}
	runs = append(runs, translation)

	transformCfg := s
	transformCfg.CondenseEnabled = false
	if quick {
		transformCfg.QueryTransform = TransformNone
	}
	transform := Run{Name: "transform", Configured: transformCfg.QueryTransform, Ran: "none"}
	phaseStart := time.Now()
	hits, searchErr := transformedSearch(ctx, searchQ, history, transformCfg, r.complete, rawSearch, &transform)
	if searchErr != nil || hits == nil {
		// On a hard failure search the verbatim question, not the condensed
		// rewrite, so a bad anaphora resolution cannot erase the real query.
		hits, _ = rawSearch(ctx, query)
	}
	hits = nonNil(hits)

	// Anaphora resolution rewrites the question into a standalone query, but a
	// wrong rewrite must degrade recall gradually rather than replace it. Fuse
	// the verbatim query back in with a smaller weight whenever q differs.
	if !quick && q != query {
		if original, oerr := rawSearch(ctx, query); oerr == nil && len(original) > 0 {
			hits = fuseRRF([][]index.Hit{hits, original}, []float64{0.7, 0.3}, s.RRFK)
		}
	}
	if translatedFrom != "" {
		if original, oerr := rawSearch(ctx, q); oerr == nil && len(original) > 0 {
			hits = fuseRRF([][]index.Hit{hits, original}, []float64{0.7, 0.3}, s.RRFK)
		}
	}
	retrieval := Run{Name: "retrieval", Configured: s.RetrievalMethod, Ran: s.RetrievalMethod, Duration: searchTime, Err: searchErr}
	transform.Duration = time.Since(phaseStart) - searchTime
	runs = append(runs, transform, retrieval)

	rerank := Run{Name: "rerank", Configured: "off", Ran: "off"}
	if s.RerankEnabled {
		start := time.Now()
		rerank.Configured, rerank.Ran = s.RerankType, s.RerankType
		// Rerank in the same language as the evidence search. With a
		// translated query, reranking on the original language reintroduces
		// the query-language bias translation was meant to remove.
		reranked, rerankErr := rerankHitsWithEmbedder(ctx, searchQ, hits, s, r.complete, r.embedder)
		if rerankErr == nil && reranked != nil {
			hits = reranked
		}
		rerank.Err, rerank.Duration = rerankErr, time.Since(start)
	}
	runs = append(runs, rerank)

	// min_score must run AFTER reranking: rerankHits normalizes logits back to
	// 0..1, so the threshold compares like with like. Filtering before rerank
	// also threw away candidates the reranker could have rescued.
	if s.MinScore > 0 {
		filtered := make([]index.Hit, 0, len(hits))
		for _, h := range hits {
			if h.Score >= s.MinScore {
				filtered = append(filtered, h)
			}
		}
		hits = filtered
	}

	// Bound the primary evidence first. Context expansion adds neighbouring
	// chunks as EXTRA evidence; the old code appended them and then truncated
	// straight back to k, discarding every neighbour it had just added.
	hits = take(hits, k)
	if s.ContextExpand > 0 {
		hits = r.expand(hits, s.ContextExpand)
		sortByScore(hits)
		if cap := k * (2*s.ContextExpand + 1); cap > k {
			hits = take(hits, cap)
		}
	}
	rankHits(hits)
	return Result{Hits: nonNil(hits), Runs: runs, Meta: meta}, nil
}

// expand appends the chunks within window places of each hit in its own
// source. Porto does not do this; it is a kbcli extension that restores
// context around a narrow hit.
func (r *retriever) expand(hits []index.Hit, window int) []index.Hit {
	if len(hits) == 0 {
		return hits
	}
	all := r.store.Chunks()
	bySource := make(map[string][]index.Chunk)
	for _, c := range all {
		bySource[c.Source] = append(bySource[c.Source], c)
	}

	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h.Chunk.ID] = true
	}
	out := append([]index.Hit{}, hits...)
	for _, h := range hits {
		for _, c := range bySource[h.Chunk.Source] {
			if seen[c.ID] {
				continue
			}
			delta := c.Ordinal - h.Chunk.Ordinal
			if delta < -window || delta > window {
				continue
			}
			seen[c.ID] = true
			out = append(out, index.Hit{
				Score: h.Score * 0.5,
				Dist:  h.Dist,
				Chunk: c,
			})
		}
	}
	return out
}
