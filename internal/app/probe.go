package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// TestRemote probes one remote model component of cfg and returns one short
// status line. The CLI "config test" command and the TUI settings "t" key
// share this helper, so both report the same result for the same settings.
//
// The probe writes no index, changes no setting and provisions no model. Its
// authorization source is the configuration itself: a remote embedder is
// registered in Options.RemoteEmbedders, and a rerank endpoint is injected
// through QueryOptions. Errors carry no URL, key or host path.
func TestRemote(ctx context.Context, cfg *config.Config, kind string) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("app: remote probe needs a configuration")
	}
	var probeKind engine.ProbeKind
	switch kind {
	case "embed":
		probeKind = engine.ProbeEmbed
		if cfg.Embedder != config.ProviderRemote {
			return "", fmt.Errorf("app: embed test needs embedder=remote; set it with 'kbcli config set embedder remote'")
		}
		if strings.TrimSpace(cfg.EmbedBaseURL) == "" {
			return "", fmt.Errorf("app: embed test needs embed_base_url; set it with 'kbcli config set embed_base_url <url>'")
		}
		if strings.TrimSpace(cfg.EmbedModel) == "" {
			return "", fmt.Errorf("app: embed test needs embed_model; set it with 'kbcli config set embed_model <name>'")
		}
		if cfg.EmbedDim < 1 {
			return "", fmt.Errorf("app: embed test needs a positive embed_dim; set it with 'kbcli config set embed_dim <width>'")
		}
	case "rerank":
		probeKind = engine.ProbeRerank
		if strings.TrimSpace(cfg.RerankBaseURL) == "" {
			return "", fmt.Errorf("app: rerank test needs rerank_base_url; set it with 'kbcli config set rerank_base_url <url>'")
		}
	default:
		return "", fmt.Errorf("app: unknown remote test kind %q (want embed or rerank)", kind)
	}

	result, err := engine.Probe(ctx, sharedEngineOptions(cfg), remoteDescriptor(cfg), probeKind, queryOptions(cfg))
	if err != nil {
		return "", err
	}
	if probeKind == engine.ProbeEmbed {
		return fmt.Sprintf("embed: ok (%d dims, %d ms)", result.Dim, result.Latency.Milliseconds()), nil
	}
	return fmt.Sprintf("rerank: ok (%d documents, %d ms)", result.Samples, result.Latency.Milliseconds()), nil
}
