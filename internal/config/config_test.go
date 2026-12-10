package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func TestLoadReturnsDefaultsWhenMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Embedder != ProviderLocal || cfg.Agent != AgentWoca {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.TopK != 6 || cfg.ChunkSize != 4000 || cfg.ChunkOverlap != 200 {
		t.Fatalf("numeric defaults = %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(mustDir(t), FileName)); !os.IsNotExist(err) {
		t.Fatal("Load must not create a settings file")
	}
}

func TestChunkingBaselineDefaults(t *testing.T) {
	d := Default()
	if d.ChunkSize != 4000 {
		t.Fatalf("ChunkSize = %d, want 4000", d.ChunkSize)
	}
	if d.ChunkOverlap != 200 {
		t.Fatalf("ChunkOverlap = %d, want 200", d.ChunkOverlap)
	}
	keys := IndexAffectingKeys()
	for _, want := range []string{"chunk_size", "chunk_overlap"} {
		found := false
		for _, k := range keys {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%q must be index affecting, got %v", want, keys)
		}
	}
}

func TestChunkingLangChainDefaults(t *testing.T) {
	d := Default()
	if d.ChunkSize != 4000 {
		t.Fatalf("ChunkSize = %d, want 4000", d.ChunkSize)
	}
	if d.ChunkOverlap != 200 {
		t.Fatalf("ChunkOverlap = %d, want 200", d.ChunkOverlap)
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	keys := IndexAffectingKeys()
	for _, want := range []string{"chunk_size", "chunk_overlap"} {
		found := false
		for _, k := range keys {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%q must be index affecting, got %v", want, keys)
		}
	}
}

func TestPerExtensionChunkingDefaults(t *testing.T) {
	d := Default()
	if d.ChunkSize != 4000 || d.ChunkOverlap != 200 {
		t.Fatalf("plain-text defaults = %d/%d, want 4000/200", d.ChunkSize, d.ChunkOverlap)
	}
	if d.SectionSize != 1000 {
		t.Fatalf("SectionSize = %d, want 1000", d.SectionSize)
	}
	if d.ChunkStrategy != ChunkStrategyAuto {
		t.Fatalf("ChunkStrategy = %q, want %q", d.ChunkStrategy, ChunkStrategyAuto)
	}
	if d.CandidateK != 40 {
		t.Fatalf("CandidateK = %d, want 40", d.CandidateK)
	}
	if d.SetupDone {
		t.Fatal("SetupDone must default to false so the first-run wizard appears")
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	keys := IndexAffectingKeys()
	for _, want := range []string{"section_size", "chunk_strategy"} {
		found := false
		for _, k := range keys {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%q must be index affecting, got %v", want, keys)
		}
	}
	for _, mustNotAffect := range []string{"candidate_k", "setup_done"} {
		for _, k := range keys {
			if k == mustNotAffect {
				t.Errorf("%q must not be index affecting", mustNotAffect)
			}
		}
	}
}

func TestChunkerVersionInvalidatesIndex(t *testing.T) {
	before, after := Default(), Default()
	after.SectionSize = 700
	if got := IndexAffectingChanges(before, after); len(got) != 1 || got[0] != "section_size" {
		t.Fatalf("section_size drift = %v, want [section_size]", got)
	}
	after = Default()
	after.ChunkStrategy = ChunkStrategyFixed
	if got := IndexAffectingChanges(before, after); len(got) != 1 || got[0] != "chunk_strategy" {
		t.Fatalf("chunk_strategy drift = %v, want [chunk_strategy]", got)
	}
	sig := before.IndexSignature()
	for _, want := range []string{"section_size=1000", "chunk_strategy=auto", "chunker=" + ChunkerVersion} {
		if !strings.Contains(sig, want) {
			t.Errorf("IndexSignature %q missing %q", sig, want)
		}
	}
	// CandidateK is query-time only: changing it must not report drift.
	after = Default()
	after.CandidateK = 80
	if got := IndexAffectingChanges(before, after); len(got) != 0 {
		t.Fatalf("candidate_k must not invalidate the index, got %v", got)
	}
	if got := IndexSignatureChanges(sig, after); len(got) != 0 {
		t.Fatalf("candidate_k must not change the signature drift, got %v", got)
	}
}

func TestNewFieldsValidateAndRoundTrip(t *testing.T) {
	c := Default()
	for _, tc := range []struct {
		key, value string
	}{
		{"section_size", "1400"},
		{"candidate_k", "80"},
		{"chunk_strategy", ChunkStrategyFixed},
	} {
		if err := c.SetField(tc.key, tc.value); err != nil {
			t.Fatalf("SetField(%q, %q): %v", tc.key, tc.value, err)
		}
		if got, err := c.GetField(tc.key); err != nil || fmt.Sprint(got) != tc.value {
			t.Fatalf("GetField(%q) = %v, %v; want %q", tc.key, got, err, tc.value)
		}
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("edited config invalid: %v", err)
	}
	bad := Default()
	for _, tc := range []struct {
		key, value string
	}{
		{"chunk_strategy", "magic"},
		{"section_size", "0"},
		{"candidate_k", "0"},
	} {
		bad = Default()
		if err := bad.SetField(tc.key, tc.value); err == nil {
			t.Errorf("SetField(%q, %q) must fail", tc.key, tc.value)
		}
	}
}

func TestPartialFileAppliesNewDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("api_key: sk-existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.APIKey != "sk-existing" {
		t.Fatalf("api_key = %q", cfg.APIKey)
	}
	if cfg.SectionSize != 1000 || cfg.CandidateK != 40 || cfg.ChunkStrategy != ChunkStrategyAuto {
		t.Fatalf("new defaults not applied to a partial file: %+v", cfg)
	}
	// A user with an existing key must not be nagged by the wizard.
	if cfg.SetupDone {
		t.Fatal("setup_done must not be forced true for an existing config")
	}
}

func TestSaveLoadRoundTripAndPermissions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := Default()
	cfg.APIKey = "sk-test-secret"
	cfg.Model = "gpt-4o"
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	path := filepath.Join(home, DirName, FileName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file mode = %o, want 600", perm)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.APIKey != "sk-test-secret" || loaded.Model != "gpt-4o" {
		t.Fatalf("round trip = %+v", loaded)
	}
}

// TestAgentSelectorAcceptsWoca checks that the CLI, the settings catalog and
// Validate agree on all three generation agents, with woca as the default.
func TestAgentSelectorAcceptsWoca(t *testing.T) {
	if Default().Agent != AgentWoca {
		t.Fatalf("default agent = %q, want %q", Default().Agent, AgentWoca)
	}
	var field *Field
	for i := range fieldCatalog {
		if fieldCatalog[i].Key == "agent" {
			field = &fieldCatalog[i]
			break
		}
	}
	if field == nil {
		t.Fatal("the settings catalog has no agent field")
	}
	for _, want := range []string{AgentWoca, AgentReact, AgentDeep} {
		if !slices.Contains(field.Options, want) {
			t.Errorf("agent option %q is missing from the catalog: %v", want, field.Options)
		}
		c := Default()
		if err := c.SetField("agent", want); err != nil {
			t.Errorf("SetField(agent, %q): %v", want, err)
		}
		if err := c.Validate(); err != nil {
			t.Errorf("Validate(agent, %q): %v", want, err)
		}
	}
}

func TestValidateRejectsBadSelectors(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"embedder", func(c *Config) { c.Embedder = "unknown" }},
		{"agent", func(c *Config) { c.Agent = "unknown" }},
		{"top_k", func(c *Config) { c.TopK = 0 }},
		{"chunk_size", func(c *Config) { c.ChunkSize = -1 }},
		{"overlap", func(c *Config) { c.ChunkOverlap = c.ChunkSize }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Default()
			tc.mut(c)
			if err := c.Validate(); err == nil {
				t.Fatalf("Validate accepted %+v", c)
			}
		})
	}
	if err := Default().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
}

func TestChatProviderSelector(t *testing.T) {
	d := Default()
	if d.ChatProvider != ChatProviderOpenAI {
		t.Fatalf("default chat_provider = %q, want %q", d.ChatProvider, ChatProviderOpenAI)
	}
	if d.BaseURL != DefaultOpenAIBaseURL {
		t.Fatalf("default base_url = %q, want %q", d.BaseURL, DefaultOpenAIBaseURL)
	}
	for _, p := range []string{ChatProviderOpenAI, ChatProviderAnthropic} {
		c := Default()
		c.ChatProvider = p
		if err := c.Validate(); err != nil {
			t.Fatalf("Validate(%q): %v", p, err)
		}
	}
	bad := Default()
	bad.ChatProvider = "gemini"
	err := bad.Validate()
	if err == nil {
		t.Fatal("Validate accepted an unknown chat_provider")
	}
	if !strings.Contains(err.Error(), ChatProviderOpenAI) || !strings.Contains(err.Error(), ChatProviderAnthropic) {
		t.Fatalf("error must name both providers: %v", err)
	}

	empty := &Config{}
	empty.applyDefaults()
	if empty.ChatProvider != ChatProviderOpenAI {
		t.Fatalf("applyDefaults chat_provider = %q", empty.ChatProvider)
	}
	empty = &Config{}
	empty.Normalize()
	if empty.ChatProvider != ChatProviderOpenAI {
		t.Fatalf("Normalize chat_provider = %q", empty.ChatProvider)
	}

	before, after := Default(), Default()
	after.ChatProvider = ChatProviderAnthropic
	keys := append(append([]string{}, IndexAffectingKeys()...), IndexAffectingChanges(before, after)...)
	for _, k := range keys {
		if k == "chat_provider" {
			t.Fatal("chat_provider must not be index affecting")
		}
	}
}

func TestPartialFileAppliesDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("model: custom-model\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Model != "custom-model" || cfg.TopK != 6 || cfg.Embedder != ProviderLocal {
		t.Fatalf("partial load = %+v", cfg)
	}
}

func TestAikitRerankConfig(t *testing.T) {
	d := Default()
	// lite is the default tier and downloads no model, so the aikit reranker
	// is dormant. The aikit fields stay populated so switching to custom has
	// a usable starting point.
	if d.RerankEnabled {
		t.Fatal("lite default must not enable the model-dependent aikit reranker")
	}
	if d.RerankType != RerankAikit {
		t.Fatalf("default rerank_type = %q, want %q", d.RerankType, RerankAikit)
	}
	if d.RerankModel != DefaultRerankModel {
		t.Fatalf("default rerank_model = %q, want %q", d.RerankModel, DefaultRerankModel)
	}
	if d.RerankModelPath != "" {
		t.Fatalf("default rerank_model_path = %q, want empty", d.RerankModelPath)
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	// An empty path means a managed model directory and is valid for aikit.
	emptyPath := Default()
	emptyPath.RerankModelPath = ""
	if err := emptyPath.Validate(); err != nil {
		t.Fatalf("aikit with empty path rejected: %v", err)
	}
	custom := Default()
	custom.RerankModelPath = "/models/bge-reranker"
	if err := custom.Validate(); err != nil {
		t.Fatalf("aikit with custom path rejected: %v", err)
	}
}

func TestRerankModelNormalization(t *testing.T) {
	c := &Config{}
	c.Normalize()
	if c.RerankModel != DefaultRerankModel {
		t.Fatalf("Normalize rerank_model = %q, want %q", c.RerankModel, DefaultRerankModel)
	}
	c = &Config{}
	c.applyDefaults()
	if c.RerankModel != DefaultRerankModel {
		t.Fatalf("applyDefaults rerank_model = %q, want %q", c.RerankModel, DefaultRerankModel)
	}
	c = Default()
	c.RerankModel = "custom-reranker"
	c.Normalize()
	if c.RerankModel != "custom-reranker" {
		t.Fatalf("Normalize overwrote explicit rerank_model = %q", c.RerankModel)
	}
}

func TestModelDirSanitization(t *testing.T) {
	root := filepath.Join(mustDir(t), "model")
	for _, tc := range []struct{ name, want string }{
		{"", root},
		{"   ", root},
		{".", root},
		{DefaultRerankModel, filepath.Join(root, DefaultRerankModel)},
		{"  /models/nested/bge-reranker  ", filepath.Join(root, "bge-reranker")},
	} {
		if got := ModelDir(tc.name); got != tc.want {
			t.Fatalf("ModelDir(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRerankModelPathNotIndexAffecting(t *testing.T) {
	for _, k := range IndexAffectingKeys() {
		if k == "rerank_model_path" {
			t.Fatal("rerank_model_path must not be index affecting")
		}
	}
}

func TestRerankModelPathFieldRoundTrip(t *testing.T) {
	c := Default()
	if err := c.SetField("rerank_model_path", "/models/bge-reranker"); err != nil {
		t.Fatalf("SetField: %v", err)
	}
	if got, err := c.GetField("rerank_model_path"); err != nil {
		t.Fatalf("GetField: %v", err)
	} else if got != "/models/bge-reranker" {
		t.Fatalf("round trip = %v, want path", got)
	}
}

func TestEffectiveProfile(t *testing.T) {
	for _, tc := range []struct {
		name     string
		profile  string
		embedder string
		want     string
	}{
		{"remote with pro reads as custom", ProfilePro, ProviderRemote, ProfileCustom},
		{"remote with lite reads as custom", ProfileLite, ProviderRemote, ProfileCustom},
		{"remote with custom stays custom", ProfileCustom, ProviderRemote, ProfileCustom},
		{"pro with rembed stays pro", ProfilePro, ProviderRembed, ProfilePro},
		{"lite with local stays lite", ProfileLite, ProviderLocal, ProfileLite},
		{"legacy local maps to lite", profileLegacyLocal, ProviderLocal, ProfileLite},
		{"legacy multilingual maps to pro", profileLegacyMultilingual, ProviderRembed, ProfilePro},
		{"empty maps to lite", "", ProviderLocal, ProfileLite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Default()
			c.Profile = tc.profile
			c.Embedder = tc.embedder
			if got := EffectiveProfile(c); got != tc.want {
				t.Fatalf("EffectiveProfile = %q, want %q", got, tc.want)
			}
		})
	}
	if got := EffectiveProfile(nil); got != "" {
		t.Fatalf("EffectiveProfile(nil) = %q, want empty", got)
	}
}

func remoteTransportConfig() *Config {
	c := Default()
	c.Profile = ProfileCustom
	c.Embedder = ProviderRemote
	c.EmbedModel = "qwen3-embedding:0.6b"
	c.EmbedBaseURL = "http://127.0.0.1:11434"
	c.EmbedAPIKey = "secret-embed-key"
	c.EmbedDim = 1024
	c.EmbedDialect = EmbedDialectCohere
	c.EmbedPrefixQuery = "query: "
	c.EmbedPrefixDocument = "passage: "
	c.RerankBaseURL = "http://127.0.0.1:11435"
	c.RerankAPIKey = "secret-rerank-key"
	c.RerankDialect = RerankDialectTEI
	c.RerankTimeoutSeconds = 42
	return c
}

func assertRemoteTransportCleared(t *testing.T, c *Config) {
	t.Helper()
	for _, tc := range []struct {
		name, got, want string
	}{
		{"embed_base_url", c.EmbedBaseURL, ""},
		{"embed_api_key", c.EmbedAPIKey, ""},
		{"embed_model", c.EmbedModel, ""},
		{"embed_prefix_query", c.EmbedPrefixQuery, ""},
		{"embed_prefix_document", c.EmbedPrefixDocument, ""},
		{"embed_dialect", c.EmbedDialect, EmbedDialectOpenAI},
		{"rerank_base_url", c.RerankBaseURL, ""},
		{"rerank_api_key", c.RerankAPIKey, ""},
		{"rerank_dialect", c.RerankDialect, RerankDialectCohereV1},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	if c.EmbedDim != 0 {
		t.Errorf("embed_dim = %d, want 0", c.EmbedDim)
	}
	if c.RerankTimeoutSeconds != 15 {
		t.Errorf("rerank_timeout_seconds = %d, want 15", c.RerankTimeoutSeconds)
	}
}

func TestApplyProfileClearsRemoteTransportForManagedTiers(t *testing.T) {
	for _, profile := range []string{ProfilePro, ProfileLite} {
		t.Run(profile, func(t *testing.T) {
			c := remoteTransportConfig()
			if err := c.SetField("profile", profile); err != nil {
				t.Fatalf("SetField: %v", err)
			}
			assertRemoteTransportCleared(t, c)
			if c.Embedder == ProviderRemote {
				t.Fatal("a managed tier still uses the remote embedder")
			}
			if err := c.Validate(); err != nil {
				t.Fatalf("managed tier is not saveable: %v", err)
			}
		})
	}
}

func TestApplyProfileKeepsRemoteTransportUnderCustom(t *testing.T) {
	c := remoteTransportConfig()
	c.ApplyProfile()
	if c.EmbedBaseURL == "" || c.EmbedAPIKey == "" || c.RerankBaseURL == "" {
		t.Fatal("custom profile lost its remote transport values")
	}
	if c.EmbedDim != 1024 {
		t.Fatalf("embed_dim = %d, want 1024", c.EmbedDim)
	}
}

func TestNormalizeClearsStaleRemoteTransportUnderManagedTier(t *testing.T) {
	c := remoteTransportConfig()
	c.Profile = ProfilePro
	c.Embedder = ProviderRembed
	c.Normalize()
	assertRemoteTransportCleared(t, c)
	if err := c.Validate(); err != nil {
		t.Fatalf("normalized managed tier is not valid: %v", err)
	}
}

func TestDisplayStringResolvesManagedEmbedModel(t *testing.T) {
	pro := Default()
	pro.Profile = ProfilePro
	pro.Normalize()
	if got := pro.DisplayString("embed_model"); got != embed.DefaultRembedRef {
		t.Fatalf("pro embed_model displays %q, want %q", got, embed.DefaultRembedRef)
	}
	if pro.EmbedModel != "" {
		t.Fatalf("pro EmbedModel = %q, want empty: the index signature must not move", pro.EmbedModel)
	}

	lite := Default()
	if got := lite.DisplayString("embed_model"); got != "<empty>" {
		t.Fatalf("lite embed_model displays %q, want <empty>", got)
	}

	rembed := Default()
	rembed.Profile = ProfileCustom
	rembed.Embedder = ProviderRembed
	if got := rembed.DisplayString("embed_model"); got != embed.DefaultRembedRef {
		t.Fatalf("custom rembed embed_model displays %q, want %q", got, embed.DefaultRembedRef)
	}

	remote := Default()
	remote.Profile = ProfileCustom
	remote.Embedder = ProviderRemote
	if got := remote.DisplayString("embed_model"); got != "<empty>" {
		t.Fatalf("remote embed_model displays %q, want <empty>", got)
	}

	explicit := Default()
	explicit.Profile = ProfilePro
	explicit.EmbedModel = "custom/model"
	if got := explicit.DisplayString("embed_model"); got != "custom/model" {
		t.Fatalf("explicit embed_model displays %q, want custom/model", got)
	}
}

func mustDir(t *testing.T) string {
	t.Helper()
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	return d
}
