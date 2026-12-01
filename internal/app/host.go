package app

import (
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// engineOptions is the host's engine configuration. The bundled model lookup
// still lives in embed, so no cache directory is set here yet; that changes
// when kbcli owns model downloads (phase 3b/3.7).
func (a *App) engineOptions() engine.Options {
	return engine.Options{AllowDownload: true}
}

// indexOptions maps the host's configuration onto what an engine build writes.
func indexOptions(cfg *config.Config) engine.IndexOptions {
	return engine.IndexOptions{
		Profile:    engine.Profile(cfg.Profile),
		Embedder:   cfg.Embedder,
		EmbedModel: cfg.EmbedModel,
		Ingest: &engine.IngestOptions{
			ChunkSize:     cfg.ChunkSize,
			ChunkOverlap:  engine.Int(cfg.ChunkOverlap),
			SectionSize:   cfg.SectionSize,
			ChunkStrategy: cfg.ChunkStrategy,
		},
	}
}

// statusRequest is the build the host would make, as Status needs to know what
// an existing index should be compared with.
func statusRequest(cfg *config.Config) engine.StatusRequest {
	return engine.StatusRequest{
		Profile:    engine.Profile(cfg.Profile),
		Embedder:   cfg.Embedder,
		EmbedModel: cfg.EmbedModel,
		Ingest:     indexOptions(cfg).Ingest,
	}
}

// queryOptions maps the host's configuration onto the options of one search or
// ask. The engine fills whatever the configuration leaves at its zero value.
func queryOptions(cfg *config.Config) engine.QueryOptions {
	return engine.QueryOptions{
		TopK:                 cfg.TopK,
		CandidateK:           cfg.CandidateK,
		BM25TopK:             cfg.BM25TopK,
		RetrievalMethod:      cfg.RetrievalMethod,
		HybridVectorWeight:   engine.Float(cfg.HybridVectorWeight),
		RRFK:                 cfg.RRFK,
		BM25K1:               engine.Float(cfg.BM25K1),
		BM25B:                engine.Float(cfg.BM25B),
		MinScore:             cfg.MinScore,
		ContextExpand:        cfg.ContextExpand,
		ContextCharBudget:    cfg.ContextCharBudget,
		ContextMaxChunkChars: cfg.ContextMaxChunkChars,
		RerankEnabled:        cfg.RerankEnabled,
		RerankType:           cfg.RerankType,
		RerankTopN:           cfg.RerankTopN,
		RerankModel:          cfg.RerankModel,
		RerankModelDir:       rerankModelDir(cfg),
		RerankBaseURL:        cfg.RerankBaseURL,
		RerankAPIKey:         cfg.RerankAPIKey,
		KBLanguage:           cfg.KBLanguage,
		QueryTranslation:     cfg.QueryTranslation,
		QueryTransform:       cfg.QueryTransform,
		MultiQueryCount:      cfg.MultiQueryCount,
		CondenseEnabled:      engine.Bool(cfg.CondenseEnabled),
		IntentMode:           engine.IntentMode(cfg.IntentMode),
		Language:             engine.Lang(cfg.Language),
		Agent:                cfg.Agent,
		MaxToolRounds:        cfg.MaxIterations,
		Timeout:              time.Duration(cfg.TimeoutSeconds) * time.Second,
	}
}

// rerankModelDir is the directory of the managed cross-encoder, unless the
// host gave an explicit path.
func rerankModelDir(cfg *config.Config) string {
	if strings.TrimSpace(cfg.RerankModelPath) != "" {
		return cfg.RerankModelPath
	}
	return config.ModelDir(cfg.RerankModel)
}
