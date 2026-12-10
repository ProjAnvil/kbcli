package engine

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// queryDefaults is what every zero field of a QueryOptions resolves to: the
// contract's list of defaults, as literals.
var queryDefaults = QueryOptions{
	TopK:                 6,
	CandidateK:           40,
	BM25TopK:             20,
	RetrievalMethod:      "hybrid",
	HybridVectorWeight:   Float(0.5),
	RRFK:                 60,
	BM25K1:               Float(1.5),
	BM25B:                Float(0.75),
	MinScore:             0,
	ContextExpand:        0,
	ContextCharBudget:    16000,
	ContextMaxChunkChars: 1600,
	RerankEnabled:        false,
	RerankType:           "aikit",
	RerankTopN:           5,
	RerankModel:          "ms-marco-MiniLM-L-6-v2",
	KBLanguage:           "auto",
	QueryTranslation:     "auto",
	QueryTransform:       "none",
	MultiQueryCount:      4,
	CondenseEnabled:      Bool(true),
	IntentMode:           "adaptive",
	Language:             "en",
	Agent:                "react",
	MaxToolRounds:        50,
	Timeout:              120 * time.Second,
}

// with returns the defaults with the non-zero fields of overrides set on
// them. It is how a table row names "the defaults, but for these".
func with(overrides QueryOptions) QueryOptions {
	out := queryDefaults
	// A field-by-field copy keeps a zero override meaning "the default".
	v := reflect.ValueOf(&overrides).Elem()
	o := reflect.ValueOf(&out).Elem()
	for i := 0; i < v.NumField(); i++ {
		if !v.Field(i).IsZero() {
			o.Field(i).Set(v.Field(i))
		}
	}
	return out
}

// sameOptions reports whether a and b agree on every field, the pointer fields
// by what they point to: CondenseEnabled, HybridVectorWeight, BM25K1 and BM25B.
// A nil pointer and a set one are never the same.
func sameOptions(a, b QueryOptions) bool {
	if (a.CondenseEnabled == nil) != (b.CondenseEnabled == nil) {
		return false
	}
	if a.CondenseEnabled != nil && *a.CondenseEnabled != *b.CondenseEnabled {
		return false
	}
	on := Bool(true)
	a.CondenseEnabled, b.CondenseEnabled = on, on
	return reflect.DeepEqual(a, b)
}

func TestSameOptionsComparesWhatCondenseEnabledPointsTo(t *testing.T) {
	// The resolver tests compare through sameOptions. It has to tell condense
	// off from condense on, or a resolver that turned condense on would pass
	// for one that left it off.
	off := with(QueryOptions{CondenseEnabled: Bool(false)})
	on := with(QueryOptions{CondenseEnabled: Bool(true)})
	if sameOptions(off, on) || sameOptions(on, off) {
		t.Errorf("sameOptions says condense off and condense on are the same options, want different")
	}
	if !sameOptions(off, with(QueryOptions{CondenseEnabled: Bool(false)})) || !sameOptions(on, with(QueryOptions{CondenseEnabled: Bool(true)})) {
		t.Errorf("sameOptions says two options with the same CondenseEnabled differ, want the same: what it points to is compared, not the pointer")
	}
	// An unset CondenseEnabled is neither off nor on.
	unset := queryDefaults
	unset.CondenseEnabled = nil
	if sameOptions(off, unset) || sameOptions(unset, on) {
		t.Errorf("sameOptions says a set CondenseEnabled and an unset one are the same options, want different")
	}

	// The float fields are compared by what they point to (ruling 14): two
	// pointers to 0 are the same option, and a pointer to 0 is not the default.
	zero, anotherZero := with(QueryOptions{BM25K1: Float(0)}), with(QueryOptions{BM25K1: Float(0)})
	if !sameOptions(zero, anotherZero) {
		t.Errorf("sameOptions says two options with BM25K1 0 differ, want the same: what it points to is compared, not the pointer")
	}
	if sameOptions(zero, with(QueryOptions{})) || sameOptions(with(QueryOptions{}), zero) {
		t.Errorf("sameOptions says BM25K1 0 and the default are the same options, want different")
	}
}

// pointed writes what p points to, or nil for a nil pointer, for a message.
func pointed(p *float64) string {
	if p == nil {
		return "nil"
	}
	return strconv.FormatFloat(*p, 'g', -1, 64)
}

// TestResolveQueryKeepsAnExplicitZero pins ruling 14 for the three query
// settings whose legal range includes 0: a pointer to 0 resolves to 0, where a
// nil pointer resolves to the default, and a pointer to a negative number does
// too, as a negative always read as the default. What comes back always holds
// a pointer, so that what runs is never a nil dereference.
func TestResolveQueryKeepsAnExplicitZero(t *testing.T) {
	rows := []struct {
		name     string
		set      func(QueryOptions, float64) QueryOptions
		get      func(QueryOptions) *float64
		defaults float64
	}{
		{"hybrid_vector_weight", func(q QueryOptions, v float64) QueryOptions { q.HybridVectorWeight = Float(v); return q }, func(q QueryOptions) *float64 { return q.HybridVectorWeight }, 0.5},
		{"bm25_k1", func(q QueryOptions, v float64) QueryOptions { q.BM25K1 = Float(v); return q }, func(q QueryOptions) *float64 { return q.BM25K1 }, 1.5},
		{"bm25_b", func(q QueryOptions, v float64) QueryOptions { q.BM25B = Float(v); return q }, func(q QueryOptions) *float64 { return q.BM25B }, 0.75},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			resolve := func(in QueryOptions) *float64 {
				t.Helper()
				got, notes, err := resolveQuery(ProfileCustom, in)
				if err != nil {
					t.Fatalf("resolveQuery(custom, %+v): %v", in, err)
				}
				if notes != nil {
					t.Errorf("resolveQuery(custom, %+v) reported the forced changes %+v, want none: custom forces nothing", in, notes)
				}
				return row.get(got)
			}
			if got := resolve(row.set(QueryOptions{}, 0)); got == nil || *got != 0 {
				t.Errorf("Float(0) resolves to %s, want 0: an explicit zero is not the default", pointed(got))
			}
			if got := resolve(QueryOptions{}); got == nil || *got != row.defaults {
				t.Errorf("a nil pointer resolves to %s, want the default %g", pointed(got), row.defaults)
			}
			if got := resolve(row.set(QueryOptions{}, -1)); got == nil || *got != row.defaults {
				t.Errorf("Float(-1) resolves to %s, want the default %g: a negative number is a zero", pointed(got), row.defaults)
			}
		})
	}
}

func TestResolveQueryFillsTheDefaults(t *testing.T) {
	got, notes, err := resolveQuery(ProfileLite, QueryOptions{})
	if err != nil {
		t.Fatalf("resolveQuery(lite, none): %v", err)
	}
	if !sameOptions(got, queryDefaults) {
		t.Errorf("a zero QueryOptions resolves to\n %+v\n want the defaults\n %+v", got, queryDefaults)
	}
	if notes != nil {
		t.Errorf("resolveQuery(lite, none) reported the forced changes %+v, want none: a default is never a forced change", notes)
	}

	// What the host set stays, around the defaults; a negative is a zero.
	got, _, err = resolveQuery("", QueryOptions{
		TopK:            10,
		CandidateK:      -1,
		RetrievalMethod: "bm25",
		MinScore:        0.4,
		RerankType:      "llm",
		Language:        "zh",
		CondenseEnabled: Bool(false),
		FSDeny:          []string{"/etc"},
	})
	if err != nil {
		t.Fatalf("resolveQuery(lite, options): %v", err)
	}
	want := with(QueryOptions{TopK: 10, RetrievalMethod: "bm25", MinScore: 0.4, RerankType: "llm", Language: "zh", CondenseEnabled: Bool(false), FSDeny: []string{"/etc"}})
	if !sameOptions(got, want) {
		t.Errorf("the options resolve to\n %+v\n want\n %+v", got, want)
	}
	if got.FSDeny == nil || !slices.Equal(got.FSDeny, []string{"/etc"}) {
		t.Errorf("FSDeny = %v, want it as given", got.FSDeny)
	}

	// Condense is on unless the host turns it off (decision A3).
	if on, _, err := resolveQuery(ProfileLite, QueryOptions{CondenseEnabled: Bool(false)}); err != nil || on.CondenseEnabled == nil || *on.CondenseEnabled {
		t.Errorf("CondenseEnabled false resolves to %v and %v, want it kept off", on.CondenseEnabled, err)
	}
}

func TestResolveQueryAppliesTheProfile(t *testing.T) {
	liteRerank := PolicyNote{Field: "rerank_enabled", Old: "on", New: "off", Reason: ForcedLiteRerankOff}
	liteTranslation := PolicyNote{Field: "query_translation", Old: "off", New: "auto", Reason: ForcedLiteTranslation}
	proRerankType := PolicyNote{Field: "rerank_type", Old: "aikit", New: "local_maxsim", Reason: ForcedProRerankType}
	proRerankOn := PolicyNote{Field: "rerank_enabled", Old: "off", New: "on", Reason: ForcedProRerankOn}
	proTranslation := PolicyNote{Field: "query_translation", Old: "off", New: "auto", Reason: ForcedProTranslation}
	proMethod := PolicyNote{Field: "retrieval_method", Old: "vector", New: "hybrid", Reason: ForcedProRetrievalMethod}
	proCandidateK := PolicyNote{Field: "candidate_k", Old: "40", New: "50", Reason: ForcedProCandidateK}
	proBM25TopK := PolicyNote{Field: "bm25_top_k", Old: "20", New: "50", Reason: ForcedProBM25TopK}
	customReranker := PolicyNote{Field: "rerank_type", Old: "aikit", New: "aikit", Reason: ForcedCustomEnglishReranker}

	rows := []struct {
		name    string
		profile Profile
		in      QueryOptions
		want    QueryOptions
		notes   []PolicyNote
	}{
		{
			name:    "lite forces nothing on the defaults",
			profile: ProfileLite,
			want:    queryDefaults,
		},
		{
			name:    "lite turns neural reranking off and translation on",
			profile: ProfileLite,
			in:      QueryOptions{RerankEnabled: true, QueryTranslation: "off", TopK: 10},
			want:    with(QueryOptions{QueryTranslation: "auto", TopK: 10}),
			notes:   []PolicyNote{liteRerank, liteTranslation},
		},
		{
			name:    "pro on the defaults",
			profile: ProfilePro,
			want:    with(QueryOptions{RerankType: "local_maxsim", RerankEnabled: true, CandidateK: 50, BM25TopK: 50}),
			notes:   []PolicyNote{proRerankType, proRerankOn, proCandidateK, proBM25TopK},
		},
		{
			name:    "pro forces its method and translation, and keeps wider pools and top_k",
			profile: ProfilePro,
			in:      QueryOptions{QueryTranslation: "off", RetrievalMethod: "vector", CandidateK: 100, BM25TopK: 80, TopK: 10},
			want:    with(QueryOptions{QueryTranslation: "auto", RetrievalMethod: "hybrid", RerankType: "local_maxsim", RerankEnabled: true, CandidateK: 100, BM25TopK: 80, TopK: 10}),
			notes:   []PolicyNote{proRerankType, proRerankOn, proTranslation, proMethod},
		},
		{
			name:    "pro forces its reranker over one the host named",
			profile: ProfilePro,
			in:      QueryOptions{RerankType: "llm"},
			want:    with(QueryOptions{RerankType: "local_maxsim", RerankEnabled: true, CandidateK: 50, BM25TopK: 50}),
			notes: []PolicyNote{
				{Field: "rerank_type", Old: "llm", New: "local_maxsim", Reason: ForcedProRerankType},
				proRerankOn, proCandidateK, proBM25TopK,
			},
		},
		{
			name:    "custom forces nothing",
			profile: ProfileCustom,
			want:    queryDefaults,
		},
		{
			name:    "custom keeps the English reranker and says so",
			profile: ProfileCustom,
			in:      QueryOptions{RerankEnabled: true},
			want:    with(QueryOptions{RerankEnabled: true}),
			notes:   []PolicyNote{customReranker},
		},
		{
			name:    "custom with another reranker has nothing to say",
			profile: ProfileCustom,
			in:      QueryOptions{RerankEnabled: true, RerankType: "llm"},
			want:    with(QueryOptions{RerankEnabled: true, RerankType: "llm"}),
		},
		{
			name:    "custom with reranking off has nothing to say",
			profile: ProfileCustom,
			in:      QueryOptions{RerankType: "aikit"},
			want:    queryDefaults,
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			got, notes, err := resolveQuery(tt.profile, tt.in)
			if err != nil {
				t.Fatalf("resolveQuery(%s, %+v): %v", tt.profile, tt.in, err)
			}
			if !sameOptions(got, tt.want) {
				t.Errorf("the options resolve to\n %+v\n want\n %+v", got, tt.want)
			}
			if !slices.Equal(notes, tt.notes) {
				t.Errorf("the forced notes are %+v, want %+v", notes, tt.notes)
			}
		})
	}
}

func TestApplyProfileOptionsResolvesTheQuery(t *testing.T) {
	// The embedder rule and the query rules are one function: a host applies
	// a profile to both halves at once and gets both back resolved.
	index, query, notes := ApplyProfileOptions(IndexOptions{Profile: ProfileLite, Embedder: "rembed"}, QueryOptions{TopK: 10})
	if index.Embedder != "local" {
		t.Errorf("the embedder is %q under lite, want the hash embedder", index.Embedder)
	}
	if want := with(QueryOptions{TopK: 10}); !sameOptions(query, want) {
		t.Errorf("the query is\n %+v\n want the defaults with TopK 10:\n %+v", query, want)
	}
	if want := []PolicyNote{{Field: "embedder", Old: "rembed", New: "local", Reason: ForcedLiteEmbedder}}; !slices.Equal(notes, want) {
		t.Errorf("the notes are %+v, want %+v: only the embedder was forced", notes, want)
	}
}

func TestResolveQueryRejectsUnknownEnums(t *testing.T) {
	rows := []struct {
		field, value string
		in           QueryOptions
	}{
		{"RetrievalMethod", "fuzzy", QueryOptions{RetrievalMethod: "fuzzy"}},
		{"RerankType", "bert", QueryOptions{RerankType: "bert"}},
		{"KBLanguage", "fr", QueryOptions{KBLanguage: "fr"}},
		{"QueryTranslation", "maybe", QueryOptions{QueryTranslation: "maybe"}},
		{"QueryTransform", "rotate", QueryOptions{QueryTransform: "rotate"}},
		{"IntentMode", "deep", QueryOptions{IntentMode: "deep"}},
		{"Language", "fr", QueryOptions{Language: "fr"}},
		{"Agent", "plan", QueryOptions{Agent: "plan"}},
	}
	for _, tt := range rows {
		t.Run(tt.field, func(t *testing.T) {
			for _, profile := range []Profile{ProfileLite, ProfilePro, ProfileCustom} {
				got, notes, err := resolveQuery(profile, tt.in)
				var e *Error
				if !errors.As(err, &e) || e.Code != CodeInvalidArgument {
					t.Fatalf("resolveQuery(%s, %s %q) returned %+v, %+v and %v, want INVALID_ARGUMENT: a profile never repairs an unknown value", profile, tt.field, tt.value, got, notes, err)
				}
				if e.Cause == nil || !strings.Contains(e.Cause.Error(), tt.field) || !strings.Contains(e.Cause.Error(), strconv.Quote(tt.value)) {
					t.Errorf("the cause is %v, want one that names the field %s and the value %q", e.Cause, tt.field, tt.value)
				}
			}
		})
	}

	t.Run("an unknown profile", func(t *testing.T) {
		_, _, err := resolveQuery("turbo", QueryOptions{})
		var e *Error
		if !errors.As(err, &e) || e.Code != CodeInvalidArgument {
			t.Errorf("resolveQuery(turbo) returned %v, want INVALID_ARGUMENT", err)
		}
	})
	t.Run("every value of every enum is known", func(t *testing.T) {
		for _, in := range []QueryOptions{
			{RetrievalMethod: RetrievalVector}, {RetrievalMethod: RetrievalBM25}, {RetrievalMethod: RetrievalHybrid},
			{RerankType: RerankCrossEncoder}, {RerankType: RerankLLM}, {RerankType: RerankAikit}, {RerankType: RerankLocalMaxSim},
			{KBLanguage: KBLanguageAuto}, {KBLanguage: KBLanguageEn}, {KBLanguage: KBLanguageZh},
			{QueryTranslation: QueryTranslationAuto}, {QueryTranslation: QueryTranslationOn}, {QueryTranslation: QueryTranslationOff},
			{QueryTransform: TransformNone}, {QueryTransform: TransformHyDE}, {QueryTransform: TransformMultiQuery}, {QueryTransform: TransformDecomposition}, {QueryTransform: TransformStepBack},
			{IntentMode: IntentOff}, {IntentMode: IntentBinary}, {IntentMode: IntentAdaptive}, {IntentMode: IntentDeepRAG},
			{Language: LangEn}, {Language: LangZh},
			{Agent: AgentWoca}, {Agent: AgentReact}, {Agent: AgentDeep},
		} {
			if _, _, err := resolveQuery(ProfileCustom, in); err != nil {
				t.Errorf("resolveQuery(custom, %+v): %v, want no error for a value the contract lists", in, err)
			}
		}
	})
}
