package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnvOverridesWinOverYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := []byte("profile: custom\napi_key: yaml-key\nmodel: yaml-model\ntop_k: 6\nrerank_enabled: false\n")
	if err := os.WriteFile(path, yaml, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("KBCLI_CONFIG_FILE", path)
	t.Setenv("KBCLI_API_KEY", "env-key")
	t.Setenv("KBCLI_MODEL", "env-model")
	t.Setenv("KBCLI_TOP_K", "9")
	t.Setenv("KBCLI_RERANK_ENABLED", "on")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.APIKey != "env-key" || cfg.Model != "env-model" {
		t.Fatalf("string overrides = %q, %q", cfg.APIKey, cfg.Model)
	}
	if cfg.TopK != 9 {
		t.Fatalf("TopK = %d, want 9", cfg.TopK)
	}
	if !cfg.RerankEnabled {
		t.Fatal("RerankEnabled must be true")
	}
}

func TestEnvOverrideAppliesToMissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_CONFIG_FILE", filepath.Join(t.TempDir(), "missing.yaml"))
	t.Setenv("KBCLI_PROFILE", "custom")
	t.Setenv("KBCLI_CHAT_PROVIDER", "anthropic")
	t.Setenv("KBCLI_QUERY_TRANSLATION", "off")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profile != ProfileCustom {
		t.Fatalf("Profile = %q, want custom", cfg.Profile)
	}
	if cfg.ChatProvider != ChatProviderAnthropic {
		t.Fatalf("ChatProvider = %q, want anthropic", cfg.ChatProvider)
	}
	if cfg.QueryTranslation != QueryTranslationOff {
		t.Fatalf("QueryTranslation = %q, want off", cfg.QueryTranslation)
	}
}

func TestEnvOverrideRejectsBadValue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("profile: custom\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("KBCLI_CONFIG_FILE", path)
	t.Setenv("KBCLI_EMBEDDER", "bad-provider")

	if _, err := Load(); err == nil {
		t.Fatal("Load must reject an invalid enum override")
	}
}

func TestEnvNameForField(t *testing.T) {
	if got := EnvNameForField("api_key"); got != "KBCLI_API_KEY" {
		t.Fatalf("EnvNameForField = %q", got)
	}
	if got := EnvNameForField("top_k"); got != "KBCLI_TOP_K" {
		t.Fatalf("EnvNameForField = %q", got)
	}
}
