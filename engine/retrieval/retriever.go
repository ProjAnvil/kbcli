package retrieval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

type retriever struct {
	cfg      Settings
	sources  []Source
	complete CompleteFunc
	embedder embed.Embedder

	metaMu sync.RWMutex
	meta   CondenseMeta
}

// lane is one source's snapshot for a single Run. Its revision is read once,
// up front, so a commit in the middle of a search cannot change what it sees.
type lane struct {
	id       string
	emb      embed.Embedder
	rev      *index.Revision
	searcher interface {
		Search(string, int) ([]index.Hit, error)
	}
}

// LastCondense reports the anaphora-resolution result of the last search.
func (r *retriever) LastCondense() CondenseMeta {
	r.metaMu.RLock()
	defer r.metaMu.RUnlock()
	return r.meta
}

func newRetriever(opts Options) (TracedRetriever, error) {
	if len(opts.Sources) == 0 {
		return nil, errors.New("retrieval: sources are empty")
	}
	return &retriever{
		cfg:      opts.Settings.WithDefaults(),
		sources:  opts.Sources,
		complete: opts.Complete,
		embedder: opts.Embedder,
	}, nil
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

// lanes takes one published revision per source, once, before any query is
// embedded. A source's own embedder travels with it.
func (r *retriever) lanes() []lane {
	out := make([]lane, len(r.sources))
	for i, src := range r.sources {
		out[i] = lane{id: src.ID(), emb: src.Embedder(), rev: src.Published()}
		if searcher, ok := src.(interface {
			Search(string, int) ([]index.Hit, error)
		}); ok {
			out[i].searcher = searcher
		}
	}
	return out
}

// rawLane searches one knowledge base with one query: vector, BM25 or hybrid
// fused with today's weights and cut to candK.
func rawLane(ctx context.Context, cache *index.QueryCache, l lane, s Settings, q string, candK int, searchNanos *atomic.Int64) ([]index.Hit, error) {
	start := time.Now()
	defer func() { searchNanos.Add(int64(time.Since(start))) }()
	vectorSearch := func() ([]index.Hit, error) {
		if l.emb != nil {
			return l.rev.VectorCtx(ctx, cache, l.emb, q, candK)
		}
		if l.searcher != nil {
			return l.searcher.Search(q, candK)
		}
		return nil, fmt.Errorf("retrieval: source %q has no vector lane", l.id)
	}
	switch s.RetrievalMethod {
	case RetrievalBM25:
		return l.rev.Sparse(q, candK, s.BM25K1, s.BM25B), nil
	case RetrievalHybrid:
		vectorHits, err := vectorSearch()
		if err != nil {
			return nil, fmt.Errorf("retrieval: vector search: %w", err)
		}
		sparseHits := l.rev.Sparse(q, candK, s.BM25K1, s.BM25B)
		w := s.HybridVectorWeight
		fused := fuseRRF([][]index.Hit{vectorHits, sparseHits}, []float64{w, 1 - w}, s.RRFK)
		return take(fused, candK), nil
	default:
		hits, err := vectorSearch()
		if err != nil {
			return nil, fmt.Errorf("retrieval: vector search: %w", err)
		}
		return hits, nil
	}
}

// searchLists runs every lane of ls for q, at most s.Workers at a time, and
// returns their lists in source order. Results are tagged with their source's
// ID whenever one source cannot be told apart from another by chunk ID alone.
func searchLists(ctx context.Context, cache *index.QueryCache, s Settings, ls []lane, q string, candK int, searchNanos *atomic.Int64) ([][]index.Hit, error) {
	results := make([][]index.Hit, len(ls))
	errs := make([]error, len(ls))
	workers := s.Workers
	if workers <= 0 || workers > len(ls) {
		workers = len(ls)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, l := range ls {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, l lane) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := ctx.Err(); err != nil {
				errs[i] = err
				return
			}
			hits, err := rawLane(ctx, cache, l, s, q, candK, searchNanos)
			results[i], errs[i] = hits, err
		}(i, l)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	if len(ls) > 1 {
		for i, hits := range results {
			for j := range hits {
				hits[j].KB = ls[i].id
			}
		}
	}
	return results, nil
}

// rawFor binds one set of sources into the single-list raw search that the
// transforms and the fuse-back steps use.
func rawFor(cache *index.QueryCache, s Settings, ls []lane, candK int, searchNanos *atomic.Int64) func(context.Context, string) ([]index.Hit, error) {
	return func(ctx context.Context, q string) ([]index.Hit, error) {
		lists, err := searchLists(ctx, cache, s, ls, q, candK, searchNanos)
		if err != nil {
			return nil, err
		}
		return combineKBs(lists, candK, s.RerankEnabled), nil
	}
}

// sourceGroup is one corpus language's set of sources, searched together with
// one translated query.
type sourceGroup struct {
	to    string
	lanes []lane
}

// groupLanes groups sources by the language of their published revision, in
// first-seen order. A configured KBLanguage overrides what a revision says.
func groupLanes(ls []lane, s Settings) []sourceGroup {
	var groups []sourceGroup
	byLang := make(map[string]int)
	for _, l := range ls {
		to := l.rev.CorpusLanguage()
		if s.KBLanguage != KBLanguageAuto {
			to = s.KBLanguage
		}
		idx, ok := byLang[to]
		if !ok {
			idx = len(groups)
			byLang[to] = idx
			groups = append(groups, sourceGroup{to: to})
		}
		groups[idx].lanes = append(groups[idx].lanes, l)
	}
	return groups
}

// combineKBs makes one candidate list out of the per-source lists. With one
// source nothing changes. With rerank off, fusion by rank is the order. With
// rerank on, the lists are concatenated while they fit under candK, so the
// ranker sees every hit; above the cap they are fused by rank and cut.
func combineKBs(lists [][]index.Hit, candK int, rerankOn bool) []index.Hit {
	if len(lists) == 1 {
		return lists[0]
	}
	if !rerankOn {
		return take(fuseRRF(lists, nil, defaultRRFK), candK)
	}
	total := 0
	for _, list := range lists {
		total += len(list)
	}
	if total <= candK {
		var out []index.Hit
		for _, list := range lists {
			out = append(out, list...)
		}
		rankHits(out)
		return out
	}
	return take(fuseRRF(lists, nil, defaultRRFK), candK)
}

// mergeGroups fuses the language groups' lists by rank with equal weights.
func mergeGroups(lists [][]index.Hit, rrfK int) []index.Hit {
	if len(lists) == 1 {
		return lists[0]
	}
	return fuseRRF(lists, nil, rrfK)
}

// neighboursBySource expands each hit against the revision it came from. A
// single-source search uses its one revision as today.
func neighboursBySource(hits []index.Hit, ls []lane, n int) []index.Hit {
	if len(hits) == 0 || n <= 0 {
		return hits
	}
	if len(ls) == 1 {
		return ls[0].rev.Neighbours(hits, n)
	}
	byKB := make(map[string]*index.Revision, len(ls))
	for _, l := range ls {
		byKB[l.id] = l.rev
	}
	var out []index.Hit
	for _, h := range hits {
		if rev := byKB[h.KB]; rev != nil {
			out = append(out, rev.Neighbours([]index.Hit{h}, n)...)
			continue
		}
		out = append(out, h)
	}
	return out
}

// Run is the pipeline behind Search, SearchWithHistory and SearchQuick, and it
// reports how each stage ran: Result.Runs holds one Run per stage, in the
// order the stages ran. s is read as New reads Options.Settings, so one
// retriever serves any settings. A stage that fails falls back as it always
// did; the fallback is in its Run, never in the error.
func (r *retriever) Run(ctx context.Context, s Settings, in Input) (Result, error) {
	s = s.WithDefaults()
	ls := r.lanes()
	query, history, quick := in.Query, in.History, in.Quick
	k := in.K
	if k <= 0 {
		k = s.TopK
	}
	if k <= 0 {
		k = 6
	}
	candK := s.CandidateK
	if candK < k {
		candK = k
	}
	if s.RetrievalMethod == RetrievalHybrid && s.BM25TopK > candK {
		candK = s.BM25TopK
	}

	// Every raw search is timed. Their total is the retrieval stage, and what
	// the search phase spends outside them is the transform. The total is a
	// sum: lanes may run concurrently.
	var searchNanos atomic.Int64
	// One request-scoped cache: lanes of the same retrieval domain share a
	// query vector, so a multi-KB search calls a remote embedder once.
	queryCache := index.NewQueryCache()
	allRaw := rawFor(queryCache, s, ls, candK, &searchNanos)

	var runs []Run
	meta := CondenseMeta{Original: query}

	// Porto condense gate: resolve pronouns and ellipsis before any retrieval.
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

	translation := Run{Name: "translation", Configured: s.QueryTranslation, Ran: "same_language"}
	translatedFrom, translatedTo := "", ""
	groups := groupLanes(ls, s)
	transformCfg := s
	transformCfg.CondenseEnabled = false
	if quick {
		transformCfg.QueryTransform = TransformNone
	}
	transform := Run{Name: "transform", Configured: transformCfg.QueryTransform, Ran: "none"}
	phaseStart := time.Now()

	var hits []index.Hit
	var searchErr error
	if s.QueryTranslation == QueryTranslationOff {
		translation.Ran = "disabled"
		hits, searchErr = transformedSearch(ctx, q, history, transformCfg, r.complete, allRaw, &transform)
	} else {
		from := textLanguage(q)
		if len(groups) > 0 {
			meta.QueryLang, meta.KBLang = from, groups[0].to
		}
		groupLists := make([][]index.Hit, 0, len(groups))
		for _, group := range groups {
			gq := q
			if from != "" && group.to != "" && from != group.to &&
				(s.QueryTranslation == QueryTranslationOn || s.QueryTranslation == QueryTranslationAuto) {
				translated, terr := translateQuery(ctx, q, from, group.to, r.complete)
				switch {
				case terr == nil && translated != "":
					gq = translated
					translatedFrom, translatedTo = from, group.to
					meta.SearchQuery, meta.Translated, meta.TranslateFrom, meta.TranslateTo = translated, true, from, group.to
					translation.Ran = "applied"
				case errors.Is(terr, errTranslationUnchanged):
					// The model gave the query back as it was.
				default:
					translation.Ran, translation.Err = "skipped", terr
				}
			}
			var groupTransform Run
			list, err := transformedSearch(ctx, gq, history, transformCfg, r.complete, rawFor(queryCache, s, group.lanes, candK, &searchNanos), &groupTransform)
			if err != nil {
				searchErr = err
			}
			groupLists = append(groupLists, list)
			if groupTransform.Ran == transformCfg.QueryTransform {
				transform.Ran = groupTransform.Ran
			}
			if groupTransform.Err != nil && transform.Err == nil {
				transform.Err = groupTransform.Err
			}
		}
		hits = mergeGroups(groupLists, s.RRFK)
	}
	r.metaMu.Lock()
	r.meta.QueryLang, r.meta.KBLang = meta.QueryLang, meta.KBLang
	if translatedFrom != "" {
		r.meta.SearchQuery, r.meta.Translated = meta.SearchQuery, true
		r.meta.TranslateFrom, r.meta.TranslateTo = translatedFrom, translatedTo
	}
	r.metaMu.Unlock()
	runs = append(runs, translation)

	if searchErr != nil || hits == nil {
		// On a hard failure search the verbatim question over every source.
		hits, _ = allRaw(ctx, query)
	}
	hits = nonNil(hits)

	// The verbatim query and the untranslated condensed query are fused back
	// over every source, as with one knowledge base.
	if !quick && q != query {
		if original, oerr := allRaw(ctx, query); oerr == nil && len(original) > 0 {
			hits = fuseRRF([][]index.Hit{hits, original}, []float64{0.7, 0.3}, s.RRFK)
		}
	}
	if translatedFrom != "" {
		if original, oerr := allRaw(ctx, q); oerr == nil && len(original) > 0 {
			hits = fuseRRF([][]index.Hit{hits, original}, []float64{0.7, 0.3}, s.RRFK)
		}
	}
	retrievalRun := Run{Name: "retrieval", Configured: s.RetrievalMethod, Ran: s.RetrievalMethod, Duration: time.Duration(searchNanos.Load()), Err: searchErr}
	elapsed := time.Since(phaseStart) - retrievalRun.Duration
	if elapsed < 0 {
		elapsed = 0
	}
	transform.Duration = elapsed
	runs = append(runs, transform, retrievalRun)

	// The one rerank decides the order across knowledge bases. Its input is
	// bounded by the total candidate cap.
	if len(ls) > 1 {
		hits = take(hits, candK)
	}
	rerank := Run{Name: "rerank", Configured: "off", Ran: "off"}
	if s.RerankEnabled {
		start := time.Now()
		rerank.Configured, rerank.Ran = s.RerankType, s.RerankType
		reranked, rerankErr := rerankHitsWithEmbedder(ctx, q, hits, s, r.complete, r.embedder)
		if rerankErr == nil && reranked != nil {
			hits = reranked
		}
		rerank.Err, rerank.Duration = rerankErr, time.Since(start)
	}
	runs = append(runs, rerank)

	if s.MinScore > 0 {
		filtered := make([]index.Hit, 0, len(hits))
		for _, h := range hits {
			if h.Score >= s.MinScore {
				filtered = append(filtered, h)
			}
		}
		hits = filtered
	}

	hits = take(hits, k)
	if s.ContextExpand > 0 {
		hits = neighboursBySource(hits, ls, s.ContextExpand)
		sortByScore(hits)
		if cap := k * (2*s.ContextExpand + 1); cap > k {
			hits = take(hits, cap)
		}
	}
	rankHits(hits)
	return Result{Hits: nonNil(hits), Runs: runs, Meta: meta}, nil
}
