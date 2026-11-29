package retrieval_test

import (
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
)

// TestSettingsDefaultsEqualConfigDefaults pins DefaultSettings to the
// retrieval slice of config.Default. The two must not drift: a host that
// starts from DefaultSettings and kbcli's own retriever, which is built from
// Config.RetrievalSettings, must run the same pipeline out of the box.
func TestSettingsDefaultsEqualConfigDefaults(t *testing.T) {
	got := retrieval.DefaultSettings()
	want := config.Default()
	for _, tc := range []struct {
		name string
		got  any
		want any
	}{
		{"TopK", got.TopK, want.TopK},
		{"CandidateK", got.CandidateK, want.CandidateK},
		{"BM25TopK", got.BM25TopK, want.BM25TopK},
		{"RetrievalMethod", got.RetrievalMethod, want.RetrievalMethod},
		{"HybridVectorWeight", got.HybridVectorWeight, want.HybridVectorWeight},
		{"RRFK", got.RRFK, want.RRFK},
		{"BM25K1", got.BM25K1, want.BM25K1},
		{"BM25B", got.BM25B, want.BM25B},
		{"MinScore", got.MinScore, want.MinScore},
		{"ContextExpand", got.ContextExpand, want.ContextExpand},
		{"KBLanguage", got.KBLanguage, want.KBLanguage},
		{"QueryTranslation", got.QueryTranslation, want.QueryTranslation},
		{"QueryTransform", got.QueryTransform, want.QueryTransform},
		{"MultiQueryCount", got.MultiQueryCount, want.MultiQueryCount},
		{"CondenseEnabled", got.CondenseEnabled, want.CondenseEnabled},
		{"RerankEnabled", got.RerankEnabled, want.RerankEnabled},
		{"RerankType", got.RerankType, want.RerankType},
		{"RerankTopN", got.RerankTopN, want.RerankTopN},
		{"RerankModel", got.RerankModel, want.RerankModel},
		{"RerankBaseURL", got.RerankBaseURL, want.RerankBaseURL},
		{"RerankAPIKey", got.RerankAPIKey, want.RerankAPIKey},
		{"Embedder", got.Embedder, want.Embedder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Fatalf("%s = %v, want config.Default() value %v", tc.name, tc.got, tc.want)
			}
		})
	}

	// Language, Timeout and RerankModelDir have no config field of the same
	// name or type, so they are pinned to literals instead.
	if got.Language != "en" {
		t.Fatalf("Language = %q, want %q", got.Language, "en")
	}
	if got.Timeout != 120*time.Second {
		t.Fatalf("Timeout = %v, want %v", got.Timeout, 120*time.Second)
	}
	if got.RerankModelDir != "" {
		t.Fatalf("RerankModelDir = %q, want empty", got.RerankModelDir)
	}
}

// TestWithDefaultsFillsWhatNormalizeFills pins WithDefaults to the defaults
// kbcli applies when it loads a configuration, so that a retriever built
// from a hand-written Settings runs the pipeline a configuration-driven one
// would. The reference is Config.Normalize on the equivalent configuration
// under the custom profile, which forces nothing.
func TestWithDefaultsFillsWhatNormalizeFills(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   retrieval.Settings
	}{
		{"nothing set", retrieval.Settings{}},
		{"everything set", retrieval.Settings{
			TopK: 3, CandidateK: 12, BM25TopK: 7, RRFK: 30, RerankTopN: 2, MultiQueryCount: 2,
			Timeout:          45 * time.Second,
			RetrievalMethod:  "bm25",
			RerankType:       "llm",
			RerankModel:      "bge-reranker",
			QueryTransform:   "hyde",
			KBLanguage:       "zh",
			QueryTranslation: "off",
			Language:         "zh",
		}},
		// A negative count is as good as unset when a configuration is loaded.
		{"negative counts", retrieval.Settings{
			TopK: -1, CandidateK: -5, BM25TopK: -1, RRFK: -1, RerankTopN: -1, MultiQueryCount: -1,
			Timeout: -time.Second,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.WithDefaults()
			want := normalizeEquivalent(tc.in)
			for _, f := range []struct {
				name string
				got  any
				want any
			}{
				{"TopK", got.TopK, want.TopK},
				{"CandidateK", got.CandidateK, want.CandidateK},
				{"BM25TopK", got.BM25TopK, want.BM25TopK},
				{"RRFK", got.RRFK, want.RRFK},
				{"RerankTopN", got.RerankTopN, want.RerankTopN},
				{"MultiQueryCount", got.MultiQueryCount, want.MultiQueryCount},
				{"Timeout", got.Timeout, want.Timeout},
				{"RetrievalMethod", got.RetrievalMethod, want.RetrievalMethod},
				{"RerankType", got.RerankType, want.RerankType},
				{"RerankModel", got.RerankModel, want.RerankModel},
				{"QueryTransform", got.QueryTransform, want.QueryTransform},
				{"KBLanguage", got.KBLanguage, want.KBLanguage},
				{"QueryTranslation", got.QueryTranslation, want.QueryTranslation},
				{"Language", got.Language, want.Language},
			} {
				if f.got != f.want {
					t.Errorf("%s = %v, want %v (what Config.Normalize gives)", f.name, f.got, f.want)
				}
			}
		})
	}
}

// TestWithDefaultsKeepsDeliberateZeros pins the zeros that are values rather
// than gaps: condensing switched off, a zero vector weight or BM25 parameter,
// no minimum score and no context expansion must survive WithDefaults, or a
// host cannot switch any of them off.
func TestWithDefaultsKeepsDeliberateZeros(t *testing.T) {
	in := retrieval.DefaultSettings()
	in.CondenseEnabled = false
	in.HybridVectorWeight = 0
	in.BM25K1 = 0
	in.BM25B = 0
	in.MinScore = 0
	in.ContextExpand = 0

	if got := in.WithDefaults(); got != in {
		t.Fatalf("WithDefaults changed a deliberate zero:\n got %+v\nwant %+v", got, in)
	}
}

// normalizeEquivalent runs Config.Normalize on the configuration that carries
// the same values as s and returns the result as Settings. Only the fields
// WithDefaults may fill are mapped; Embedder is a label for one error message
// and RerankModelDir is resolved by Config.RetrievalSettings, so neither is
// a default.
func normalizeEquivalent(s retrieval.Settings) retrieval.Settings {
	c := &config.Config{
		Profile:          config.ProfileCustom,
		TopK:             s.TopK,
		CandidateK:       s.CandidateK,
		BM25TopK:         s.BM25TopK,
		RetrievalMethod:  s.RetrievalMethod,
		RRFK:             s.RRFK,
		RerankType:       s.RerankType,
		RerankTopN:       s.RerankTopN,
		RerankModel:      s.RerankModel,
		KBLanguage:       s.KBLanguage,
		QueryTranslation: s.QueryTranslation,
		QueryTransform:   s.QueryTransform,
		MultiQueryCount:  s.MultiQueryCount,
		Language:         s.Language,
		TimeoutSeconds:   int(s.Timeout / time.Second),
	}
	c.Normalize()
	return retrieval.Settings{
		TopK:             c.TopK,
		CandidateK:       c.CandidateK,
		BM25TopK:         c.BM25TopK,
		RetrievalMethod:  c.RetrievalMethod,
		RRFK:             c.RRFK,
		RerankType:       c.RerankType,
		RerankTopN:       c.RerankTopN,
		RerankModel:      c.RerankModel,
		KBLanguage:       c.KBLanguage,
		QueryTranslation: c.QueryTranslation,
		QueryTransform:   c.QueryTransform,
		MultiQueryCount:  c.MultiQueryCount,
		Language:         c.Language,
		Timeout:          time.Duration(c.TimeoutSeconds) * time.Second,
	}
}
