package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine/agent"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// askMany is Ask over several knowledge bases. Its index stage checks every
// file before loading any model, like searchMany's, and then hands one
// multi-source retriever and one root per knowledge base to the shared answer
// runner. The evidence is one fused list naming every knowledge base.
func (e *Engine) askMany(ctx context.Context, req AskRequest, hooks Hooks, options QueryOptions, notes []PolicyNote, policy Policy) (Outcome, error) {
	start := time.Now()
	resolved := make([]resolvedKB, len(req.KBs))
	for i, kb := range req.KBs {
		res, err := e.resolveKB(kb)
		if err != nil {
			return Outcome{}, err
		}
		resolved[i] = res
	}
	if err := validateKBs(resolved); err != nil {
		return Outcome{}, err
	}
	if err := canceled(ctx, resolved[0].ID); err != nil {
		return Outcome{}, err
	}

	headers := make([]indexHeader, len(resolved))
	for i, res := range resolved {
		h, err := peekIndex(res)
		if err != nil {
			reportRefusedIndex(hooks.OnStage, err, start)
			return Outcome{}, err
		}
		headers[i] = indexHeader{h: h, res: res}
	}
	loaded := make([]*loadedKB, len(resolved))
	embedders := make([]embedderAt, len(resolved))
	for i, item := range headers {
		kb, emb, err := e.loadHeader(item.res, item.h)
		if err != nil {
			reportRefusedIndex(hooks.OnStage, err, start)
			return Outcome{}, err
		}
		loaded[i], embedders[i] = kb, embedderAt{id: item.res.ID, emb: emb}
	}
	loadedEmbeds := make([]embed.Embedder, len(embedders))
	for i := range embedders {
		loadedEmbeds[i] = embedders[i].emb
	}
	if err := refuseLocalMaxSim(options, loadedEmbeds, resolved[0].ID); err != nil {
		return Outcome{}, err
	}

	var sources []retrieval.Source
	roots := make([]agent.Root, len(resolved))
	infos := make([]IndexInfo, len(resolved))
	var warnings []Warning
	for i, res := range resolved {
		opened, err := e.kbs.open(loaded[i])
		if err != nil {
			reportRefusedIndex(hooks.OnStage, err, start)
			return Outcome{}, failed(res.ID, fmt.Errorf("build the retriever of %s: %w", res.IndexPath, err))
		}
		if opened.store == nil || opened.ret == nil {
			return Outcome{}, failed(res.ID, fmt.Errorf("the index of %s is no longer in memory", res.IndexPath))
		}
		stale, _, err := e.staleAgainst(req.Profile, opened.store)
		if err != nil {
			reportRefusedIndex(hooks.OnStage, err, start)
			return Outcome{}, atStage(StageIndex, forKB(res.ID, err))
		}
		if policy == PolicyStrict && staleIngestFields(stale) {
			err := indexRefused(CodeIndexIncompatible, res.ID,
				fmt.Errorf("the index of %s was built with other ingest settings: %s", res.IndexPath, strings.Join(stale, ", ")))
			reportRefusedIndex(hooks.OnStage, err, start)
			return Outcome{}, err
		}
		sources = append(sources, searchSource{store: opened.store, id: res.ID, emb: embedders[i].emb})
		roots[i] = agent.Root{ID: res.ID, Path: res.Root}
		infos[i] = searchedInfo(res, opened, stale, options, notes)
		warnings = append(warnings, staleWarning(res.ID, stale, policy)...)
	}

	indexReport := StageReport{Name: StageIndex, Configured: "host-managed", Ran: "ready", Duration: time.Since(start)}
	reportStage(hooks.OnStage, indexReport)

	requestEmbedder := embedderAt{}
	for _, item := range embedders {
		if item.emb != nil {
			requestEmbedder = item
			break
		}
	}
	ret, err := newMultiRetriever(sources, requestEmbedder.emb)
	if err != nil {
		return Outcome{}, failed(resolved[0].ID, fmt.Errorf("build the multi-knowledge-base retriever: %w", err))
	}
	setup := askSetup{
		ret:         ret,
		settings:    retrievalSettings(options, requestEmbedder.id),
		indexReport: indexReport,
		infos:       infos,
		warnings:    warnings,
		roots:       roots,
		id:          resolved[0].ID,
	}
	return e.runAsk(ctx, req, hooks, options, policy, setup)
}
