package retrieval

import (
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/i18n"
)

// Retrieval methods, rerankers, query transforms and languages. Untyped, so
// they compare with the strings a host carries in its own settings.
const (
	RetrievalVector = "vector"
	RetrievalBM25   = "bm25"
	RetrievalHybrid = "hybrid"

	RerankCrossEncoder = "cross_encoder"

	// Remote rerank wire shapes.
	RerankDialectCohereV1 = "cohere_v1"
	RerankDialectCohereV2 = "cohere_v2"
	RerankDialectTEI      = "tei"
	RerankDialectInfinity = "infinity"
	RerankLLM             = "llm"
	RerankAikit           = "aikit"
	RerankLocalMaxSim     = "local_maxsim"

	// DefaultRerankModel is the built-in cross-encoder model name used by the
	// local aikit reranker when no model is configured.
	DefaultRerankModel = "ms-marco-MiniLM-L-6-v2"

	TransformNone          = "none"
	TransformHyDE          = "hyde"
	TransformMultiQuery    = "multi_query"
	TransformDecomposition = "decomposition"
	TransformStepBack      = "step_back"

	KBLanguageAuto = "auto"
	KBLanguageEn   = "en"
	KBLanguageZh   = "zh"

	QueryTranslationAuto = "auto"
	QueryTranslationOn   = "on"
	QueryTranslationOff  = "off"
)

// Settings is every value the retrieval pipeline reads. A host fills it in
// and hands it to New; kbcli fills it from its own configuration. It carries
// no profile and no user state. New passes it through WithDefaults, which
// replaces the fields left unset with their defaults and says which zeros it
// keeps.
type Settings struct {
	TopK, CandidateK, BM25TopK   int
	RetrievalMethod              string
	HybridVectorWeight           float64
	RRFK                         int
	BM25K1, BM25B, MinScore      float64
	ContextExpand                int
	KBLanguage, QueryTranslation string
	QueryTransform               string
	MultiQueryCount              int
	// Workers caps how many knowledge bases are searched at once. Zero
	// searches every source concurrently.
	Workers         int
	CondenseEnabled bool
	RerankEnabled   bool
	RerankType      string
	RerankTopN      int
	// RerankModelDir is the directory of the local cross-encoder. The caller
	// resolves it, because only it knows where models are kept; the aikit
	// reranker treats an empty one as an error.
	RerankModel, RerankModelDir string
	RerankBaseURL, RerankAPIKey string
	// RerankDialect selects the remote rerank wire shape: "cohere_v1",
	// "cohere_v2", "tei" or "infinity". Empty reads as cohere_v1.
	RerankDialect string
	// RerankTimeout bounds one rerank call. Zero reads as 15s. It is
	// independent of Timeout, which bounds the whole query.
	RerankTimeout time.Duration
	Language      string // "en" | "zh"
	Timeout       time.Duration
	// Embedder names the embedder in use. It is only ever quoted in an error
	// that says which embedder cannot rerank.
	Embedder string
}

// DefaultSettings returns the out-of-the-box settings: hybrid retrieval over
// a pool of 40 candidates, the best 6 hits, query condensing on, and no
// reranking, because the default tier downloads no model.
func DefaultSettings() Settings {
	return Settings{
		TopK:               6,
		CandidateK:         40,
		BM25TopK:           20,
		RetrievalMethod:    RetrievalHybrid,
		HybridVectorWeight: 0.5,
		RRFK:               60,
		BM25K1:             1.5,
		BM25B:              0.75,
		MinScore:           0,
		ContextExpand:      0,
		KBLanguage:         KBLanguageAuto,
		QueryTranslation:   QueryTranslationAuto,
		QueryTransform:     TransformNone,
		MultiQueryCount:    4,
		CondenseEnabled:    true,
		RerankEnabled:      false,
		RerankType:         RerankAikit,
		RerankTopN:         5,
		RerankModel:        DefaultRerankModel,
		RerankModelDir:     "",
		RerankBaseURL:      "",
		RerankAPIKey:       "",
		RerankDialect:      RerankDialectCohereV1,
		RerankTimeout:      15 * time.Second,
		Language:           string(i18n.LangEn),
		Timeout:            120 * time.Second,
		Embedder:           embed.ProviderLocal,
	}
}

// WithDefaults returns s with every unset field replaced by its default, and
// returns every other field as given. The second group holds the zeros that
// are deliberate values, CondenseEnabled, HybridVectorWeight, BM25K1, BM25B,
// MinScore and ContextExpand, and the fields a caller alone can supply, such
// as Embedder and RerankModelDir. No profile is applied, because Settings
// carries none.
func (s Settings) WithDefaults() Settings {
	d := DefaultSettings()
	if s.BM25TopK <= 0 {
		s.BM25TopK = d.BM25TopK
	}
	if s.RRFK <= 0 {
		s.RRFK = d.RRFK
	}
	if s.RerankTopN <= 0 {
		s.RerankTopN = d.RerankTopN
	}
	if s.CandidateK <= 0 {
		s.CandidateK = d.CandidateK
	}
	if s.MultiQueryCount <= 0 {
		s.MultiQueryCount = d.MultiQueryCount
	}
	if s.TopK <= 0 {
		s.TopK = d.TopK
	}
	if s.Timeout <= 0 {
		s.Timeout = d.Timeout
	}
	if s.RetrievalMethod == "" {
		s.RetrievalMethod = d.RetrievalMethod
	}
	if s.RerankType == "" {
		s.RerankType = d.RerankType
	}
	if s.RerankDialect == "" {
		s.RerankDialect = d.RerankDialect
	}
	if s.RerankTimeout <= 0 {
		s.RerankTimeout = d.RerankTimeout
	}
	if s.RerankModel == "" {
		s.RerankModel = d.RerankModel
	}
	if s.QueryTransform == "" {
		s.QueryTransform = d.QueryTransform
	}
	if s.KBLanguage == "" {
		s.KBLanguage = d.KBLanguage
	}
	if s.QueryTranslation == "" {
		s.QueryTranslation = d.QueryTranslation
	}
	if s.Language == "" {
		s.Language = d.Language
	}
	return s
}
