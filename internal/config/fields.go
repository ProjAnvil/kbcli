package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/embed"
)

// FieldKind is the value type of a configuration field.
type FieldKind int

const (
	// FieldInt is an integer knob.
	FieldInt FieldKind = iota
	// FieldFloat is a decimal knob.
	FieldFloat
	// FieldBool is an on/off switch.
	FieldBool
	// FieldEnum is one of a fixed set of strings.
	FieldEnum
	// FieldString is free-form text.
	FieldString
)

// Field describes one editable configuration knob. The settings screen, the
// workspace overrides and the CLI config command all share this catalog so a
// key can never drift between them.
type Field struct {
	Key         string
	Label       string
	Group       string
	Kind        FieldKind
	Min         float64
	Max         float64
	Step        float64
	Options     []string
	IndexAffect bool
	Secret      bool
	Help        string
}

const (
	groupModels     = "Profile & Models"
	groupLLM        = "LLM"
	groupFoundation = "Foundation"
	groupIngestion  = "Ingestion"
	groupRetrieval  = "Retrieval"
	groupTransform  = "Query Transform"
	groupIntent     = "Intent"
	groupSession    = "Session"
)

// fieldCatalog is the settings catalog the settings screen renders from, in
// the order the screen has always shown it. buildFieldCatalog makes it from
// two sources: the fields only the host knows, and the engine's settings.
var fieldCatalog = buildFieldCatalog()

// catalogOrder lists every key of the catalog, in the order the screen shows
// it. The blank lines are the groups the screen puts together.
var catalogOrder = []string{
	"profile", "embedder", "embed_model",
	"embed_base_url", "embed_api_key", "embed_dim", "embed_prefix_query", "embed_prefix_document", "embed_dialect",
	"rerank_enabled", "rerank_type", "rerank_top_n", "rerank_model",
	"rerank_model_path", "rerank_base_url", "rerank_api_key", "rerank_dialect", "rerank_timeout_seconds",

	"chat_provider", "api_key", "base_url", "model",

	"agent", "index_file", "timeout_seconds", "max_iterations",

	"chunk_size", "chunk_overlap", "section_size", "chunk_strategy", "exclude_hidden",

	"top_k", "candidate_k", "retrieval_method", "bm25_top_k", "hybrid_vector_weight", "rrf_k", "bm25_k1",
	"bm25_b", "min_score", "context_expand", "context_char_budget", "context_max_chunk_chars",

	"kb_language", "query_translation", "query_transform", "multi_query_count", "condense_enabled",

	"intent_mode", "intent_provider", "intent_api_key", "intent_base_url", "intent_model",

	"language", "session_enabled", "facts_enabled", "facts_max_per_category", "facts_similarity_threshold", "facts_recent_context_turns", "compact_after_turns",
	"session_memory_top_k",
}

// hostFields are the fields only the host knows, whole: the provider and the
// secret fields, which are never engine settings; the name of the index file
// and the path of the reranker; and the session memory, which belongs to the
// host (ruling 9).
var hostFields = map[string]Field{
	"rerank_model_path":      {Key: "rerank_model_path", Label: "Rerank model path", Group: groupModels, Kind: FieldString, Help: "Empty uses ~/.kbcli/model/<rerank_model>."},
	"rerank_base_url":        {Key: "rerank_base_url", Label: "Rerank URL", Group: groupModels, Kind: FieldString, Help: "Cross-encoder /rerank endpoint base URL."},
	"rerank_api_key":         {Key: "rerank_api_key", Label: "Rerank key", Group: groupModels, Kind: FieldString, Secret: true},
	"rerank_dialect":         {Key: "rerank_dialect", Label: "Rerank dialect", Group: groupModels, Kind: FieldEnum, Options: []string{RerankDialectCohereV1, RerankDialectCohereV2, RerankDialectTEI, RerankDialectInfinity}, Help: "Remote rerank wire shape. TEI returns logits; the engine normalizes them."},
	"rerank_timeout_seconds": {Key: "rerank_timeout_seconds", Label: "Rerank timeout (s)", Group: groupModels, Kind: FieldInt, Min: 1, Max: 600, Step: 1, Help: "Bounds one remote rerank call. Independent of the query timeout."},

	"embed_base_url":        {Key: "embed_base_url", Label: "Embed URL", Group: groupModels, Kind: FieldString, Help: "Remote embeddings endpoint base URL; the engine appends /v1/embeddings."},
	"embed_api_key":         {Key: "embed_api_key", Label: "Embed key", Group: groupModels, Kind: FieldString, Secret: true, Help: "Remote embeddings API key. Never printed in full."},
	"embed_dim":             {Key: "embed_dim", Label: "Embed dimension", Group: groupModels, Kind: FieldInt, Min: 1, Max: 8192, Step: 1, IndexAffect: true, Help: "Vector width the remote model returns. Changing this requires a re-index."},
	"embed_prefix_query":    {Key: "embed_prefix_query", Label: "Query prefix", Group: groupModels, Kind: FieldString, Help: "Prefix prepended to search queries, e.g. 'query: '. Query-time only; no re-index needed."},
	"embed_prefix_document": {Key: "embed_prefix_document", Label: "Document prefix", Group: groupModels, Kind: FieldString, IndexAffect: true, Help: "Prefix prepended to indexed passages, e.g. 'passage: '. Changing this requires a re-index."},
	"embed_dialect":         {Key: "embed_dialect", Label: "Embed dialect", Group: groupModels, Kind: FieldEnum, Options: []string{EmbedDialectOpenAI, EmbedDialectCohere, EmbedDialectTEI}, Help: "Remote embeddings wire shape. openai sends the dimensions parameter. Request shape only; no re-index needed."},

	"chat_provider": {Key: "chat_provider", Label: "Chat provider", Group: groupLLM, Kind: FieldEnum, Options: []string{ChatProviderOpenAI, ChatProviderAnthropic}, Help: "Chat API protocol. OpenAI-compatible or Anthropic Messages."},
	"api_key":       {Key: "api_key", Label: "API key", Group: groupLLM, Kind: FieldString, Secret: true, Help: "LLM API key. Never printed in full."},
	"base_url":      {Key: "base_url", Label: "Base URL", Group: groupLLM, Kind: FieldString, Help: "Chat Completions or Anthropic Messages endpoint."},
	"model":         {Key: "model", Label: "Chat model", Group: groupLLM, Kind: FieldString, Help: "Model name sent to the endpoint."},

	"index_file": {Key: "index_file", Label: "Index file", Group: groupFoundation, Kind: FieldString, Help: "Vector file name inside a workspace."},

	"intent_provider": {Key: "intent_provider", Label: "Intent provider", Group: groupIntent, Kind: FieldEnum, Options: []string{IntentProviderInherit, ChatProviderOpenAI, ChatProviderAnthropic}, Help: "inherit uses the global chat provider, endpoint, model and key."},
	"intent_api_key":  {Key: "intent_api_key", Label: "Intent key", Group: groupIntent, Kind: FieldString, Secret: true, Help: "Empty inherits the global API key."},
	"intent_base_url": {Key: "intent_base_url", Label: "Intent URL", Group: groupIntent, Kind: FieldString, Help: "Empty inherits the global base URL, with the provider's default fallback."},
	"intent_model":    {Key: "intent_model", Label: "Intent model", Group: groupIntent, Kind: FieldString, Help: "Empty inherits the global chat model."},

	"session_enabled":            {Key: "session_enabled", Label: "Session memory", Group: groupSession, Kind: FieldBool, Help: "Porto: persist per-workspace turns, summary and facts across TUI runs."},
	"facts_enabled":              {Key: "facts_enabled", Label: "Fact extraction", Group: groupSession, Kind: FieldBool, Help: "Porto: extract durable decisions, preferences, context and open questions."},
	"facts_max_per_category":     {Key: "facts_max_per_category", Label: "Facts cap", Group: groupSession, Kind: FieldInt, Min: 1, Max: 100, Step: 1, Help: "Porto: oldest active fact is evicted past this cap."},
	"facts_similarity_threshold": {Key: "facts_similarity_threshold", Label: "Fact Jaccard", Group: groupSession, Kind: FieldFloat, Min: 0, Max: 1, Step: 0.05, Help: "Porto: token Jaccard threshold for upsert deduplication."},
	"facts_recent_context_turns": {Key: "facts_recent_context_turns", Label: "Fact context turns", Group: groupSession, Kind: FieldInt, Min: 1, Max: 20, Step: 1, Help: "Porto: recent turns passed to fact extraction."},
	"compact_after_turns":        {Key: "compact_after_turns", Label: "Compact after", Group: groupSession, Kind: FieldInt, Min: 1, Max: 1000, Step: 5, Help: "Porto: summarize older turns once history exceeds this count."},
	"session_memory_top_k":       {Key: "session_memory_top_k", Label: "Memory top K", Group: groupSession, Kind: FieldInt, Min: 0, Max: 50, Step: 1, Help: "Porto: session-isolated memory passages injected each round. 0 disables."},
}

// fieldText is what the host adds to an engine-backed field.
type fieldText struct {
	label, group, help string
}

// engineFields are the engine-backed fields, by key, with their text. What a
// field is (its kind, range, step, options and index flag) is the engine's,
// from engine.SettingCatalog. The engine's groups are stable keys, so the
// group the screen shows is the host's: language sits with the session, where
// the screen has always had it.
var engineFields = map[string]fieldText{
	"profile":        {label: "Profile", group: groupModels, help: "lite: zero downloads, hash embedder, no rerank (default). pro: multilingual neural embeddings + hybrid + token-level MaxSim rerank. custom: manual. Changing this requires a re-index."},
	"embedder":       {label: "Embedder", group: groupModels, help: "Changing this requires a re-index."},
	"embed_model":    {label: "Embed model", group: groupModels, help: "Neural model reference. Changing this requires a re-index."},
	"rerank_enabled": {label: "Rerank", group: groupModels, help: "Porto: enable post-retrieval reranking."},
	"rerank_type":    {label: "Rerank backend", group: groupModels, help: "local_maxsim: same rembed model, token-level, offline. aikit: bundled English cross-encoder."},
	"rerank_top_n":   {label: "Rerank top N", group: groupModels},
	"rerank_model":   {label: "Rerank model", group: groupModels, help: "Model name: HF leaf name or external HTTP model."},

	"agent":           {label: "Agent", group: groupFoundation, help: "Answer generation graph. woca (default) runs the WoCA engine host plane; react and deep run langchain-golang graphs."},
	"timeout_seconds": {label: "Timeout (s)", group: groupFoundation},
	"max_iterations":  {label: "Max iterations", group: groupFoundation},

	"chunk_size":     {label: "Chunk size", group: groupIngestion, help: "Rune cap for plain-text chunks only (default 4000). Structured formats use section_size. Changing this requires a re-index."},
	"chunk_overlap":  {label: "Chunk overlap", group: groupIngestion, help: "Rune overlap between chunks (default 200). Changing this requires a re-index."},
	"section_size":   {label: "Section size", group: groupIngestion, help: "Rune cap for one structured section: Markdown heading, CSV row group, HTML heading, PDF page, DOCX section (default 1000). Changing this requires a re-index."},
	"chunk_strategy": {label: "Chunk strategy", group: groupIngestion, help: "auto picks a structure-aware chunker per file extension; fixed forces the legacy single-size splitter for every format. Changing this requires a re-index."},
	"exclude_hidden": {label: "Exclude hidden", group: groupIngestion, help: "Skip dot-prefixed files and directories during a walk. Changing this requires a re-index."},

	"top_k":                   {label: "Top K", group: groupRetrieval, help: "Final number of evidence passages."},
	"candidate_k":             {label: "Candidate K", group: groupRetrieval, help: "Broad candidate pool fetched before reranking (default 40). Query-time only; no re-index needed."},
	"retrieval_method":        {label: "Retrieval", group: groupRetrieval, help: "Default: hybrid. Fuses dense vectors with BM25 by weighted RRF. vector and bm25 select a single channel."},
	"bm25_top_k":              {label: "BM25 candidate K", group: groupRetrieval, help: "Porto: sparse candidate pool amplification before RRF fusion."},
	"hybrid_vector_weight":    {label: "Vector weight", group: groupRetrieval, help: "Porto: RRF weight for the vector list; BM25 gets 1-w."},
	"rrf_k":                   {label: "RRF k", group: groupRetrieval, help: "Porto: reciprocal rank smoothing constant, default 60."},
	"bm25_k1":                 {label: "BM25 k1", group: groupRetrieval, help: "Porto: term frequency saturation."},
	"bm25_b":                  {label: "BM25 b", group: groupRetrieval, help: "Porto: length normalization."},
	"min_score":               {label: "Min score", group: groupRetrieval, help: "kbcli extension: drop hits below this score."},
	"context_expand":          {label: "Adjacent chunks", group: groupRetrieval, help: "kbcli extension: expand each hit with neighbouring chunks."},
	"context_char_budget":     {label: "Context budget", group: groupRetrieval, help: "Porto: character budget for the assembled prompt."},
	"context_max_chunk_chars": {label: "Per-chunk cap", group: groupRetrieval, help: "Porto: per-citation character cap."},

	"kb_language":       {label: "KB language", group: groupTransform, help: "auto detects the corpus language from indexed chunks."},
	"query_translation": {label: "Query translation", group: groupTransform, help: "auto translates only when query and KB language differ."},
	"query_transform":   {label: "Query transform", group: groupTransform, help: "Porto: HyDE / multi-query / decomposition / step-back. Needs an LLM."},
	"multi_query_count": {label: "Query variants", group: groupTransform},
	"condense_enabled":  {label: "Condense query", group: groupTransform, help: "Porto: resolve pronouns and ellipsis from recent history before retrieval."},

	"intent_mode": {label: "Intent mode", group: groupIntent, help: "Porto: off / binary (direct|rag) / adaptive (direct|quick_rag|deep_rag)."},

	"language": {label: "Language", group: groupSession, help: "TUI and prompt language. Query-time only."},
}

// buildFieldCatalog makes the catalog: each key of catalogOrder as the host
// defines it or, when the engine backs the field, as the engine's catalog
// says of it.
//
// For intent_mode alone the options are the engine's without deep_rag, which
// config.Validate refuses for the TUI.
//
// The tables are code, so a key that the order lists and neither source
// defines, or that a source defines and the order does not list, is a mistake
// to catch the moment the package loads, not a field the screen loses.
func buildFieldCatalog() []Field {
	if len(hostFields)+len(engineFields) != len(catalogOrder) {
		panic(fmt.Errorf("config: the catalog order lists %d keys, and the two sources define %d and %d",
			len(catalogOrder), len(hostFields), len(engineFields)))
	}
	specs := make(map[string]engine.SettingSpec, len(engineFields))
	for _, spec := range engine.SettingCatalog() {
		specs[spec.Key] = spec
	}
	out := make([]Field, 0, len(catalogOrder))
	for _, key := range catalogOrder {
		if host, ok := hostFields[key]; ok {
			out = append(out, host)
			continue
		}
		spec, backed := specs[key]
		text, described := engineFields[key]
		if !backed || !described {
			panic(fmt.Errorf("config: %q is neither a host-only field nor an engine-backed one (the engine lists it: %t, the catalog describes it: %t)",
				key, backed, described))
		}
		options := slices.Clone(spec.Options)
		if key == "intent_mode" {
			options = slices.DeleteFunc(options, func(option string) bool { return option == string(engine.IntentDeepRAG) })
		}
		out = append(out, Field{
			Key:         key,
			Label:       text.label,
			Group:       text.group,
			Kind:        fieldKind(spec.Kind),
			Min:         spec.Min,
			Max:         spec.Max,
			Step:        spec.Step,
			Options:     options,
			IndexAffect: spec.IndexAffecting,
			Help:        text.help,
		})
	}
	return out
}

// fieldKind is the FieldKind of an engine.SettingKind.
func fieldKind(kind engine.SettingKind) FieldKind {
	switch kind {
	case engine.SettingInt:
		return FieldInt
	case engine.SettingFloat:
		return FieldFloat
	case engine.SettingBool:
		return FieldBool
	case engine.SettingEnum:
		return FieldEnum
	case engine.SettingString:
		return FieldString
	}
	panic(fmt.Errorf("config: the engine setting kind %q has no FieldKind", kind))
}

// Fields returns the ordered field catalog. Callers must not mutate it.
func Fields() []Field {
	out := make([]Field, len(fieldCatalog))
	copy(out, fieldCatalog)
	return out
}

// FieldByKey looks up one field.
func FieldByKey(key string) (Field, bool) {
	for _, f := range fieldCatalog {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}

// FieldKeys returns every key in catalog order.
func FieldKeys() []string {
	out := make([]string, 0, len(fieldCatalog))
	for _, f := range fieldCatalog {
		out = append(out, f.Key)
	}
	return out
}

// IndexAffectingKeys lists fields that invalidate an existing vector index.
func IndexAffectingKeys() []string {
	var out []string
	for _, f := range fieldCatalog {
		if f.IndexAffect {
			out = append(out, f.Key)
		}
	}
	return out
}

// GetField returns the current value of key with its concrete Go type.
func (c *Config) GetField(key string) (any, error) {
	if c == nil {
		return nil, fmt.Errorf("config: nil receiver")
	}
	switch key {
	case "api_key":
		return c.APIKey, nil
	case "base_url":
		return c.BaseURL, nil
	case "model":
		return c.Model, nil
	case "chat_provider":
		return c.ChatProvider, nil
	case "embedder":
		return c.Embedder, nil
	case "embed_model":
		return c.EmbedModel, nil
	case "embed_base_url":
		return c.EmbedBaseURL, nil
	case "embed_api_key":
		return c.EmbedAPIKey, nil
	case "embed_dim":
		return c.EmbedDim, nil
	case "embed_prefix_query":
		return c.EmbedPrefixQuery, nil
	case "embed_prefix_document":
		return c.EmbedPrefixDocument, nil
	case "embed_dialect":
		return c.EmbedDialect, nil
	case "rerank_dialect":
		return c.RerankDialect, nil
	case "rerank_timeout_seconds":
		return c.RerankTimeoutSeconds, nil
	case "agent":
		return c.Agent, nil
	case "profile":
		return c.Profile, nil
	case "index_file":
		return c.IndexFileName, nil
	case "timeout_seconds":
		return c.TimeoutSeconds, nil
	case "max_iterations":
		return c.MaxIterations, nil
	case "chunk_size":
		return c.ChunkSize, nil
	case "chunk_overlap":
		return c.ChunkOverlap, nil
	case "section_size":
		return c.SectionSize, nil
	case "chunk_strategy":
		return c.ChunkStrategy, nil
	case "exclude_hidden":
		return c.ExcludeHidden, nil
	case "top_k":
		return c.TopK, nil
	case "candidate_k":
		return c.CandidateK, nil
	case "retrieval_method":
		return c.RetrievalMethod, nil
	case "bm25_top_k":
		return c.BM25TopK, nil
	case "hybrid_vector_weight":
		return c.HybridVectorWeight, nil
	case "rrf_k":
		return c.RRFK, nil
	case "bm25_k1":
		return c.BM25K1, nil
	case "bm25_b":
		return c.BM25B, nil
	case "min_score":
		return c.MinScore, nil
	case "context_expand":
		return c.ContextExpand, nil
	case "context_char_budget":
		return c.ContextCharBudget, nil
	case "context_max_chunk_chars":
		return c.ContextMaxChunkChars, nil
	case "rerank_enabled":
		return c.RerankEnabled, nil
	case "rerank_type":
		return c.RerankType, nil
	case "rerank_top_n":
		return c.RerankTopN, nil
	case "rerank_base_url":
		return c.RerankBaseURL, nil
	case "rerank_model":
		return c.RerankModel, nil
	case "rerank_model_path":
		return c.RerankModelPath, nil
	case "rerank_api_key":
		return c.RerankAPIKey, nil
	case "kb_language":
		return c.KBLanguage, nil
	case "query_translation":
		return c.QueryTranslation, nil
	case "query_transform":
		return c.QueryTransform, nil
	case "multi_query_count":
		return c.MultiQueryCount, nil
	case "condense_enabled":
		return c.CondenseEnabled, nil
	case "intent_mode":
		return c.IntentMode, nil
	case "intent_provider":
		return c.IntentProvider, nil
	case "intent_api_key":
		return c.IntentAPIKey, nil
	case "intent_base_url":
		return c.IntentBaseURL, nil
	case "intent_model":
		return c.IntentModel, nil
	case "language":
		return c.Language, nil
	case "session_enabled":
		return c.SessionEnabled, nil
	case "facts_enabled":
		return c.FactsEnabled, nil
	case "facts_max_per_category":
		return c.FactsMaxPerCategory, nil
	case "facts_similarity_threshold":
		return c.FactsSimilarityThreshold, nil
	case "facts_recent_context_turns":
		return c.FactsRecentContextTurns, nil
	case "compact_after_turns":
		return c.CompactAfterTurns, nil
	case "session_memory_top_k":
		return c.SessionMemoryTopK, nil
	default:
		return nil, fmt.Errorf("config: unknown key %q", key)
	}
}

// SetField assigns key from its string representation. It validates ranges,
// enum membership and numeric syntax before touching the receiver.
func (c *Config) SetField(key, value string) error {
	f, ok := FieldByKey(key)
	if !ok {
		return fmt.Errorf("config: unknown key %q", key)
	}
	var err error
	if key == "profile" {
		// Accept the v0.4.0 names so existing scripts keep working. The
		// catalog still lists only the three current tiers in the TUI.
		value = canonicalProfile(value)
	}
	switch f.Kind {
	case FieldString, FieldEnum:
		if f.Kind == FieldEnum {
			valid := false
			for _, opt := range f.Options {
				if value == opt {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("config: %s must be one of %s, got %q", key, strings.Join(f.Options, ", "), value)
			}
		}
		err = c.setString(key, value)
	case FieldBool:
		var v bool
		v, err = parseBool(value)
		if err == nil {
			err = c.setBool(key, v)
		}
	case FieldInt:
		var n int
		n, err = strconv.Atoi(strings.TrimSpace(value))
		if err == nil && (float64(n) < f.Min || float64(n) > f.Max) {
			return fmt.Errorf("config: %s must be %g..%g, got %d", key, f.Min, f.Max, n)
		}
		if err == nil {
			err = c.setInt(key, n)
		}
	case FieldFloat:
		var v float64
		v, err = strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err == nil && (v < f.Min || v > f.Max) {
			return fmt.Errorf("config: %s must be %g..%g, got %g", key, f.Min, f.Max, v)
		}
		if err == nil {
			err = c.setFloat(key, v)
		}
	default:
		return fmt.Errorf("config: unsupported field kind for %q", key)
	}
	if err != nil {
		return err
	}
	c.ApplyProfile()
	return nil
}

// ValueString renders a field for display. Secret values are masked.
func (c *Config) ValueString(key string) string {
	v, err := c.GetField(key)
	if err != nil {
		return ""
	}
	if f, ok := FieldByKey(key); ok && f.Secret {
		s, _ := v.(string)
		if s == "" {
			return "<empty>"
		}
		if len(s) <= 4 {
			return "****"
		}
		return "****" + s[len(s)-4:]
	}
	switch x := v.(type) {
	case string:
		if x == "" {
			return "<empty>"
		}
		return x
	case int:
		return strconv.Itoa(x)
	case bool:
		if x {
			return "on"
		}
		return "off"
	case float64:
		return strconv.FormatFloat(x, 'f', 3, 64)
	default:
		return fmt.Sprint(v)
	}
}

// EffectiveEmbedModel is the neural model reference the configuration
// resolves to. A managed profile keeps embed_model empty so an index built
// by an older version stays compatible (decision A6); the engine resolves
// that empty value to the built-in rembed model.
func (c *Config) EffectiveEmbedModel() string {
	if strings.TrimSpace(c.EmbedModel) != "" {
		return c.EmbedModel
	}
	if c.Embedder == ProviderRembed || EffectiveProfile(c) == ProfilePro {
		return embed.DefaultRembedRef
	}
	return ""
}

// DisplayString renders a field for display. It resolves a managed profile's
// built-in embed model so the screen shows the model the engine loads.
// ValueString stays raw for the inline editor and for field comparisons.
func (c *Config) DisplayString(key string) string {
	if key == "embed_model" {
		if ref := c.EffectiveEmbedModel(); ref != "" {
			return ref
		}
	}
	return c.ValueString(key)
}

func parseBool(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return true, nil
	case "0", "false", "off", "no":
		return false, nil
	default:
		return false, fmt.Errorf("expects on/off, got %q", s)
	}
}

func (c *Config) setString(key, value string) error {
	switch key {
	case "api_key":
		c.APIKey = value
	case "base_url":
		c.BaseURL = value
	case "model":
		c.Model = value
	case "chat_provider":
		c.ChatProvider = value
	case "embedder":
		c.Embedder = value
	case "embed_model":
		c.EmbedModel = value
	case "embed_base_url":
		c.EmbedBaseURL = value
	case "embed_api_key":
		c.EmbedAPIKey = value
	case "embed_prefix_query":
		c.EmbedPrefixQuery = value
	case "embed_prefix_document":
		c.EmbedPrefixDocument = value
	case "embed_dialect":
		c.EmbedDialect = value
	case "rerank_dialect":
		c.RerankDialect = value
	case "agent":
		c.Agent = value
	case "profile":
		c.Profile = value
		c.ApplyProfile()
	case "index_file":
		c.IndexFileName = value
	case "retrieval_method":
		c.RetrievalMethod = value
	case "rerank_type":
		c.RerankType = value
	case "rerank_base_url":
		c.RerankBaseURL = value
	case "rerank_model":
		c.RerankModel = value
	case "rerank_model_path":
		c.RerankModelPath = value
	case "rerank_api_key":
		c.RerankAPIKey = value
	case "query_transform":
		c.QueryTransform = value
	case "kb_language":
		c.KBLanguage = value
	case "query_translation":
		c.QueryTranslation = value
	case "chunk_strategy":
		c.ChunkStrategy = value
	case "intent_mode":
		c.IntentMode = value
	case "intent_provider":
		c.IntentProvider = value
	case "intent_api_key":
		c.IntentAPIKey = value
	case "intent_base_url":
		c.IntentBaseURL = value
	case "intent_model":
		c.IntentModel = value
	case "language":
		c.Language = value
	default:
		return fmt.Errorf("config: %q is not a string field", key)
	}
	return nil
}

func (c *Config) setBool(key string, value bool) error {
	switch key {
	case "exclude_hidden":
		c.ExcludeHidden = value
	case "rerank_enabled":
		c.RerankEnabled = value
	case "condense_enabled":
		c.CondenseEnabled = value
	case "session_enabled":
		c.SessionEnabled = value
	case "facts_enabled":
		c.FactsEnabled = value
	default:
		return fmt.Errorf("config: %q is not a boolean field", key)
	}
	return nil
}

func (c *Config) setInt(key string, value int) error {
	switch key {
	case "timeout_seconds":
		c.TimeoutSeconds = value
	case "max_iterations":
		c.MaxIterations = value
	case "chunk_size":
		c.ChunkSize = value
	case "chunk_overlap":
		c.ChunkOverlap = value
	case "section_size":
		c.SectionSize = value
	case "top_k":
		c.TopK = value
	case "candidate_k":
		c.CandidateK = value
	case "bm25_top_k":
		c.BM25TopK = value
	case "rrf_k":
		c.RRFK = value
	case "context_expand":
		c.ContextExpand = value
	case "context_char_budget":
		c.ContextCharBudget = value
	case "context_max_chunk_chars":
		c.ContextMaxChunkChars = value
	case "rerank_top_n":
		c.RerankTopN = value
	case "embed_dim":
		c.EmbedDim = value
	case "rerank_timeout_seconds":
		c.RerankTimeoutSeconds = value
	case "multi_query_count":
		c.MultiQueryCount = value
	case "facts_max_per_category":
		c.FactsMaxPerCategory = value
	case "facts_recent_context_turns":
		c.FactsRecentContextTurns = value
	case "compact_after_turns":
		c.CompactAfterTurns = value
	case "session_memory_top_k":
		c.SessionMemoryTopK = value
	default:
		return fmt.Errorf("config: %q is not an integer field", key)
	}
	return nil
}

func (c *Config) setFloat(key string, value float64) error {
	switch key {
	case "hybrid_vector_weight":
		c.HybridVectorWeight = value
	case "bm25_k1":
		c.BM25K1 = value
	case "bm25_b":
		c.BM25B = value
	case "min_score":
		c.MinScore = value
	case "facts_similarity_threshold":
		c.FactsSimilarityThreshold = value
	default:
		return fmt.Errorf("config: %q is not a numeric field", key)
	}
	return nil
}
