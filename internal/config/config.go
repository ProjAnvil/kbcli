// Package config owns kbcli user settings persisted under ~/.kbcli.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/ingest"
	"github.com/ProjAnvil/kbcli/internal/intent"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"gopkg.in/yaml.v3"
)

const (
	// DirName is the settings directory inside the user home directory.
	DirName = ".kbcli"
	// FileName is the settings file name for the global configuration.
	FileName = "config.yaml"
	// WorkspaceFileName stores the workspace-to-settings relation.
	WorkspaceFileName = "settings.json"
	// SessionsDirName is the directory holding per-workspace session memory.
	SessionsDirName = "sessions"

	LangEn = "en"
	LangZh = "zh"

	// DefaultIndexFileName is the vector file created in an indexed directory.
	// It must stay equal to index.DefaultFileName.
	DefaultIndexFileName = ".kbvec"

	ProviderLocal  = "local"
	ProviderRembed = "rembed"
	ProviderRemote = "remote"
	AgentReact     = "react"
	AgentDeep      = "deep"
	AgentWoca      = "woca"

	// Remote embedding wire shapes. The engine reads the dialect only when
	// the configured embedder is remote.
	EmbedDialectOpenAI = "openai"
	EmbedDialectCohere = "cohere"
	EmbedDialectTEI    = "tei"

	// Remote rerank wire shapes, shared with the engine retrieval package.
	RerankDialectCohereV1 = retrieval.RerankDialectCohereV1
	RerankDialectCohereV2 = retrieval.RerankDialectCohereV2
	RerankDialectTEI      = retrieval.RerankDialectTEI
	RerankDialectInfinity = retrieval.RerankDialectInfinity

	ChatProviderOpenAI    = "openai"
	ChatProviderAnthropic = "anthropic"

	// IntentProviderInherit reuses the global chat provider, model and key.
	IntentProviderInherit = "inherit"

	// The intent modes are defined in internal/intent, which must not depend
	// on this package. These names stay so the rest of kbcli keeps reading
	// them from here.
	IntentOff      = intent.ModeOff
	IntentBinary   = intent.ModeBinary
	IntentAdaptive = intent.ModeAdaptive

	DefaultOpenAIBaseURL    = "https://api.openai.com/v1"
	DefaultAnthropicBaseURL = "https://api.anthropic.com/v1"

	// The retrieval vocabularies are defined in internal/retrieval, which must
	// not depend on this package (see RetrievalSettings). These names stay so
	// the rest of kbcli keeps reading them from here.
	RetrievalVector = retrieval.RetrievalVector
	RetrievalBM25   = retrieval.RetrievalBM25
	RetrievalHybrid = retrieval.RetrievalHybrid

	RerankCrossEncoder = retrieval.RerankCrossEncoder
	RerankLLM          = retrieval.RerankLLM
	RerankAikit        = retrieval.RerankAikit
	RerankLocalMaxSim  = retrieval.RerankLocalMaxSim

	// DefaultRerankModel is the built-in cross-encoder model name used by the
	// local aikit reranker when no model is configured.
	DefaultRerankModel = retrieval.DefaultRerankModel

	TransformNone          = retrieval.TransformNone
	TransformHyDE          = retrieval.TransformHyDE
	TransformMultiQuery    = retrieval.TransformMultiQuery
	TransformDecomposition = retrieval.TransformDecomposition
	TransformStepBack      = retrieval.TransformStepBack

	KBLanguageAuto = retrieval.KBLanguageAuto
	KBLanguageEn   = retrieval.KBLanguageEn
	KBLanguageZh   = retrieval.KBLanguageZh

	QueryTranslationAuto = retrieval.QueryTranslationAuto
	QueryTranslationOn   = retrieval.QueryTranslationOn
	QueryTranslationOff  = retrieval.QueryTranslationOff

	// ChunkStrategyAuto selects a structure-aware chunker per file extension.
	// ChunkStrategyFixed forces the legacy single-size splitter for every
	// format, reproducing pre-v0.3.0 behaviour.
	ChunkStrategyAuto  = "auto"
	ChunkStrategyFixed = "fixed"

	// ChunkerVersion is the SPLITTER_VERSION equivalent for the per-extension
	// chunker registry. It is defined in internal/index, whose build signature
	// seals it into the vector file, and re-exported by internal/ingest. The
	// name stays so the rest of kbcli keeps reading it from here.
	ChunkerVersion = ingest.ChunkerVersion

	// Retrieval profiles are product tiers: supported combinations of
	// embedder, query translation and reranker. Tier names describe what a
	// user gets, not which library implements it.
	ProfileLite   = "lite"
	ProfilePro    = "pro"
	ProfileCustom = "custom"

	// Legacy v0.4.0 profile names. They are accepted on load, from workspace
	// overrides and from `kbcli config set`, then normalized to the tier
	// names, so an existing config.yaml keeps working without an edit.
	profileLegacyLocal        = "local"
	profileLegacyMultilingual = "multilingual"
)

// Config holds every user-tunable knob. Zero values are replaced by defaults
// on load, so a partially written file is always usable.
//
// Fields are grouped by the pipeline stage they affect. Fields marked
// "(index)" change the bytes that get embedded and therefore require a
// rebuild when modified. All other fields only affect query time.
type Config struct {
	// Foundation settings.
	APIKey         string `yaml:"api_key" json:"api_key"`
	BaseURL        string `yaml:"base_url" json:"base_url"`
	Model          string `yaml:"model" json:"model"`
	ChatProvider   string `yaml:"chat_provider" json:"chat_provider"`
	Embedder       string `yaml:"embedder" json:"embedder"`       // (index)
	EmbedModel     string `yaml:"embed_model" json:"embed_model"` // (index)
	Agent          string `yaml:"agent" json:"agent"`
	IndexFileName  string `yaml:"index_file" json:"index_file"`
	TimeoutSeconds int    `yaml:"timeout_seconds" json:"timeout_seconds"`
	MaxIterations  int    `yaml:"max_iterations" json:"max_iterations"`
	// SetupDone records that the first-run API key wizard was completed or
	// deliberately skipped. It keeps kbcli from re-prompting users who run a
	// local endpoint that needs no key. Not exposed in the settings catalog.
	SetupDone bool `yaml:"setup_done" json:"setup_done"`

	// Ingestion settings (index).
	ChunkSize    int `yaml:"chunk_size" json:"chunk_size"`
	ChunkOverlap int `yaml:"chunk_overlap" json:"chunk_overlap"`
	// SectionSize caps one structured section (Markdown heading, CSV row
	// group, HTML heading, PDF page or DOCX section). ChunkSize is now the
	// cap for plain-text sources only.
	SectionSize   int    `yaml:"section_size" json:"section_size"`
	ChunkStrategy string `yaml:"chunk_strategy" json:"chunk_strategy"`
	// ExcludeHidden skips dot-prefixed files and directories during a walk.
	// It changes which bytes are embedded, so it is index-affecting.
	ExcludeHidden bool `yaml:"exclude_hidden" json:"exclude_hidden"`

	// Retrieval settings. Ported from Porto's rag namespace.
	TopK int `yaml:"top_k" json:"top_k"`
	// CandidateK is the broad candidate pool fetched before reranking. It is
	// query-time only: changing it never invalidates an index.
	CandidateK           int     `yaml:"candidate_k" json:"candidate_k"`
	RetrievalMethod      string  `yaml:"retrieval_method" json:"retrieval_method"`
	BM25TopK             int     `yaml:"bm25_top_k" json:"bm25_top_k"`
	HybridVectorWeight   float64 `yaml:"hybrid_vector_weight" json:"hybrid_vector_weight"`
	RRFK                 int     `yaml:"rrf_k" json:"rrf_k"`
	BM25K1               float64 `yaml:"bm25_k1" json:"bm25_k1"`
	BM25B                float64 `yaml:"bm25_b" json:"bm25_b"`
	MinScore             float64 `yaml:"min_score" json:"min_score"`
	ContextExpand        int     `yaml:"context_expand" json:"context_expand"`
	ContextCharBudget    int     `yaml:"context_char_budget" json:"context_char_budget"`
	ContextMaxChunkChars int     `yaml:"context_max_chunk_chars" json:"context_max_chunk_chars"`

	// Retrieval profile selects a supported embedder/reranker combination.
	// lite is the default: no model download and no reranking. pro enables
	// the full neural stack. custom keeps manual control. The other profiles
	// force incompatible switches off and record why in PolicyNotes.
	Profile string `yaml:"profile" json:"profile"`

	// Rerank settings. Ported from Porto's rerankers.py.
	RerankEnabled   bool   `yaml:"rerank_enabled" json:"rerank_enabled"`
	RerankType      string `yaml:"rerank_type" json:"rerank_type"`
	RerankTopN      int    `yaml:"rerank_top_n" json:"rerank_top_n"`
	RerankBaseURL   string `yaml:"rerank_base_url" json:"rerank_base_url"`
	RerankModel     string `yaml:"rerank_model" json:"rerank_model"`
	RerankAPIKey    string `yaml:"rerank_api_key" json:"rerank_api_key"`
	RerankModelPath string `yaml:"rerank_model_path" json:"rerank_model_path"`
	RerankDialect   string `yaml:"rerank_dialect" json:"rerank_dialect"`
	// RerankTimeoutSeconds bounds one remote rerank call. It is independent
	// of TimeoutSeconds, which bounds the whole query.
	RerankTimeoutSeconds int `yaml:"rerank_timeout_seconds" json:"rerank_timeout_seconds"`

	// Remote embedding settings. They are used only when Embedder is remote.
	// The transport values are never written into an index file or reported
	// by the engine.
	EmbedBaseURL        string `yaml:"embed_base_url" json:"embed_base_url"`
	EmbedAPIKey         string `yaml:"embed_api_key" json:"embed_api_key"`
	EmbedDim            int    `yaml:"embed_dim" json:"embed_dim"`
	EmbedPrefixQuery    string `yaml:"embed_prefix_query" json:"embed_prefix_query"`
	EmbedPrefixDocument string `yaml:"embed_prefix_document" json:"embed_prefix_document"`
	EmbedDialect        string `yaml:"embed_dialect" json:"embed_dialect"`

	// Query transform settings. Ported from Porto's query_transform.py.
	KBLanguage       string `yaml:"kb_language" json:"kb_language"`
	QueryTranslation string `yaml:"query_translation" json:"query_translation"`
	QueryTransform   string `yaml:"query_transform" json:"query_transform"`
	MultiQueryCount  int    `yaml:"multi_query_count" json:"multi_query_count"`
	CondenseEnabled  bool   `yaml:"condense_enabled" json:"condense_enabled"`

	// Intent routing settings. Ported from Porto's intent.py and enums.py.
	// Empty intent_api_key, intent_base_url and intent_model inherit the
	// global chat credentials, endpoint and model.
	IntentMode     string `yaml:"intent_mode" json:"intent_mode"`
	IntentProvider string `yaml:"intent_provider" json:"intent_provider"`
	IntentAPIKey   string `yaml:"intent_api_key" json:"intent_api_key"`
	IntentBaseURL  string `yaml:"intent_base_url" json:"intent_base_url"`
	IntentModel    string `yaml:"intent_model" json:"intent_model"`

	// Internationalization and session memory. Ported from Porto's
	// memory/{facts,compaction,session_store}.py and orchestrator.py.
	Language                 string  `yaml:"language" json:"language"`
	SessionEnabled           bool    `yaml:"session_enabled" json:"session_enabled"`
	FactsEnabled             bool    `yaml:"facts_enabled" json:"facts_enabled"`
	FactsMaxPerCategory      int     `yaml:"facts_max_per_category" json:"facts_max_per_category"`
	FactsSimilarityThreshold float64 `yaml:"facts_similarity_threshold" json:"facts_similarity_threshold"`
	FactsRecentContextTurns  int     `yaml:"facts_recent_context_turns" json:"facts_recent_context_turns"`
	CompactAfterTurns        int     `yaml:"compact_after_turns" json:"compact_after_turns"`
	SessionMemoryTopK        int     `yaml:"session_memory_top_k" json:"session_memory_top_k"`

	// PolicyNotes is derived by ApplyProfile. It is not persisted.
	PolicyNotes []PolicyNote `yaml:"-" json:"-"`
}

// PolicyNote records one forced setting change and its reason.
type PolicyNote struct {
	Field  string `json:"field"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Reason string `json:"reason"`
}

// Default returns the out-of-the-box configuration.
//
// ChunkSize keeps LangChain's RecursiveCharacterTextSplitter default of 4000
// runes with 200 overlap, but now applies only to plain-text sources.
// Structured formats use SectionSize (1000) so one chunk never mixes several
// headings or topics. CandidateK widens the pre-rerank pool from TopK to 40.
// Hybrid retrieval is the default: it fuses dense vectors with BM25 before
// reranking so exact identifiers and Chinese terms are not lost. The default
// tier is lite, which needs no model download, so reranking starts disabled.
// kbcli counts Go runes, the Unicode code-point analogue of Python len().
func Default() *Config {
	return &Config{
		ChatProvider:             ChatProviderOpenAI,
		BaseURL:                  DefaultOpenAIBaseURL,
		Model:                    "gpt-4o-mini",
		Embedder:                 ProviderLocal,
		Agent:                    AgentWoca,
		Profile:                  ProfileLite,
		IndexFileName:            DefaultIndexFileName,
		TimeoutSeconds:           120,
		MaxIterations:            50,
		SetupDone:                false,
		ChunkSize:                4000,
		ChunkOverlap:             200,
		SectionSize:              1000,
		ChunkStrategy:            ChunkStrategyAuto,
		TopK:                     6,
		CandidateK:               40,
		RetrievalMethod:          RetrievalHybrid,
		BM25TopK:                 20,
		HybridVectorWeight:       0.5,
		RRFK:                     60,
		BM25K1:                   1.5,
		BM25B:                    0.75,
		MinScore:                 0.0,
		ContextExpand:            0,
		ContextCharBudget:        16000,
		ContextMaxChunkChars:     1600,
		RerankEnabled:            false,
		RerankType:               RerankAikit,
		RerankModel:              DefaultRerankModel,
		RerankTopN:               5,
		RerankDialect:            RerankDialectCohereV1,
		RerankTimeoutSeconds:     15,
		EmbedDialect:             EmbedDialectOpenAI,
		KBLanguage:               KBLanguageAuto,
		QueryTranslation:         QueryTranslationAuto,
		QueryTransform:           TransformNone,
		MultiQueryCount:          4,
		CondenseEnabled:          true,
		IntentMode:               IntentAdaptive,
		IntentProvider:           IntentProviderInherit,
		Language:                 LangEn,
		SessionEnabled:           true,
		FactsEnabled:             true,
		FactsMaxPerCategory:      20,
		FactsSimilarityThreshold: 0.5,
		FactsRecentContextTurns:  6,
		CompactAfterTurns:        20,
		SessionMemoryTopK:        5,
	}
}

// Clone returns an independent copy. Workspace overlays must never mutate the
// global configuration in place.
func (c *Config) Clone() *Config {
	if c == nil {
		return Default()
	}
	out := *c
	out.PolicyNotes = append([]PolicyNote(nil), c.PolicyNotes...)
	return &out
}

// canonicalProfile maps the v0.4.0 profile names to product tier names and
// supplies the default for an unset value. Accepting aliases in one place
// means a config.yaml, a workspace override or a `kbcli config set` call
// written before the rename still resolves to the same behaviour.
func canonicalProfile(name string) string {
	norm := strings.ToLower(strings.TrimSpace(name))
	switch norm {
	case "", profileLegacyLocal:
		return ProfileLite
	case profileLegacyMultilingual:
		return ProfilePro
	default:
		return norm
	}
}

// EffectiveProfile is the profile the product actually runs with. A remote
// embedder cannot keep a managed tier, so such a config reads as custom.
// Legacy names are canonicalized before the remote rule is applied.
func EffectiveProfile(c *Config) string {
	if c == nil {
		return ""
	}
	p := canonicalProfile(c.Profile)
	if c.Embedder == ProviderRemote && p != ProfileCustom {
		return ProfileCustom
	}
	return p
}

// policyReasons is what the TUI shows for a forced change: the sentence of
// each ForcedReason the engine reports, keyed by the reason. A host branches
// on the reason; these words are for a person.
var policyReasons = map[engine.ForcedReason]string{
	engine.ForcedLiteEmbedder:          "lite profile uses the dependency-free hash embedder and downloads nothing",
	engine.ForcedLiteRerankOff:         "lite profile has no model, so neural reranking is unavailable",
	engine.ForcedLiteTranslation:       "lite profile uses query translation for lexical cross-language recall",
	engine.ForcedProEmbedder:           "pro profile needs in-process multilingual embeddings",
	engine.ForcedProRerankType:         "pro profile reranks with the same tokenizer-level model",
	engine.ForcedProRerankOn:           "pro profile keeps local token-level reranking",
	engine.ForcedProTranslation:        "pro profile translates queries for the lexical lane",
	engine.ForcedProRetrievalMethod:    "pro profile needs dense recall plus literal BM25",
	engine.ForcedProCandidateK:         "token-level reranking needs a wider candidate pool",
	engine.ForcedProBM25TopK:           "pro profile needs a wider lexical pool",
	engine.ForcedCustomEnglishReranker: "custom profile keeps this combination; the bundled reranker is English-only",
}

// forcedFields are the settings each profile's rules force, named as a note's
// Field is: what ApplyProfile stores for that profile, whether or not a change
// was noted for it (ruling P88, refined). Lite forces three, pro seven and
// custom none; a profile that is none of the three is absent, and forces
// nothing. TestForcedFieldsMatchTheEngine keeps the lists the engine's.
var forcedFields = map[string][]string{
	ProfileLite: {"embedder", "rerank_enabled", "query_translation"},
	ProfilePro:  {"embedder", "rerank_type", "rerank_enabled", "query_translation", "retrieval_method", "candidate_k", "bm25_top_k"},
}

// ApplyProfile enforces the selected retrieval profile. It records every
// forced change so the TUI can show why a switch was disabled. It is
// idempotent: a second call forces nothing more.
//
// The rules are the engine's (engine.ApplyProfileOptions). This package adds
// the sentence the TUI shows for each forced change, and stores what the
// profile made of the fields its rules force, whether or not a change was
// noted for them (ruling P88): under lite embedder, rerank_enabled and
// query_translation; under pro those and rerank_type, retrieval_method,
// candidate_k and bm25_top_k; under custom nothing. One of them left empty or
// zero, which the engine reads as its default, therefore holds that default
// afterwards, or what the profile forces. A field no rule of the active
// profile forces is left exactly as it is, empty or not, as ApplyProfile always
// left it; no other setting moves.
func (c *Config) ApplyProfile() []PolicyNote {
	c.PolicyNotes = nil
	c.Profile = canonicalProfile(c.Profile)
	index, query, notes := engine.ApplyProfileOptions(c.profileIndexOptions(), c.profileQueryOptions())
	for _, note := range notes {
		c.PolicyNotes = append(c.PolicyNotes, PolicyNote{
			Field:  note.Field,
			Old:    note.Old,
			New:    note.New,
			Reason: policyReasons[note.Reason],
		})
	}
	c.writeRuled(index.Profile, index, query)
	c.clearRemoteTransport()
	return c.PolicyNotes
}

// remoteTransportFields are settings used only by a remote embedder or a
// remote rerank endpoint. Managed profiles clear them; the settings screen
// and the CLI refuse edits to them under lite or pro.
var remoteTransportFields = map[string]bool{
	"embed_base_url":         true,
	"embed_api_key":          true,
	"embed_model":            true,
	"embed_dim":              true,
	"embed_prefix_query":     true,
	"embed_prefix_document":  true,
	"embed_dialect":          true,
	"rerank_base_url":        true,
	"rerank_api_key":         true,
	"rerank_dialect":         true,
	"rerank_timeout_seconds": true,
}

// RemoteTransportField reports whether key names one of the settings a
// managed profile clears.
func RemoteTransportField(key string) bool {
	return remoteTransportFields[key]
}

// UnavailableField reports a setting the current effective profile clears.
// An edit to such a field would be lost on the next normalize.
func UnavailableField(c *Config, key string) bool {
	if !RemoteTransportField(key) {
		return false
	}
	p := EffectiveProfile(c)
	return p == ProfileLite || p == ProfilePro
}

// clearRemoteTransport drops remote-only settings when a managed tier takes
// over. lite and pro force a built-in embedder and a built-in reranker, so an
// endpoint, a key or a remote model attribute has no consumer. Leaving them
// in place shows stale custom values and keeps a secret in a config the user
// believes is managed. Fields Validate checks unconditionally go back to
// their defaults, not to zero.
func (c *Config) clearRemoteTransport() {
	switch c.Profile {
	case ProfileLite, ProfilePro:
	default:
		return
	}
	c.EmbedBaseURL = ""
	c.EmbedAPIKey = ""
	c.EmbedModel = ""
	c.EmbedDim = 0
	c.EmbedPrefixQuery = ""
	c.EmbedPrefixDocument = ""
	c.EmbedDialect = EmbedDialectOpenAI
	c.RerankBaseURL = ""
	c.RerankAPIKey = ""
	c.RerankDialect = RerankDialectCohereV1
	c.RerankTimeoutSeconds = 15
}

// profileIndexOptions and profileQueryOptions are the config in the engine's
// form, as far as the profile's rules read it: the profile and the embedder,
// and the six query-time settings a profile can force. They are all that goes
// to the engine, and of them only what the active profile forces is written
// back (writeRuled): no other setting of the config moves when a profile is
// applied.
func (c *Config) profileIndexOptions() engine.IndexOptions {
	return engine.IndexOptions{
		Profile:  engine.Profile(c.Profile),
		Embedder: c.Embedder,
	}
}

func (c *Config) profileQueryOptions() engine.QueryOptions {
	return engine.QueryOptions{
		RerankEnabled:    c.RerankEnabled,
		RerankType:       c.RerankType,
		QueryTranslation: c.QueryTranslation,
		RetrievalMethod:  c.RetrievalMethod,
		CandidateK:       c.CandidateK,
		BM25TopK:         c.BM25TopK,
	}
}

// writeRuled stores what the profile made of the fields its own rules force
// (forcedFields), whether or not a change was noted for one of them (ruling
// P88), and of no other: under lite three, under pro seven, under custom none.
// A field the active profile does not force is left as it is.
func (c *Config) writeRuled(profile engine.Profile, index engine.IndexOptions, query engine.QueryOptions) {
	for _, field := range forcedFields[string(profile)] {
		switch field {
		case "embedder":
			c.Embedder = profileEmbedder(index)
		case "rerank_enabled":
			c.RerankEnabled = query.RerankEnabled
		case "rerank_type":
			c.RerankType = query.RerankType
		case "query_translation":
			c.QueryTranslation = query.QueryTranslation
		case "retrieval_method":
			c.RetrievalMethod = query.RetrievalMethod
		case "candidate_k":
			c.CandidateK = query.CandidateK
		case "bm25_top_k":
			c.BM25TopK = query.BM25TopK
		}
	}
}

// profileEmbedder is the embedder the profile builds with: what
// ApplyProfileOptions made of one the host named and, for one left empty, the
// profile's own. The engine forces the embedder a profile requires over one
// that is named, but leaves one the host left empty as it is, reading it as
// the profile's own, which it states nowhere. So an empty one is asked for
// again with the setting's default in its place, the hash embedder: what the
// profile makes of that is its own embedder, local under lite and custom and
// rembed under pro. The notes are not taken from that second ask, so they stay
// the engine's for the configuration as it was (ruling P72).
func profileEmbedder(index engine.IndexOptions) string {
	if index.Embedder != "" {
		return index.Embedder
	}
	own, _, _ := engine.ApplyProfileOptions(
		engine.IndexOptions{Profile: index.Profile, Embedder: ProviderLocal}, engine.QueryOptions{})
	return own.Embedder
}

// signatureInput maps the index-affecting settings onto index.SignatureInput.
// Remote model attributes are absent: the header's embedder domain records
// the provider, model reference, width and domain version, and the engine
// that writes a header has no descriptor to place in the signature.
func (c *Config) signatureInput() index.SignatureInput {
	return index.SignatureInput{
		ChunkSize:     c.ChunkSize,
		ChunkOverlap:  c.ChunkOverlap,
		SectionSize:   c.SectionSize,
		ChunkStrategy: c.ChunkStrategy,
		ExcludeHidden: c.ExcludeHidden,
		Embedder:      c.Embedder,
		EmbedModel:    c.EmbedModel,
	}
}

// IndexSignature is the build signature of the index-affecting settings. It
// is stored in the vector file header so a stale index can be detected on
// load, and so the UI can name the exact fields that drifted. The keys and
// their order are defined by index.Signature.
func (c *Config) IndexSignature() string {
	return index.Signature(c.signatureInput())
}

// IndexSignatureChanges compares a stored signature with the current config
// and returns the field names that drifted. A legacy empty signature reports
// no changes so old index files stay usable.
func IndexSignatureChanges(stored string, current *Config) []string {
	if current == nil {
		return nil
	}
	return index.SignatureChanges(stored, current.signatureInput())
}

// IndexAffectingChanges lists fields whose change invalidates an existing
// vector index. An empty slice means no rebuild is needed.
func IndexAffectingChanges(before, after *Config) []string {
	if before == nil || after == nil {
		return nil
	}
	var out []string
	if before.ChunkSize != after.ChunkSize {
		out = append(out, "chunk_size")
	}
	if before.ChunkOverlap != after.ChunkOverlap {
		out = append(out, "chunk_overlap")
	}
	if before.SectionSize != after.SectionSize {
		out = append(out, "section_size")
	}
	if before.ChunkStrategy != after.ChunkStrategy {
		out = append(out, "chunk_strategy")
	}
	if before.ExcludeHidden != after.ExcludeHidden {
		out = append(out, "exclude_hidden")
	}
	if before.Embedder != after.Embedder {
		out = append(out, "embedder")
	}
	if before.EmbedModel != after.EmbedModel {
		out = append(out, "embed_model")
	}
	// A remote model's width and document prefix change the vectors the index
	// holds. Transport values (URL, key), the dialect (request shape) and the
	// query prefix (query-time only) do not, so they are absent.
	if before.EmbedDim != after.EmbedDim {
		out = append(out, "embed_dim")
	}
	if before.EmbedPrefixDocument != after.EmbedPrefixDocument {
		out = append(out, "embed_prefix_document")
	}
	return out
}

// Dir returns the absolute settings directory path.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("config: resolve home directory: %w", err)
	}
	return filepath.Join(home, DirName), nil
}

// ModelDir returns the managed directory for a local reranker model. The name
// is reduced to its leaf element so a configured value cannot navigate out of
// the settings directory. An empty name yields the model root.
func ModelDir(name string) string {
	dir, _ := Dir()
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." {
		return filepath.Join(dir, "model")
	}
	return filepath.Join(dir, "model", base)
}

// Path returns the absolute settings file path. KBCLI_CONFIG_FILE overrides
// the default location so a headless run can point at an isolated config.
func Path() (string, error) {
	if env := strings.TrimSpace(os.Getenv("KBCLI_CONFIG_FILE")); env != "" {
		return filepath.Abs(env)
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// WorkspacePath returns the absolute path of the workspace relation file.
func WorkspacePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, WorkspaceFileName), nil
}

// SessionsDir returns the directory holding per-workspace session memory.
func SessionsDir() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, SessionsDirName), nil
}

// Load reads settings from disk. A missing file yields defaults without
// creating anything; callers decide when to persist.
func Load() (*Config, error) {
	c := Default()
	path, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := c.applyEnvOverrides(); err != nil {
			return nil, err
		}
		c.ApplyProfile()
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	// A config written before the product-tier rename has no profile key.
	// Pin it to custom and restore the pre-profile field defaults BEFORE
	// unmarshalling so an existing installation never changes behaviour just
	// because the default tier for fresh installs is now lite.
	var probe struct {
		Profile *string `yaml:"profile"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if probe.Profile == nil {
		c.Profile = ProfileCustom
		c.RerankEnabled = true
		c.RerankType = RerankAikit
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	c.applyDefaults()
	if err := c.applyEnvOverrides(); err != nil {
		return nil, err
	}
	c.ApplyProfile()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Save writes settings with owner-only permissions because the file holds an
// API key.
func (c *Config) Save() error {
	c.applyDefaults()
	// Persist the canonical tier name so a v0.4.0 alias is migrated on the
	// first save. Policy enforcement stays with the callers (SetField, Load,
	// Normalize); Save must not rewrite unrelated fields mid-edit.
	c.Profile = canonicalProfile(c.Profile)
	if err := c.Validate(); err != nil {
		return err
	}
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create %s: %w", dir, err)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("config: encode settings: %w", err)
	}
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("config: write %s: %w", path, err)
	}
	return nil
}

// Validate rejects unsupported selectors and nonsensical numeric bounds.
// Zero values of the new numeric knobs are legal; Default supplies the normal
// values when a field is absent from disk.
func (c *Config) Validate() error {
	switch c.ChatProvider {
	case ChatProviderOpenAI, ChatProviderAnthropic:
	default:
		return fmt.Errorf("config: unsupported chat_provider %q (want %q or %q)", c.ChatProvider, ChatProviderOpenAI, ChatProviderAnthropic)
	}
	switch c.Embedder {
	case ProviderLocal, ProviderRembed, ProviderRemote:
	default:
		return fmt.Errorf("config: unsupported embedder %q (want %q, %q or %q)", c.Embedder, ProviderLocal, ProviderRembed, ProviderRemote)
	}
	if c.Embedder == ProviderRemote {
		if strings.TrimSpace(c.EmbedBaseURL) == "" {
			return fmt.Errorf("config: embed_base_url is required for the remote embedder")
		}
		if c.EmbedDim < 1 || c.EmbedDim > 8192 {
			return fmt.Errorf("config: embed_dim must be 1..8192 for the remote embedder, got %d", c.EmbedDim)
		}
		switch c.EmbedDialect {
		case EmbedDialectOpenAI, EmbedDialectCohere, EmbedDialectTEI:
		default:
			return fmt.Errorf("config: unsupported embed_dialect %q", c.EmbedDialect)
		}
		if strings.TrimSpace(c.EmbedModel) == "" {
			return fmt.Errorf("config: embed_model is required for the remote embedder")
		}
		// A remote model has no token-level hidden states. The engine refuses
		// the same combination at search time; refuse it here too, so the CLI
		// and the TUI never save a setting that cannot run.
		if c.RerankType == RerankLocalMaxSim {
			return fmt.Errorf("config: local_maxsim is unavailable for a remote embedder")
		}
	}
	switch c.RerankDialect {
	case RerankDialectCohereV1, RerankDialectCohereV2, RerankDialectTEI, RerankDialectInfinity:
	default:
		return fmt.Errorf("config: unsupported rerank_dialect %q", c.RerankDialect)
	}
	if c.RerankTimeoutSeconds < 1 || c.RerankTimeoutSeconds > 600 {
		return fmt.Errorf("config: rerank_timeout_seconds must be 1..600, got %d", c.RerankTimeoutSeconds)
	}
	switch c.Agent {
	case AgentReact, AgentDeep, AgentWoca:
	default:
		return fmt.Errorf("config: unsupported agent %q (want %q, %q or %q)", c.Agent, AgentReact, AgentDeep, AgentWoca)
	}
	switch c.RetrievalMethod {
	case RetrievalVector, RetrievalBM25, RetrievalHybrid:
	default:
		return fmt.Errorf("config: unsupported retrieval_method %q (want vector, bm25 or hybrid)", c.RetrievalMethod)
	}
	switch canonicalProfile(c.Profile) {
	case ProfileLite, ProfilePro, ProfileCustom:
	default:
		return fmt.Errorf("config: unsupported profile %q (want lite, pro or custom)", c.Profile)
	}
	switch c.RerankType {
	case RerankCrossEncoder, RerankLLM, RerankAikit, RerankLocalMaxSim:
	default:
		return fmt.Errorf("config: unsupported rerank_type %q (want cross_encoder, llm, aikit or local_maxsim)", c.RerankType)
	}
	switch c.KBLanguage {
	case KBLanguageAuto, KBLanguageEn, KBLanguageZh:
	default:
		return fmt.Errorf("config: unsupported kb_language %q (want auto, en or zh)", c.KBLanguage)
	}
	switch c.QueryTranslation {
	case QueryTranslationAuto, QueryTranslationOn, QueryTranslationOff:
	default:
		return fmt.Errorf("config: unsupported query_translation %q (want auto, on or off)", c.QueryTranslation)
	}
	switch c.QueryTransform {
	case TransformNone, TransformHyDE, TransformMultiQuery, TransformDecomposition, TransformStepBack:
	default:
		return fmt.Errorf("config: unsupported query_transform %q", c.QueryTransform)
	}
	switch c.ChunkStrategy {
	case ChunkStrategyAuto, ChunkStrategyFixed:
	default:
		return fmt.Errorf("config: unsupported chunk_strategy %q (want %q or %q)", c.ChunkStrategy, ChunkStrategyAuto, ChunkStrategyFixed)
	}
	switch c.IntentMode {
	case IntentOff, IntentBinary, IntentAdaptive:
	default:
		return fmt.Errorf("config: unsupported intent_mode %q (want off, binary or adaptive)", c.IntentMode)
	}
	switch c.IntentProvider {
	case IntentProviderInherit, ChatProviderOpenAI, ChatProviderAnthropic:
	default:
		return fmt.Errorf("config: unsupported intent_provider %q (want inherit, openai or anthropic)", c.IntentProvider)
	}
	switch c.Language {
	case LangEn, LangZh:
	default:
		return fmt.Errorf("config: unsupported language %q (want %q or %q)", c.Language, LangEn, LangZh)
	}
	if c.FactsMaxPerCategory < 1 || c.FactsMaxPerCategory > 100 {
		return fmt.Errorf("config: facts_max_per_category must be 1..100, got %d", c.FactsMaxPerCategory)
	}
	if c.FactsSimilarityThreshold < 0 || c.FactsSimilarityThreshold > 1 {
		return fmt.Errorf("config: facts_similarity_threshold must be 0..1, got %g", c.FactsSimilarityThreshold)
	}
	if c.FactsRecentContextTurns < 1 || c.FactsRecentContextTurns > 20 {
		return fmt.Errorf("config: facts_recent_context_turns must be 1..20, got %d", c.FactsRecentContextTurns)
	}
	if c.CompactAfterTurns < 1 || c.CompactAfterTurns > 1000 {
		return fmt.Errorf("config: compact_after_turns must be 1..1000, got %d", c.CompactAfterTurns)
	}
	if c.SessionMemoryTopK < 0 || c.SessionMemoryTopK > 50 {
		return fmt.Errorf("config: session_memory_top_k must be 0..50, got %d", c.SessionMemoryTopK)
	}
	if c.TopK <= 0 || c.TopK > 50 {
		return fmt.Errorf("config: top_k must be 1..50, got %d", c.TopK)
	}
	if c.ChunkSize <= 0 {
		return fmt.Errorf("config: chunk_size must be > 0, got %d", c.ChunkSize)
	}
	if c.ChunkOverlap < 0 || c.ChunkOverlap >= c.ChunkSize {
		return fmt.Errorf("config: chunk_overlap must be 0..chunk_size-1, got %d", c.ChunkOverlap)
	}
	if c.SectionSize <= 0 || c.SectionSize > 8000 {
		return fmt.Errorf("config: section_size must be 1..8000, got %d", c.SectionSize)
	}
	if c.CandidateK < 1 || c.CandidateK > 200 {
		return fmt.Errorf("config: candidate_k must be 1..200, got %d", c.CandidateK)
	}
	if c.MaxIterations <= 0 {
		return fmt.Errorf("config: max_iterations must be > 0, got %d", c.MaxIterations)
	}
	if c.TimeoutSeconds <= 0 {
		return fmt.Errorf("config: timeout_seconds must be > 0, got %d", c.TimeoutSeconds)
	}
	if c.BM25TopK < 1 || c.BM25TopK > 200 {
		return fmt.Errorf("config: bm25_top_k must be 1..200, got %d", c.BM25TopK)
	}
	if c.HybridVectorWeight < 0 || c.HybridVectorWeight > 1 {
		return fmt.Errorf("config: hybrid_vector_weight must be 0..1, got %g", c.HybridVectorWeight)
	}
	if c.RRFK < 1 {
		return fmt.Errorf("config: rrf_k must be >= 1, got %d", c.RRFK)
	}
	if c.BM25K1 < 0 || c.BM25K1 > 10 {
		return fmt.Errorf("config: bm25_k1 must be 0..10, got %g", c.BM25K1)
	}
	if c.BM25B < 0 || c.BM25B > 1 {
		return fmt.Errorf("config: bm25_b must be 0..1, got %g", c.BM25B)
	}
	if c.MinScore < 0 || c.MinScore > 1 {
		return fmt.Errorf("config: min_score must be 0..1, got %g", c.MinScore)
	}
	if c.ContextExpand < 0 || c.ContextExpand > 10 {
		return fmt.Errorf("config: context_expand must be 0..10, got %d", c.ContextExpand)
	}
	if c.ContextCharBudget < 1000 {
		return fmt.Errorf("config: context_char_budget must be >= 1000, got %d", c.ContextCharBudget)
	}
	if c.ContextMaxChunkChars < 1 {
		return fmt.Errorf("config: context_max_chunk_chars must be >= 1, got %d", c.ContextMaxChunkChars)
	}
	if c.RerankTopN < 1 || c.RerankTopN > 50 {
		return fmt.Errorf("config: rerank_top_n must be 1..50, got %d", c.RerankTopN)
	}
	if c.MultiQueryCount < 2 || c.MultiQueryCount > 8 {
		return fmt.Errorf("config: multi_query_count must be 2..8, got %d", c.MultiQueryCount)
	}
	return nil
}

// Normalize fills zero-value optimization knobs from Default without
// overwriting deliberate zero values of the float knobs, which are legal.
func (c *Config) Normalize() {
	d := Default()
	if c.BM25TopK <= 0 {
		c.BM25TopK = d.BM25TopK
	}
	if c.RRFK <= 0 {
		c.RRFK = d.RRFK
	}
	if c.ContextCharBudget <= 0 {
		c.ContextCharBudget = d.ContextCharBudget
	}
	if c.ContextMaxChunkChars <= 0 {
		c.ContextMaxChunkChars = d.ContextMaxChunkChars
	}
	if c.RerankTopN <= 0 {
		c.RerankTopN = d.RerankTopN
	}
	if c.SectionSize <= 0 {
		c.SectionSize = d.SectionSize
	}
	if c.CandidateK <= 0 {
		c.CandidateK = d.CandidateK
	}
	if c.ChunkStrategy == "" {
		c.ChunkStrategy = d.ChunkStrategy
	}
	if c.MultiQueryCount <= 0 {
		c.MultiQueryCount = d.MultiQueryCount
	}
	if c.FactsMaxPerCategory <= 0 {
		c.FactsMaxPerCategory = d.FactsMaxPerCategory
	}
	if c.FactsRecentContextTurns <= 0 {
		c.FactsRecentContextTurns = d.FactsRecentContextTurns
	}
	if c.CompactAfterTurns <= 0 {
		c.CompactAfterTurns = d.CompactAfterTurns
	}
	if c.Language == "" {
		c.Language = d.Language
	}
	if c.ChatProvider == "" {
		c.ChatProvider = d.ChatProvider
	}
	if c.RetrievalMethod == "" {
		c.RetrievalMethod = d.RetrievalMethod
	}
	if c.RerankType == "" {
		c.RerankType = d.RerankType
	}
	if c.RerankModel == "" {
		c.RerankModel = d.RerankModel
	}
	if c.QueryTransform == "" {
		c.QueryTransform = d.QueryTransform
	}
	if c.KBLanguage == "" {
		c.KBLanguage = d.KBLanguage
	}
	if c.QueryTranslation == "" {
		c.QueryTranslation = d.QueryTranslation
	}
	if c.IntentMode == "" {
		c.IntentMode = d.IntentMode
	}
	if c.IntentProvider == "" {
		c.IntentProvider = d.IntentProvider
	}
	if c.Profile == "" {
		c.Profile = d.Profile
	}
	c.applyDefaults()
	c.ApplyProfile()
}

func (c *Config) applyDefaults() {
	d := Default()
	if c.BaseURL == "" {
		c.BaseURL = d.BaseURL
	}
	if c.Model == "" {
		c.Model = d.Model
	}
	if c.RerankModel == "" {
		c.RerankModel = d.RerankModel
	}
	if c.ChatProvider == "" {
		c.ChatProvider = d.ChatProvider
	}
	if c.Embedder == "" {
		c.Embedder = d.Embedder
	}
	if c.Agent == "" {
		c.Agent = d.Agent
	}
	if c.IndexFileName == "" {
		c.IndexFileName = d.IndexFileName
	}
	if c.TopK <= 0 {
		c.TopK = d.TopK
	}
	if c.ChunkSize <= 0 {
		c.ChunkSize = d.ChunkSize
	}
	if c.ChunkOverlap < 0 {
		c.ChunkOverlap = d.ChunkOverlap
	}
	if c.SectionSize <= 0 {
		c.SectionSize = d.SectionSize
	}
	if c.CandidateK <= 0 {
		c.CandidateK = d.CandidateK
	}
	if c.ChunkStrategy == "" {
		c.ChunkStrategy = d.ChunkStrategy
	}
	if c.MaxIterations <= 0 {
		c.MaxIterations = d.MaxIterations
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = d.TimeoutSeconds
	}
	if c.KBLanguage == "" {
		c.KBLanguage = d.KBLanguage
	}
	if c.QueryTranslation == "" {
		c.QueryTranslation = d.QueryTranslation
	}
	if c.Language == "" {
		c.Language = d.Language
	}
	if c.FactsMaxPerCategory <= 0 {
		c.FactsMaxPerCategory = d.FactsMaxPerCategory
	}
	if c.FactsRecentContextTurns <= 0 {
		c.FactsRecentContextTurns = d.FactsRecentContextTurns
	}
	if c.CompactAfterTurns <= 0 {
		c.CompactAfterTurns = d.CompactAfterTurns
	}
	if c.IntentMode == "" {
		c.IntentMode = d.IntentMode
	}
	if c.IntentProvider == "" {
		c.IntentProvider = d.IntentProvider
	}
	if c.RerankDialect == "" {
		c.RerankDialect = d.RerankDialect
	}
	if c.RerankTimeoutSeconds <= 0 {
		c.RerankTimeoutSeconds = d.RerankTimeoutSeconds
	}
	if c.EmbedDialect == "" {
		c.EmbedDialect = d.EmbedDialect
	}
	if c.Profile == "" {
		c.Profile = d.Profile
	}
}
