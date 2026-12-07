package config

import (
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/internal/retrieval"
)

// RetrievalSettings copies the query-time settings the retrieval pipeline
// reads. The profile must already be applied, because retrieval.Settings has
// no profile and the retriever runs exactly what this configuration says. An
// unset rerank_model_path yields the managed directory of rerank_model (see
// ModelDir), which is where kbcli keeps the bundled cross-encoder.
func (c *Config) RetrievalSettings() retrieval.Settings {
	dir := ModelDir(c.RerankModel)
	if strings.TrimSpace(c.RerankModelPath) != "" {
		dir = c.RerankModelPath
	}
	return retrieval.Settings{
		TopK:               c.TopK,
		CandidateK:         c.CandidateK,
		BM25TopK:           c.BM25TopK,
		RetrievalMethod:    c.RetrievalMethod,
		HybridVectorWeight: c.HybridVectorWeight,
		RRFK:               c.RRFK,
		BM25K1:             c.BM25K1,
		BM25B:              c.BM25B,
		MinScore:           c.MinScore,
		ContextExpand:      c.ContextExpand,
		KBLanguage:         c.KBLanguage,
		QueryTranslation:   c.QueryTranslation,
		QueryTransform:     c.QueryTransform,
		MultiQueryCount:    c.MultiQueryCount,
		CondenseEnabled:    c.CondenseEnabled,
		RerankEnabled:      c.RerankEnabled,
		RerankType:         c.RerankType,
		RerankTopN:         c.RerankTopN,
		RerankModel:        c.RerankModel,
		RerankModelDir:     dir,
		RerankBaseURL:      c.RerankBaseURL,
		RerankAPIKey:       c.RerankAPIKey,
		RerankDialect:      c.RerankDialect,
		RerankTimeout:      time.Duration(c.RerankTimeoutSeconds) * time.Second,
		Language:           c.Language,
		Timeout:            time.Duration(c.TimeoutSeconds) * time.Second,
		Embedder:           c.Embedder,
	}
}
