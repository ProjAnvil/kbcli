package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// executableDir is the directory holding the running binary. It is a package
// variable so a test can point the bundled-model lookup at a synthetic
// offline archive. The engine never makes this lookup: the host does.
var executableDir = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// bundledCacheDir returns the rembed cache directory of a complete offline
// archive shipped beside the binary, or "" when there is none. The engine is
// given that directory explicitly; it never looks beside its own executable.
func bundledCacheDir() string {
	root := executableDir()
	if root == "" {
		return ""
	}
	leaf := bundledModelLeaf(embed.DefaultRembedRef)
	if leaf == "" {
		return ""
	}
	dir := filepath.Join(root, "model", "rembed", leaf)
	for _, name := range []string{"config.json", "model.safetensors"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	return filepath.Join(root, "model", "rembed")
}

// bundledModelLeaf is the cache directory name rembed gives a Hub model id:
// the id with every "/" replaced by "--". An unsafe ref never names a
// directory under the bundle.
func bundledModelLeaf(ref string) string {
	name := strings.TrimPrefix(ref, "hf:")
	if filepath.IsAbs(name) || !strings.Contains(name, "/") || strings.Contains(name, "..") {
		return ""
	}
	leaf := strings.ReplaceAll(name, "/", "--")
	if leaf == "" || strings.ContainsAny(leaf, `\/:`) {
		return ""
	}
	return leaf
}

// engineOptions is the host's engine configuration. A bundled model is passed
// explicitly; without one the engine may still download a pro model lazily,
// as kbcli has always done on first use.
func (a *App) engineOptions() engine.Options {
	return engine.Options{CacheDir: bundledCacheDir(), AllowDownload: true}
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
