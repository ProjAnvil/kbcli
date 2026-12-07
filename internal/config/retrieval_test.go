package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/internal/retrieval"
)

// TestRetrievalSettingsCopiesConfig pins the settings a retriever is built
// from to the configuration they were derived from. A default configuration
// yields the default settings with one difference: the empty rerank model
// path becomes the managed model directory, which is where the bundled
// cross-encoder is downloaded to.
func TestRetrievalSettingsCopiesConfig(t *testing.T) {
	cases := []struct {
		name string
		mut  func(c *Config)
		want func(c *Config) retrieval.Settings
	}{
		{"default", func(c *Config) {}, func(c *Config) retrieval.Settings {
			s := retrieval.DefaultSettings()
			s.RerankModelDir = ModelDir(c.RerankModel)
			return s
		}},
		// Every field gets a value of its own, so a value copied into the
		// wrong field cannot pass.
		{"every field set", func(c *Config) {
			c.TopK = 3
			c.CandidateK = 17
			c.BM25TopK = 9
			c.RetrievalMethod = RetrievalBM25
			c.HybridVectorWeight = 0.25
			c.RRFK = 31
			c.BM25K1 = 1.2
			c.BM25B = 0.3
			c.MinScore = 0.4
			c.ContextExpand = 2
			c.RerankEnabled = true
			c.RerankType = RerankCrossEncoder
			c.RerankTopN = 7
			c.RerankBaseURL = "https://rerank.example/v1"
			c.RerankModel = "bge-reranker"
			c.RerankAPIKey = "secret"
			c.RerankModelPath = "/models/bge"
			c.RerankDialect = RerankDialectTEI
			c.RerankTimeoutSeconds = 9
			c.KBLanguage = KBLanguageZh
			c.QueryTranslation = QueryTranslationOff
			c.QueryTransform = TransformStepBack
			c.MultiQueryCount = 5
			c.CondenseEnabled = false
			c.Language = LangZh
			c.TimeoutSeconds = 45
			c.Embedder = ProviderRembed
		}, func(c *Config) retrieval.Settings {
			return retrieval.Settings{
				TopK:               3,
				CandidateK:         17,
				BM25TopK:           9,
				RetrievalMethod:    "bm25",
				HybridVectorWeight: 0.25,
				RRFK:               31,
				BM25K1:             1.2,
				BM25B:              0.3,
				MinScore:           0.4,
				ContextExpand:      2,
				KBLanguage:         "zh",
				QueryTranslation:   "off",
				QueryTransform:     "step_back",
				MultiQueryCount:    5,
				CondenseEnabled:    false,
				RerankEnabled:      true,
				RerankType:         "cross_encoder",
				RerankTopN:         7,
				RerankModel:        "bge-reranker",
				RerankModelDir:     "/models/bge",
				RerankBaseURL:      "https://rerank.example/v1",
				RerankAPIKey:       "secret",
				RerankDialect:      RerankDialectTEI,
				RerankTimeout:      9 * time.Second,
				Language:           "zh",
				Timeout:            45 * time.Second,
				Embedder:           "rembed",
			}
		}},
		{"rerank model path set", func(c *Config) {
			c.RerankModelPath = "/models/custom"
		}, func(c *Config) retrieval.Settings {
			s := retrieval.DefaultSettings()
			s.RerankModelDir = "/models/custom"
			return s
		}},
		{"rerank model path blank", func(c *Config) {
			c.RerankModelPath = " \t "
		}, func(c *Config) retrieval.Settings {
			s := retrieval.DefaultSettings()
			s.RerankModelDir = ModelDir(c.RerankModel)
			return s
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Default()
			tc.mut(c)
			got, want := c.RetrievalSettings(), tc.want(c)
			if got != want {
				t.Fatalf("RetrievalSettings() =\n%+v\nwant\n%+v", got, want)
			}
		})
	}

	// The managed directory is derived independently once, so the rows above
	// cannot pass on a ModelDir that returns the same wrong value twice.
	c := Default()
	c.RerankModelPath = "  "
	dir := c.RetrievalSettings().RerankModelDir
	if suffix := filepath.Join(DirName, "model", DefaultRerankModel); !strings.HasSuffix(dir, suffix) {
		t.Fatalf("RerankModelDir = %q, want it to end with %q", dir, suffix)
	}
}
