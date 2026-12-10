package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// Profile is one of kbcli's three retrieval profiles: a named combination of
// models and settings. A profile forces the settings it requires and reports
// every forced change as a PolicyNote.
type Profile string

const (
	ProfileLite   Profile = "lite"
	ProfilePro    Profile = "pro"
	ProfileCustom Profile = "custom"
)

// Policy is what the engine does when a stage cannot run as it was configured.
// Under PolicyLenient the stage falls back and its report says so; under
// PolicyStrict the call fails instead. The lenient policy is kbcli's own
// behaviour, and it is the default: an empty Policy reads as PolicyLenient, as
// an empty Profile reads as ProfileLite, so a host that fills nothing gets
// kbcli's defaults (ruling P73). Any other value is INVALID_ARGUMENT.
type Policy string

const (
	PolicyLenient Policy = "lenient"
	PolicyStrict  Policy = "strict"
)

// Lang is the language a prompt or an answer is written in.
type Lang string

const (
	LangEn Lang = "en"
	LangZh Lang = "zh"
)

// Retrieval methods, rerankers, query transforms and languages, as the
// settings name them. Untyped, so they compare with the strings a Settings
// map carries.
const (
	RetrievalVector = "vector"
	RetrievalBM25   = "bm25"
	RetrievalHybrid = "hybrid"

	RerankCrossEncoder = "cross_encoder"
	RerankLLM          = "llm"
	RerankAikit        = "aikit"
	RerankLocalMaxSim  = "local_maxsim"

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

	AgentReact = "react"
	AgentDeep  = "deep"
	AgentWoca  = "woca"
)

// QueryOptions are query-time. Passed on every call. Never invalidates an
// index. A zero value means the profile default, but for the three fields a
// host sets through Float: there a nil pointer is the default and a pointer to
// 0 is 0 (spec §19 ruling 14).
type QueryOptions struct {
	TopK                 int
	CandidateK           int
	BM25TopK             int
	RetrievalMethod      string
	HybridVectorWeight   *float64 // nil = 0.5; engine.Float(0) is a real zero (spec §19 ruling 14)
	RRFK                 int
	BM25K1               *float64 // nil = 1.5; engine.Float(0) is a real zero
	BM25B                *float64 // nil = 0.75; engine.Float(0) is a real zero
	MinScore             float64
	ContextExpand        int
	ContextCharBudget    int
	ContextMaxChunkChars int
	RerankEnabled        bool
	RerankType           string
	RerankTopN           int
	RerankModel          string
	RerankModelDir       string
	RerankBaseURL        string
	RerankAPIKey         string
	RerankDialect        string        // "cohere_v1" | "cohere_v2" | "tei" | "infinity"
	RerankTimeout        time.Duration // 0 = 15s; independent of Timeout
	KBLanguage           string
	QueryTranslation     string
	QueryTransform       string
	MultiQueryCount      int
	CondenseEnabled      *bool
	IntentMode           IntentMode
	Language             Lang
	Agent                string
	FSDeny               []string
	MaxToolRounds        int
	Timeout              time.Duration
}

// Bool returns a pointer to b, for the one QueryOptions field a host must be
// able to set to false on purpose: CondenseEnabled.
func Bool(b bool) *bool { return &b }

// Float returns a pointer to f, for the three float fields whose legal range
// includes 0.
func Float(f float64) *float64 { return &f }

// Int returns a pointer to i, for IngestOptions.ChunkOverlap.
func Int(i int) *int { return &i }

// ForcedReason is why a profile forced a setting. It is what a host branches
// on; the words of a note are for a person.
type ForcedReason string

const (
	ForcedLiteEmbedder          ForcedReason = "lite_embedder"
	ForcedLiteRerankOff         ForcedReason = "lite_rerank_off"
	ForcedLiteTranslation       ForcedReason = "lite_query_translation"
	ForcedProEmbedder           ForcedReason = "pro_embedder"
	ForcedProRerankType         ForcedReason = "pro_rerank_type"
	ForcedProRerankOn           ForcedReason = "pro_rerank_on"
	ForcedProTranslation        ForcedReason = "pro_query_translation"
	ForcedProRetrievalMethod    ForcedReason = "pro_retrieval_method"
	ForcedProCandidateK         ForcedReason = "pro_candidate_k"
	ForcedProBM25TopK           ForcedReason = "pro_bm25_top_k"
	ForcedCustomEnglishReranker ForcedReason = "custom_english_reranker"
)

// forcedReasons is every ForcedReason, in the order the constants declare them.
var forcedReasons = []ForcedReason{
	ForcedLiteEmbedder, ForcedLiteRerankOff, ForcedLiteTranslation,
	ForcedProEmbedder, ForcedProRerankType, ForcedProRerankOn, ForcedProTranslation,
	ForcedProRetrievalMethod, ForcedProCandidateK, ForcedProBM25TopK,
	ForcedCustomEnglishReranker,
}

// ForcedReasons returns every ForcedReason, in declared order and in a new
// slice.
func ForcedReasons() []ForcedReason { return clone(forcedReasons) }

// PolicyNote records one setting a profile forced: the field, what the host
// asked for, what the profile made of it, and why. Field is the setting's key
// and Old and New are its values as the settings catalog writes them.
type PolicyNote struct {
	Field  string
	Old    string
	New    string
	Reason ForcedReason
}

// profileOf reads p as one of the three profiles. An empty Profile is
// ProfileLite, kbcli's default. Any other value is INVALID_ARGUMENT.
func profileOf(p Profile) (Profile, error) {
	switch p {
	case "":
		return ProfileLite, nil
	case ProfileLite, ProfilePro, ProfileCustom:
		return p, nil
	}
	return "", &Error{
		Code:  CodeInvalidArgument,
		Cause: fmt.Errorf("Profile %q is not one of %q, %q or %q, or empty", p, ProfileLite, ProfilePro, ProfileCustom),
	}
}

// policyOf reads p as one of the two policies. An empty Policy is
// PolicyLenient, kbcli's default, as an empty Profile is ProfileLite (ruling
// P73). Any other value but the two is INVALID_ARGUMENT.
func policyOf(p Policy) (Policy, error) {
	switch p {
	case "":
		return PolicyLenient, nil
	case PolicyLenient, PolicyStrict:
		return p, nil
	}
	return "", &Error{
		Code:  CodeInvalidArgument,
		Cause: fmt.Errorf("Policy %q is not one of %q or %q, or empty", p, PolicyLenient, PolicyStrict),
	}
}

// forcedEmbedder is the embedder a profile requires, and the reason the note
// of a forced change carries. Both are empty when the host's choice stands:
// under custom, and under a profile that is none of the three.
func forcedEmbedder(profile Profile) (string, ForcedReason) {
	switch profile {
	case "", ProfileLite:
		return embed.ProviderLocal, ForcedLiteEmbedder
	case ProfilePro:
		return embed.ProviderRembed, ForcedProEmbedder
	}
	return "", ""
}

// ApplyProfileOptions applies the forced changes of index.Profile to index and
// to query, and returns both with one PolicyNote for every setting that was
// forced. An empty Profile reads as ProfileLite.
//
// Under lite a neural embedder goes back to the hash embedder, under pro the
// hash embedder goes to the neural one; custom forces nothing. An empty
// Embedder is the profile's own default, so it is never a forced change.
//
// query comes back with its defaults filled, as QueryOptions documents that a
// zero value is the default, and the profile applied on top: a profile forces
// exactly the settings it requires, and a host's other choices stand (a lite
// user's top_k stays what it set, and an explicit 0 stays 0). Under custom
// nothing is forced, but one combination is flagged: the hash embedder with
// reranking on and the bundled reranker, which is English-only.
func ApplyProfileOptions(index IndexOptions, query QueryOptions) (IndexOptions, QueryOptions, []PolicyNote) {
	index, notes := forceIndexProfile(index)
	query = withQueryDefaults(query)
	notes = append(notes, forceQueryProfile(index.Profile, index.Embedder, &query)...)
	return index, query, notes
}

// forceIndexProfile applies the profile's embedder rule to index and returns
// it with the note of the change, when there was one.
func forceIndexProfile(index IndexOptions) (IndexOptions, []PolicyNote) {
	forced, reason := forcedEmbedder(index.Profile)
	if forced == "" || index.Embedder == "" || index.Embedder == forced {
		return index, nil
	}
	notes := []PolicyNote{{Field: "embedder", Old: index.Embedder, New: forced, Reason: reason}}
	index.Embedder = forced
	return index, notes
}

// proCandidateK and proBM25TopK are the narrowest pools pro reranks from.
const (
	proCandidateK = 50
	proBM25TopK   = 50
)

// forceQueryProfile applies the profile's query-time rules to query, whose
// defaults must be filled: the rules read a setting as the host would see it,
// never as a zero. embedder is the provider the index would be built with, ""
// reading as the hash embedder. It returns one note per forced change, in the
// order the rules apply.
func forceQueryProfile(profile Profile, embedder string, query *QueryOptions) []PolicyNote {
	var notes []PolicyNote
	force := func(field, old, next string, reason ForcedReason) {
		if old != next {
			notes = append(notes, PolicyNote{Field: field, Old: old, New: next, Reason: reason})
		}
	}
	switch profile {
	case "", ProfileLite:
		// Lite has no model: neural reranking is unavailable, and query
		// translation carries cross-language recall on the lexical lane.
		force("rerank_enabled", onOff(query.RerankEnabled), "off", ForcedLiteRerankOff)
		query.RerankEnabled = false
		force("query_translation", query.QueryTranslation, QueryTranslationAuto, ForcedLiteTranslation)
		query.QueryTranslation = QueryTranslationAuto
	case ProfilePro:
		// Pro reranks with the token-level model it embeds with, which needs
		// both lanes and wider pools to rerank from.
		force("rerank_type", query.RerankType, RerankLocalMaxSim, ForcedProRerankType)
		query.RerankType = RerankLocalMaxSim
		force("rerank_enabled", onOff(query.RerankEnabled), "on", ForcedProRerankOn)
		query.RerankEnabled = true
		force("query_translation", query.QueryTranslation, QueryTranslationAuto, ForcedProTranslation)
		query.QueryTranslation = QueryTranslationAuto
		force("retrieval_method", query.RetrievalMethod, RetrievalHybrid, ForcedProRetrievalMethod)
		query.RetrievalMethod = RetrievalHybrid
		if query.CandidateK < proCandidateK {
			force("candidate_k", strconv.Itoa(query.CandidateK), strconv.Itoa(proCandidateK), ForcedProCandidateK)
			query.CandidateK = proCandidateK
		}
		if query.BM25TopK < proBM25TopK {
			force("bm25_top_k", strconv.Itoa(query.BM25TopK), strconv.Itoa(proBM25TopK), ForcedProBM25TopK)
			query.BM25TopK = proBM25TopK
		}
	case ProfileCustom:
		// Nothing is forced. The note is a flag, not a change: the combination
		// stands, and the host learns what it costs.
		if (embedder == "" || embedder == embed.ProviderLocal) && query.RerankEnabled && query.RerankType == RerankAikit {
			notes = append(notes, PolicyNote{Field: "rerank_type", Old: RerankAikit, New: RerankAikit, Reason: ForcedCustomEnglishReranker})
		}
	}
	return notes
}

// resolveQuery validates in, fills every default and applies the profile, and
// returns the options a search runs with and what the profile forced.
//
// An unknown Profile, or a value of one of the enum fields that the contract
// does not list, is INVALID_ARGUMENT: a profile never repairs an unknown
// value. An empty one is the default. A negative number is a zero.
func resolveQuery(profile Profile, in QueryOptions) (QueryOptions, []PolicyNote, error) {
	profile, err := profileOf(profile)
	if err != nil {
		return QueryOptions{}, nil, err
	}
	if err := validateQueryEnums(in); err != nil {
		return QueryOptions{}, nil, err
	}
	// The profile alone stands in for the index half: the query-time rules
	// read nothing of it but the embedder, which a search does not carry.
	_, out, notes := ApplyProfileOptions(IndexOptions{Profile: profile}, in)
	return out, notes, nil
}

// withQueryDefaults reads every zero of in as the default of its field: the
// contract's list of defaults, which are those of kbcli's own default
// configuration (task 1.10 pins that; the engine cannot import the package
// that holds them). A nil CondenseEnabled is on (decision A3). For
// HybridVectorWeight, BM25K1 and BM25B a nil pointer is the default and what a
// pointer holds is kept, 0 included (spec §19 ruling 14); what comes back holds
// a pointer for each. RerankModelDir, RerankBaseURL and RerankAPIKey have no
// default, and FSDeny is the host's.
func withQueryDefaults(in QueryOptions) QueryOptions {
	if in.TopK <= 0 {
		in.TopK = 6
	}
	if in.CandidateK <= 0 {
		in.CandidateK = 40
	}
	if in.BM25TopK <= 0 {
		in.BM25TopK = 20
	}
	if in.RetrievalMethod == "" {
		in.RetrievalMethod = RetrievalHybrid
	}
	// The three fields a host sets through Float keep a 0 (spec §19 ruling
	// 14); a nil pointer, and a negative number as everywhere else, are the
	// default.
	if in.HybridVectorWeight == nil || *in.HybridVectorWeight < 0 {
		in.HybridVectorWeight = Float(0.5)
	}
	if in.RRFK <= 0 {
		in.RRFK = 60
	}
	if in.BM25K1 == nil || *in.BM25K1 < 0 {
		in.BM25K1 = Float(1.5)
	}
	if in.BM25B == nil || *in.BM25B < 0 {
		in.BM25B = Float(0.75)
	}
	if in.MinScore < 0 {
		in.MinScore = 0
	}
	if in.ContextExpand < 0 {
		in.ContextExpand = 0
	}
	if in.ContextCharBudget <= 0 {
		in.ContextCharBudget = 16000
	}
	if in.ContextMaxChunkChars <= 0 {
		in.ContextMaxChunkChars = 1600
	}
	if in.RerankType == "" {
		in.RerankType = RerankAikit
	}
	if in.RerankTopN <= 0 {
		in.RerankTopN = 5
	}
	if in.RerankModel == "" {
		in.RerankModel = "ms-marco-MiniLM-L-6-v2"
	}
	if in.KBLanguage == "" {
		in.KBLanguage = KBLanguageAuto
	}
	if in.QueryTranslation == "" {
		in.QueryTranslation = QueryTranslationAuto
	}
	if in.QueryTransform == "" {
		in.QueryTransform = TransformNone
	}
	if in.MultiQueryCount <= 0 {
		in.MultiQueryCount = 4
	}
	if in.CondenseEnabled == nil {
		in.CondenseEnabled = Bool(true)
	}
	if in.IntentMode == "" {
		in.IntentMode = IntentAdaptive
	}
	if in.Language == "" {
		in.Language = LangEn
	}
	if in.Agent == "" {
		in.Agent = AgentReact
	}
	if in.MaxToolRounds <= 0 {
		in.MaxToolRounds = 50
	}
	if in.Timeout <= 0 {
		in.Timeout = 120 * time.Second
	}
	return in
}

// validateQueryEnums refuses a value of an enum field that the contract does
// not list. An empty value is the default and passes.
func validateQueryEnums(in QueryOptions) error {
	for _, field := range []struct {
		name    string
		value   string
		options []string
	}{
		{"RetrievalMethod", in.RetrievalMethod, []string{RetrievalVector, RetrievalBM25, RetrievalHybrid}},
		{"RerankType", in.RerankType, []string{RerankCrossEncoder, RerankLLM, RerankAikit, RerankLocalMaxSim}},
		{"KBLanguage", in.KBLanguage, []string{KBLanguageAuto, KBLanguageEn, KBLanguageZh}},
		{"QueryTranslation", in.QueryTranslation, []string{QueryTranslationAuto, QueryTranslationOn, QueryTranslationOff}},
		{"QueryTransform", in.QueryTransform, []string{TransformNone, TransformHyDE, TransformMultiQuery, TransformDecomposition, TransformStepBack}},
		{"IntentMode", string(in.IntentMode), []string{string(IntentOff), string(IntentBinary), string(IntentAdaptive), string(IntentDeepRAG)}},
		{"Language", string(in.Language), []string{string(LangEn), string(LangZh)}},
		{"Agent", in.Agent, []string{AgentReact, AgentDeep, AgentWoca}},
	} {
		if field.value != "" && !slices.Contains(field.options, field.value) {
			return &Error{
				Code:  CodeInvalidArgument,
				Cause: fmt.Errorf("Options.%s %q is not one of %s", field.name, field.value, oneOf(field.options)),
			}
		}
	}
	return nil
}

// onOff is how a boolean setting is written.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// oneOf lists options as a quoted list for an error: "a", "b" or "c".
func oneOf(options []string) string {
	quoted := make([]string, len(options))
	for i, option := range options {
		quoted[i] = strconv.Quote(option)
	}
	switch len(quoted) {
	case 0:
		return "no value"
	case 1:
		return quoted[0]
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

// embedChoice is the embedder an index is built with: the provider, and for
// rembed the model ref. The local provider takes no model, so its Model is
// empty.
type embedChoice struct{ Provider, Model string }

// embedChoiceFor is the embedder the profile makes of the host's explicit
// choice. explicit is "", "local" or "rembed"; under lite and pro the profile's
// embedder wins, under custom the host's choice stands and "" is the setting's
// default, the hash embedder.
//
// For rembed the choice carries the default model ref. indexOptionsFor
// replaces it with the model the host named, so a choice is always one the
// loader can be asked for as it is.
//
// An explicit embedder that is neither local nor rembed, and a profile that is
// none of the three, are INVALID_ARGUMENT: an unknown provider is refused here
// and never reaches the loader or embed.DomainVersion (ruling P44).
func embedChoiceFor(profile Profile, explicit string) (embedChoice, error) {
	profile, err := profileOf(profile)
	if err != nil {
		return embedChoice{}, err
	}
	switch explicit {
	case "", embed.ProviderLocal, embed.ProviderRembed, embed.ProviderRemote:
	default:
		return embedChoice{}, &Error{
			Code: CodeInvalidArgument,
			Cause: fmt.Errorf("Embedder %q is not one of %q, %q or %q, or empty",
				explicit, embed.ProviderLocal, embed.ProviderRembed, embed.ProviderRemote),
		}
	}
	provider := explicit
	if forced, _ := forcedEmbedder(profile); forced != "" {
		provider = forced
	}
	if provider == "" {
		provider = embed.ProviderLocal
	}
	choice := embedChoice{Provider: provider}
	if provider == embed.ProviderRembed {
		choice.Model = embed.DefaultRembedRef
	}
	return choice, nil
}
