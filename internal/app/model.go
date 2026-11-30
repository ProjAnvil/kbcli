package app

import (
	"time"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	"github.com/projanvil/langchain-golang/partners/anthropic"
	"github.com/projanvil/langchain-golang/partners/openai"
)

// chatBaseURL picks the endpoint for the selected chat provider. For Anthropic
// an unset or OpenAI default URL must not silently point the Messages API at
// OpenAI; it falls back to the public Anthropic endpoint instead. Custom URLs
// are preserved so Anthropic-compatible gateways keep working.
func chatBaseURL(cfg *config.Config) string {
	if cfg.ChatProvider == config.ChatProviderAnthropic {
		if cfg.BaseURL == "" || cfg.BaseURL == config.DefaultOpenAIBaseURL {
			return config.DefaultAnthropicBaseURL
		}
	}
	return cfg.BaseURL
}

// buildModel wires a chat model from user settings. Anthropic uses the
// Messages API model; everything else (empty, OpenAI, or an unknown value
// already rejected by config validation) uses the OpenAI-compatible Chat
// Completions endpoint so DeepSeek, vLLM, Ollama and other gateways work too.
// An empty API key is fine: local endpoints often need no key. The key is
// never logged.
func buildModel(cfg *config.Config) language.ChatModel {
	opts := []modelconfig.Option{
		modelconfig.WithModel(cfg.Model),
		modelconfig.WithBaseURL(chatBaseURL(cfg)),
		modelconfig.WithAPIKey(cfg.APIKey),
		modelconfig.WithTimeout(time.Duration(cfg.TimeoutSeconds) * time.Second),
	}
	if cfg.ChatProvider == config.ChatProviderAnthropic {
		return anthropic.NewChatModel(opts...)
	}
	return openai.NewChatModel(opts...).WithChatCompletions()
}

// intentConfig resolves the intent classifier's provider. An explicit
// intent_provider overrides the chat protocol; empty intent credentials and
// model inherit the global values. An unset base URL keeps the OpenAI default,
// which chatBaseURL redirects for the Anthropic protocol.
func intentConfig(cfg *config.Config) *config.Config {
	out := cfg.Clone()
	if cfg.IntentProvider != "" && cfg.IntentProvider != config.IntentProviderInherit {
		out.ChatProvider = cfg.IntentProvider
	}
	if cfg.IntentAPIKey != "" {
		out.APIKey = cfg.IntentAPIKey
	}
	if cfg.IntentBaseURL != "" {
		out.BaseURL = cfg.IntentBaseURL
	}
	if cfg.IntentModel != "" {
		out.Model = cfg.IntentModel
	}
	return out
}

// intentModel is the chat model of the intent provider: a separate one when
// the configuration gives it a provider, a key, a URL or a model of its own,
// and nil when it inherits the chat model's, in which case the answer is to
// use its Model for the intent work too (ruling P83).
func intentModel(cfg *config.Config) language.ChatModel {
	iCfg := intentConfig(cfg)
	if iCfg.ChatProvider == cfg.ChatProvider && iCfg.APIKey == cfg.APIKey && iCfg.BaseURL == cfg.BaseURL && iCfg.Model == cfg.Model {
		return nil
	}
	return buildModel(iCfg)
}
