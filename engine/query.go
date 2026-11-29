package engine

import (
	"fmt"
	"time"

	"github.com/ProjAnvil/kbcli/internal/embed"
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

// Lang is the language a prompt or an answer is written in.
type Lang string

const (
	LangEn Lang = "en"
	LangZh Lang = "zh"
)

// QueryOptions are query-time. Passed on every call. Never invalidates an
// index. A zero value means the profile default.
type QueryOptions struct {
	TopK                 int
	CandidateK           int
	BM25TopK             int
	RetrievalMethod      string
	HybridVectorWeight   float64
	RRFK                 int
	BM25K1               float64
	BM25B                float64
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

// ForcedReason is why a profile forced a setting. It is what a host branches
// on; the words of a note are for a person.
type ForcedReason string

const (
	ForcedLiteEmbedder ForcedReason = "lite_embedder"
	ForcedProEmbedder  ForcedReason = "pro_embedder"
)

// PolicyNote records one setting a profile forced: the field, what the host
// asked for, what the profile made of it, and why.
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
// In this release only the embedder is forced. Under lite a neural embedder
// goes back to the hash embedder, under pro the hash embedder goes to the
// neural one; custom forces nothing. An empty Embedder is the profile's own
// default, so it is never a forced change. The query-time rules arrive with
// the search; query is returned as it was given.
func ApplyProfileOptions(index IndexOptions, query QueryOptions) (IndexOptions, QueryOptions, []PolicyNote) {
	var notes []PolicyNote
	if forced, reason := forcedEmbedder(index.Profile); forced != "" && index.Embedder != "" && index.Embedder != forced {
		notes = append(notes, PolicyNote{Field: "embedder", Old: index.Embedder, New: forced, Reason: reason})
		index.Embedder = forced
	}
	return index, query, notes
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
	case "", embed.ProviderLocal, embed.ProviderRembed:
	default:
		return embedChoice{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("Embedder %q is not one of %q or %q, or empty", explicit, embed.ProviderLocal, embed.ProviderRembed),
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
