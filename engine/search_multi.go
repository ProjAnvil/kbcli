package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// searchMany is Search over several knowledge bases. Every request is
// validated and every index header checked before any model is loaded; then
// one retriever searches all of them and returns one fused, reranked list.
// SearchOutcome.KBs follows the request order.
func (e *Engine) searchMany(ctx context.Context, req SearchRequest, options QueryOptions, notes []PolicyNote) (SearchOutcome, error) {
	start := time.Now()
	resolved := make([]resolvedKB, len(req.KBs))
	for i, kb := range req.KBs {
		res, err := e.resolveKB(kb)
		if err != nil {
			return SearchOutcome{}, err
		}
		resolved[i] = res
	}
	if err := validateKBs(resolved); err != nil {
		return SearchOutcome{}, err
	}
	if err := canceled(ctx, resolved[0].ID); err != nil {
		return SearchOutcome{}, err
	}

	// Two passes: PeekHeader alone on every file, then the recorded
	// embedders. A missing or unsearchable file is reported before any model
	// is loaded, whichever knowledge base the host named first.
	headers := make([]indexHeader, len(resolved))
	for i, res := range resolved {
		h, err := peekIndex(res)
		if err != nil {
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, err
		}
		headers[i] = indexHeader{h: h, res: res}
	}
	loaded := make([]*loadedKB, len(resolved))
	embedders := make([]embedderAt, len(resolved))
	for i, item := range headers {
		kb, emb, err := e.loadHeader(item.res, item.h)
		if err != nil {
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, err
		}
		loaded[i], embedders[i] = kb, embedderAt{id: item.res.ID, emb: emb}
	}
	loadedEmbeds := make([]embed.Embedder, len(embedders))
	for i := range embedders {
		loadedEmbeds[i] = embedders[i].emb
	}
	if err := refuseLocalMaxSim(options, loadedEmbeds, resolved[0].ID); err != nil {
		return SearchOutcome{}, err
	}

	var sources []retrieval.Source
	infos := make([]IndexInfo, len(resolved))
	for i, res := range resolved {
		opened, err := e.kbs.open(loaded[i])
		if err != nil {
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, failed(res.ID, fmt.Errorf("build the retriever of %s: %w", res.IndexPath, err))
		}
		if opened.store == nil || opened.ret == nil {
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, failed(res.ID, fmt.Errorf("the index of %s is no longer in memory", res.IndexPath))
		}
		stale, _, err := e.staleAgainst(req.Profile, opened.store)
		if err != nil {
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, atStage(StageIndex, forKB(res.ID, err))
		}
		if policy, _ := policyOf(req.Policy); policy == PolicyStrict && staleIngestFields(stale) {
			err := indexRefused(CodeIndexIncompatible, res.ID,
				fmt.Errorf("the index of %s was built with other ingest settings: %s", res.IndexPath, strings.Join(stale, ", ")))
			reportRefusedIndex(req.OnStage, err, start)
			return SearchOutcome{}, err
		}
		sources = append(sources, searchSource{
			store: opened.store, id: res.ID, emb: embedders[i].emb,
		})
		infos[i] = searchedInfo(res, opened, stale, options, notes)
	}

	indexReport := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "ready", Duration: time.Since(start)}
	reportStage(req.OnStage, indexReport)

	turns := make([]retrieval.Turn, len(req.History))
	for i, t := range req.History {
		turns[i] = retrieval.Turn{Role: t.Role, Content: t.Content}
	}
	// The request's embedder serves the one local_maxsim rerank; no one
	// knowledge base's recorded embedder is promoted over another's for the
	// other stages, which each use their own.
	requestEmbedder := embedderAt{}
	for _, item := range embedders {
		if item.emb != nil {
			requestEmbedder = item
			break
		}
	}
	ret, err := newMultiRetriever(sources, requestEmbedder.emb)
	if err != nil {
		return SearchOutcome{}, failed(resolved[0].ID, fmt.Errorf("build the multi-knowledge-base retriever: %w", err))
	}
	result, err := ret.Run(withComplete(ctx, completeWith(req.Model)),
		retrievalSettings(options, requestEmbedder.id),
		retrieval.Input{Query: req.Query, K: options.TopK, History: turns})
	if err != nil {
		return SearchOutcome{}, failed(resolved[0].ID, fmt.Errorf("search %d knowledge bases: %w", len(resolved), err))
	}
	if err := canceled(ctx, resolved[0].ID); err != nil {
		return SearchOutcome{}, err
	}
	if policy, _ := policyOf(req.Policy); policy == PolicyStrict {
		if strictErr := strictSearchError(result.Runs, req.Model == nil); strictErr != nil {
			for _, run := range result.Runs {
				reportStage(req.OnStage, stageFrom(run))
			}
			return SearchOutcome{}, strictErr
		}
	}

	roots := make(map[string]string, len(resolved))
	for _, res := range resolved {
		roots[res.ID] = res.Root
	}
	out := SearchOutcome{
		Hits:   make([]Hit, len(result.Hits)),
		KBs:    infos,
		Stages: make([]StageReport, 0, len(result.Runs)+1),
	}
	for i, h := range result.Hits {
		root := roots[h.KB]
		if root == "" {
			root = resRoot(resolved, h.KB)
		}
		out.Hits[i] = hitFrom(h.KB, h, root)
	}
	out.Stages = append(out.Stages, indexReport)
	for _, run := range result.Runs {
		report := stageFrom(run)
		out.Stages = append(out.Stages, report)
		reportStage(req.OnStage, report)
	}
	return out, nil
}

// indexHeader is a resolved knowledge base with the header read by PeekHeader.
type indexHeader struct {
	h   index.Header
	res resolvedKB
}

// embedderAt names the knowledge base an embedder was loaded for.
type embedderAt struct {
	id  string
	emb embed.Embedder
}

// resRoot is the root of the named knowledge base, for a hit whose KB tag
// could not be mapped directly.
func resRoot(resolved []resolvedKB, id string) string {
	for _, res := range resolved {
		if res.ID == id {
			return res.Root
		}
	}
	return ""
}

// reportRefusedIndex reports a refused index stage before the call fails. An
// error from another stage is not reported here: the single-source path has
// always reported only index refusals at this point.
func reportRefusedIndex(onStage func(StageReport), err error, start time.Time) {
	var refused *Error
	if !errors.As(err, &refused) || refused == nil || refused.Stage != StageIndex {
		return
	}
	reportStage(onStage, StageReport{
		Name: StageIndex, Configured: "host-managed", Ran: "refused",
		Duration: time.Since(start), Err: refused,
	})
}
