package engine

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"time"
)

// SettingKind is the value type of a setting: an integer, a decimal, an
// on/off switch, one of a fixed list, or free text.
type SettingKind string

const (
	SettingInt    SettingKind = "int"
	SettingFloat  SettingKind = "float"
	SettingBool   SettingKind = "bool"
	SettingEnum   SettingKind = "enum"
	SettingString SettingKind = "string"
)

// SettingSpec is one row of the settings catalog. Key and Group are stable
// keys: the host supplies the words it shows for them. Min, Max and Step
// bound the numbers of an int or a float, the range inclusive at both ends,
// and Options lists what an enum accepts. IndexAffecting says that a change
// invalidates the index. Default is the value a host that sets nothing gets,
// written as the settings carry it; a boolean is "on" or "off".
type SettingSpec struct {
	Key, Group     string
	Kind           SettingKind
	Min, Max, Step float64
	Options        []string
	IndexAffecting bool
	Default        string
}

// Settings are settings as data: one value, as text, per key of the catalog.
type Settings map[string]string

// Issue names a setting whose value broke a rule. Rule is one of
// unknown_field, not_an_integer, not_a_float, not_a_bool, out_of_range,
// not_an_option and overlap_not_below_chunk_size.
type Issue struct{ Field, Rule string }

// The rules an Issue names.
const (
	ruleUnknownField = "unknown_field"
	ruleNotAnInteger = "not_an_integer"
	ruleNotAFloat    = "not_a_float"
	ruleNotABool     = "not_a_bool"
	ruleOutOfRange   = "out_of_range"
	ruleNotAnOption  = "not_an_option"
	ruleOverlap      = "overlap_not_below_chunk_size"
)

// settingCatalog is every non-provider, non-secret setting, in the order the
// contract lists them. It is data: a host renders it and never restates it.
var settingCatalog = []SettingSpec{
	{Key: "profile", Group: "models", Kind: SettingEnum, Options: []string{"lite", "pro", "custom"}, IndexAffecting: true, Default: "lite"},
	{Key: "embedder", Group: "models", Kind: SettingEnum, Options: []string{"local", "rembed", "remote"}, IndexAffecting: true, Default: "local"},
	{Key: "embed_model", Group: "models", Kind: SettingString, IndexAffecting: true, Default: ""},
	{Key: "rerank_enabled", Group: "models", Kind: SettingBool, Default: "off"},
	{Key: "rerank_type", Group: "models", Kind: SettingEnum, Options: []string{"local_maxsim", "aikit", "cross_encoder", "llm"}, Default: "aikit"},
	{Key: "rerank_top_n", Group: "models", Kind: SettingInt, Min: 1, Max: 50, Step: 1, Default: "5"},
	{Key: "rerank_model", Group: "models", Kind: SettingString, Default: "ms-marco-MiniLM-L-6-v2"},
	{Key: "rerank_model_dir", Group: "models", Kind: SettingString, Default: ""},

	{Key: "agent", Group: "foundation", Kind: SettingEnum, Options: []string{"woca", "react", "deep"}, Default: "woca"},
	{Key: "timeout_seconds", Group: "foundation", Kind: SettingInt, Min: 1, Max: 600, Step: 10, Default: "120"},
	{Key: "max_iterations", Group: "foundation", Kind: SettingInt, Min: 1, Max: 50, Step: 1, Default: "50"},
	{Key: "language", Group: "foundation", Kind: SettingEnum, Options: []string{"en", "zh"}, Default: "en"},

	{Key: "chunk_size", Group: "ingest", Kind: SettingInt, Min: 100, Max: 8000, Step: 100, IndexAffecting: true, Default: "4000"},
	{Key: "chunk_overlap", Group: "ingest", Kind: SettingInt, Min: 0, Max: 2000, Step: 20, IndexAffecting: true, Default: "200"},
	{Key: "section_size", Group: "ingest", Kind: SettingInt, Min: 100, Max: 8000, Step: 100, IndexAffecting: true, Default: "1000"},
	{Key: "chunk_strategy", Group: "ingest", Kind: SettingEnum, Options: []string{"auto", "fixed"}, IndexAffecting: true, Default: "auto"},
	{Key: "exclude_hidden", Group: "ingest", Kind: SettingBool, IndexAffecting: true, Default: "off"},

	{Key: "top_k", Group: "retrieval", Kind: SettingInt, Min: 1, Max: 50, Step: 1, Default: "6"},
	{Key: "candidate_k", Group: "retrieval", Kind: SettingInt, Min: 1, Max: 200, Step: 5, Default: "40"},
	{Key: "retrieval_method", Group: "retrieval", Kind: SettingEnum, Options: []string{"vector", "bm25", "hybrid"}, Default: "hybrid"},
	{Key: "bm25_top_k", Group: "retrieval", Kind: SettingInt, Min: 1, Max: 200, Step: 5, Default: "20"},
	{Key: "hybrid_vector_weight", Group: "retrieval", Kind: SettingFloat, Min: 0, Max: 1, Step: 0.05, Default: "0.5"},
	{Key: "rrf_k", Group: "retrieval", Kind: SettingInt, Min: 1, Max: 200, Step: 5, Default: "60"},
	{Key: "bm25_k1", Group: "retrieval", Kind: SettingFloat, Min: 0, Max: 10, Step: 0.1, Default: "1.5"},
	{Key: "bm25_b", Group: "retrieval", Kind: SettingFloat, Min: 0, Max: 1, Step: 0.05, Default: "0.75"},
	{Key: "min_score", Group: "retrieval", Kind: SettingFloat, Min: 0, Max: 1, Step: 0.01, Default: "0"},
	{Key: "context_expand", Group: "retrieval", Kind: SettingInt, Min: 0, Max: 10, Step: 1, Default: "0"},
	{Key: "context_char_budget", Group: "retrieval", Kind: SettingInt, Min: 1000, Max: 64000, Step: 1000, Default: "16000"},
	{Key: "context_max_chunk_chars", Group: "retrieval", Kind: SettingInt, Min: 100, Max: 4000, Step: 100, Default: "1600"},

	{Key: "kb_language", Group: "transform", Kind: SettingEnum, Options: []string{"auto", "en", "zh"}, Default: "auto"},
	{Key: "query_translation", Group: "transform", Kind: SettingEnum, Options: []string{"auto", "on", "off"}, Default: "auto"},
	{Key: "query_transform", Group: "transform", Kind: SettingEnum, Options: []string{"none", "hyde", "multi_query", "decomposition", "step_back"}, Default: "none"},
	{Key: "multi_query_count", Group: "transform", Kind: SettingInt, Min: 2, Max: 8, Step: 1, Default: "4"},
	{Key: "condense_enabled", Group: "transform", Kind: SettingBool, Default: "on"},

	{Key: "intent_mode", Group: "intent", Kind: SettingEnum, Options: []string{"off", "binary", "adaptive", "deep_rag"}, Default: "adaptive"},
}

// settingByKey is the catalog by key.
var settingByKey = func() map[string]SettingSpec {
	byKey := make(map[string]SettingSpec, len(settingCatalog))
	for _, spec := range settingCatalog {
		byKey[spec.Key] = spec
	}
	return byKey
}()

// SettingCatalog returns every non-provider, non-secret setting, in the
// order the contract lists them and in a new slice.
func SettingCatalog() []SettingSpec {
	out := make([]SettingSpec, len(settingCatalog))
	for i, spec := range settingCatalog {
		out[i] = spec
		out[i].Options = clone(spec.Options)
	}
	return out
}

// ResolveSettings overlays overrides on defaults and validates the result.
//
// A host builds defaults from SettingCatalog, one entry per Default, so that
// every key is present. A key neither map carries is absent, and reads as the
// default of its setting. An invalid value is reported and never repaired: it
// stays in the settings for the host to show. Neither map is changed.
func ResolveSettings(defaults, overrides Settings) (Settings, []Issue) {
	merged := make(Settings, len(defaults)+len(overrides))
	maps.Copy(merged, defaults)
	maps.Copy(merged, overrides)
	return merged, validateSettings(merged)
}

// ApplyProfile applies the profile's forced changes and reports each with a
// typed reason.
//
// effective is the settings as the engine will run them. Every key of the
// catalog is present in it: with the value the profile made of it where the
// profile forced one, and otherwise with the value the typed options hold for
// it. That is the value s carries, unless the typed options read it as the
// default: a key s does not carry, a value that is not of its kind, a zero
// where the zero of a typed field means the default, or a nil pointer where the
// field is one. A key that is not a setting is carried as it is. s is not
// changed.
//
// ApplyProfile reports no issue. A host that needs to know what is wrong with
// s calls ResolveSettings or OptionsFromSettings first.
func ApplyProfile(s Settings) (effective Settings, forced []PolicyNote) {
	profile, index, query, _ := OptionsFromSettings(s)
	index, query, forced = ApplyProfileOptions(index, query)
	effective = make(Settings, len(s)+len(settingCatalog))
	maps.Copy(effective, s)
	maps.Copy(effective, settingsFromOptions(profile, index, query))
	return effective, forced
}

// OptionsFromSettings is the typed form of s: the profile it names, the
// index-affecting keys as IndexOptions and every other key as the QueryOptions
// field of the same meaning. A key s does not carry reads as the default of
// its setting.
//
// The ingest options come back with their defaults filled. The four settings
// whose range includes 0 are pointers in the typed form (spec §19 ruling 14):
// a key s carries becomes a pointer, a 0 included, and an absent one is nil in
// the query options, which reads as the default. The query options otherwise
// come back as s carries them, a zero field being the default that
// ApplyProfileOptions fills.
//
// A key that is not a setting, a value that is not of its kind, a number
// outside its range, a value its enum does not list and an overlap that is
// not below the chunk size come back as Issues. Nothing is repaired on the
// host's behalf: the options carry a value as it was written wherever their
// type can hold it, and where it cannot, the default.
func OptionsFromSettings(s Settings) (Profile, IndexOptions, QueryOptions, []Issue) {
	issues := validateSettings(s)
	profile := Profile(s["profile"])
	if profile == "" {
		profile = ProfileLite
	}
	ingest := withIngestDefaults(IngestOptions{
		ChunkSize:     settingInt(s, "chunk_size"),
		ChunkOverlap:  settingIntPtr(s, "chunk_overlap"),
		SectionSize:   settingInt(s, "section_size"),
		ChunkStrategy: s["chunk_strategy"],
		ExcludeHidden: s["exclude_hidden"] == "on",
	})
	index := IndexOptions{
		Profile:    profile,
		Embedder:   s["embedder"],
		EmbedModel: s["embed_model"],
		Ingest:     &ingest,
	}
	query := QueryOptions{
		TopK:                 settingInt(s, "top_k"),
		CandidateK:           settingInt(s, "candidate_k"),
		BM25TopK:             settingInt(s, "bm25_top_k"),
		RetrievalMethod:      s["retrieval_method"],
		HybridVectorWeight:   settingFloatPtr(s, "hybrid_vector_weight"),
		RRFK:                 settingInt(s, "rrf_k"),
		BM25K1:               settingFloatPtr(s, "bm25_k1"),
		BM25B:                settingFloatPtr(s, "bm25_b"),
		MinScore:             settingFloat(s, "min_score"),
		ContextExpand:        settingInt(s, "context_expand"),
		ContextCharBudget:    settingInt(s, "context_char_budget"),
		ContextMaxChunkChars: settingInt(s, "context_max_chunk_chars"),
		RerankEnabled:        s["rerank_enabled"] == "on",
		RerankType:           s["rerank_type"],
		RerankTopN:           settingInt(s, "rerank_top_n"),
		RerankModel:          s["rerank_model"],
		RerankModelDir:       s["rerank_model_dir"],
		KBLanguage:           s["kb_language"],
		QueryTranslation:     s["query_translation"],
		QueryTransform:       s["query_transform"],
		MultiQueryCount:      settingInt(s, "multi_query_count"),
		// Condense is on unless the host turns it off (decision A3).
		CondenseEnabled: Bool(s["condense_enabled"] != "off"),
		IntentMode:      IntentMode(s["intent_mode"]),
		Language:        Lang(s["language"]),
		Agent:           s["agent"],
		MaxToolRounds:   settingInt(s, "max_iterations"),
		Timeout:         time.Duration(settingInt(s, "timeout_seconds")) * time.Second,
	}
	return profile, index, query, issues
}

// settingsFromOptions is the settings of options as ApplyProfileOptions
// returns them, resolved: one entry per key of the catalog.
func settingsFromOptions(profile Profile, index IndexOptions, query QueryOptions) Settings {
	var ingest IngestOptions
	if index.Ingest != nil {
		ingest = *index.Ingest
	}
	ingest = withIngestDefaults(ingest)
	return Settings{
		"profile":                 string(profile),
		"embedder":                index.Embedder,
		"embed_model":             index.EmbedModel,
		"chunk_size":              strconv.Itoa(ingest.ChunkSize),
		"chunk_overlap":           strconv.Itoa(*ingest.ChunkOverlap),
		"section_size":            strconv.Itoa(ingest.SectionSize),
		"chunk_strategy":          ingest.ChunkStrategy,
		"exclude_hidden":          onOff(ingest.ExcludeHidden),
		"rerank_enabled":          onOff(query.RerankEnabled),
		"rerank_type":             query.RerankType,
		"rerank_top_n":            strconv.Itoa(query.RerankTopN),
		"rerank_model":            query.RerankModel,
		"rerank_model_dir":        query.RerankModelDir,
		"agent":                   query.Agent,
		"timeout_seconds":         strconv.Itoa(int(query.Timeout / time.Second)),
		"max_iterations":          strconv.Itoa(query.MaxToolRounds),
		"language":                string(query.Language),
		"top_k":                   strconv.Itoa(query.TopK),
		"candidate_k":             strconv.Itoa(query.CandidateK),
		"retrieval_method":        query.RetrievalMethod,
		"bm25_top_k":              strconv.Itoa(query.BM25TopK),
		"hybrid_vector_weight":    formatFloat(*query.HybridVectorWeight),
		"rrf_k":                   strconv.Itoa(query.RRFK),
		"bm25_k1":                 formatFloat(*query.BM25K1),
		"bm25_b":                  formatFloat(*query.BM25B),
		"min_score":               formatFloat(query.MinScore),
		"context_expand":          strconv.Itoa(query.ContextExpand),
		"context_char_budget":     strconv.Itoa(query.ContextCharBudget),
		"context_max_chunk_chars": strconv.Itoa(query.ContextMaxChunkChars),
		"kb_language":             query.KBLanguage,
		"query_translation":       query.QueryTranslation,
		"query_transform":         query.QueryTransform,
		"multi_query_count":       strconv.Itoa(query.MultiQueryCount),
		"condense_enabled":        onOff(query.CondenseEnabled == nil || *query.CondenseEnabled),
		"intent_mode":             string(query.IntentMode),
	}
}

// validateSettings checks every key of s against the catalog and returns an
// Issue for each rule a value breaks. The issues come in a stable order: the
// catalog's keys in catalog order, each with the one rule its value breaks;
// then the overlap rule; then the keys the catalog does not know, sorted.
func validateSettings(s Settings) []Issue {
	var issues []Issue
	for _, spec := range settingCatalog {
		if value, ok := s[spec.Key]; ok {
			if rule := brokenRule(spec, value); rule != "" {
				issues = append(issues, Issue{Field: spec.Key, Rule: rule})
			}
		}
	}
	// Both are integers, whatever their range: the overlap is wrong with that
	// chunk size even when it is out of range too.
	if overlap, err := strconv.Atoi(s["chunk_overlap"]); err == nil {
		if size, err := strconv.Atoi(s["chunk_size"]); err == nil && overlap >= size {
			issues = append(issues, Issue{Field: "chunk_overlap", Rule: ruleOverlap})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s)) {
		if _, ok := settingByKey[key]; !ok {
			issues = append(issues, Issue{Field: key, Rule: ruleUnknownField})
		}
	}
	return issues
}

// brokenRule is the rule value breaks as a value of the kind of spec, or ""
// when it breaks none. A value breaks at most one: a number that does not
// parse is not also out of range.
func brokenRule(spec SettingSpec, value string) string {
	switch spec.Kind {
	case SettingInt:
		n, err := strconv.Atoi(value)
		if err != nil {
			return ruleNotAnInteger
		}
		return rangeRule(spec, float64(n))
	case SettingFloat:
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return ruleNotAFloat
		}
		return rangeRule(spec, v)
	case SettingBool:
		if value != "on" && value != "off" {
			return ruleNotABool
		}
	case SettingEnum:
		if !slices.Contains(spec.Options, value) {
			return ruleNotAnOption
		}
	case SettingString:
		// Free text breaks no rule.
	}
	return ""
}

// rangeRule is out_of_range when v is NaN or outside the range of spec, which
// is inclusive at both ends, and "" when v is inside it.
func rangeRule(spec SettingSpec, v float64) string {
	if math.IsNaN(v) || v < spec.Min || v > spec.Max {
		return ruleOutOfRange
	}
	return ""
}

// settingInt is the integer at key. A value that is not an integer, and an
// absent key, read as 0, the default of the setting; the first is reported by
// validateSettings.
func settingInt(s Settings, key string) int {
	n, _ := strconv.Atoi(s[key])
	return n
}

// settingFloat is the float at key, on the terms of settingInt.
func settingFloat(s Settings, key string) float64 {
	v, _ := strconv.ParseFloat(s[key], 64)
	return v
}

// settingIntPtr is the integer at key as a pointer, for the one setting whose
// typed field is one (spec §19 ruling 14): nil for an absent key and for a
// value that is not an integer, which both read as the default, the second
// reported by validateSettings.
func settingIntPtr(s Settings, key string) *int {
	raw, ok := s[key]
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return nil
	}
	return Int(n)
}

// settingFloatPtr is the float at key as a pointer, on the terms of
// settingIntPtr.
func settingFloatPtr(s Settings, key string) *float64 {
	raw, ok := s[key]
	if !ok {
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return Float(v)
}

// formatFloat writes a float as its shortest exact form, which ParseFloat
// reads back as the same number.
func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}
