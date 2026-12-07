package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// remoteTestConfig is a custom-tier configuration with a remote embedder.
// The custom tier is required: a managed tier would force the embedder back
// to its own provider.
func remoteTestConfig(t *testing.T, dim int) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Profile = config.ProfileCustom
	cfg.Embedder = config.ProviderRemote
	cfg.EmbedModel = "bge-m3"
	cfg.EmbedDim = dim
	cfg.EmbedDialect = config.EmbedDialectOpenAI
	cfg.TimeoutSeconds = 5
	return cfg
}

func embeddingsTestServer(t *testing.T, width int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("probe path = %q, want /v1/embeddings", r.URL.Path)
		}
		values := make([]string, width)
		for i := range values {
			values[i] = "0.1"
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[` + strings.Join(values, ",") + `]}]}`))
	}))
}

func rerankTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`))
	}))
}

func TestRemoteProbeEmbedReportsDimension(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := embeddingsTestServer(t, 7)
	defer srv.Close()
	cfg := remoteTestConfig(t, 7)
	cfg.EmbedBaseURL = srv.URL
	cfg.EmbedAPIKey = "secret-key"

	out, err := TestRemote(context.Background(), cfg, "embed")
	if err != nil {
		t.Fatalf("TestRemote embed: %v", err)
	}
	if !strings.Contains(out, "embed: ok") || !strings.Contains(out, "7 dims") {
		t.Fatalf("status = %q, want an embed success with 7 dims", out)
	}
	if strings.Contains(out, srv.URL) || strings.Contains(out, "secret-key") {
		t.Fatalf("status leaks a transport value: %q", out)
	}
}

func TestRemoteProbeEmbedRejectsWrongDimension(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := embeddingsTestServer(t, 3)
	defer srv.Close()
	cfg := remoteTestConfig(t, 7)
	cfg.EmbedBaseURL = srv.URL
	cfg.EmbedAPIKey = "secret-key"

	_, err := TestRemote(context.Background(), cfg, "embed")
	if err == nil {
		t.Fatal("TestRemote accepted a 3-wide vector for a 7-wide descriptor")
	}
	if !errors.Is(err, embed.ErrDescriptorMismatch) {
		t.Fatalf("error = %v, want ErrDescriptorMismatch", err)
	}
	if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("error leaks a transport value: %v", err)
	}
}

// A local embedder with a remote rerank endpoint is a valid configuration.
// The rerank probe must not require a remote embedding registry entry.
func TestRemoteProbeRerankWorksWithLocalEmbedder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := rerankTestServer(t)
	defer srv.Close()
	cfg := config.Default()
	cfg.RerankBaseURL = srv.URL
	cfg.RerankDialect = config.RerankDialectCohereV1
	cfg.RerankTimeoutSeconds = 5

	out, err := TestRemote(context.Background(), cfg, "rerank")
	if err != nil {
		t.Fatalf("TestRemote rerank with a local embedder: %v", err)
	}
	if !strings.Contains(out, "rerank: ok") || !strings.Contains(out, "2 documents") {
		t.Fatalf("status = %q, want a rerank success with 2 documents", out)
	}
	if strings.Contains(out, srv.URL) {
		t.Fatalf("status leaks the rerank URL: %q", out)
	}
}

func TestRemoteProbeWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	srv := embeddingsTestServer(t, 4)
	defer srv.Close()
	cfg := remoteTestConfig(t, 4)
	cfg.EmbedBaseURL = srv.URL
	cfg.EmbedAPIKey = "secret-key"

	if _, err := TestRemote(context.Background(), cfg, "embed"); err != nil {
		t.Fatalf("TestRemote embed: %v", err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("read HOME: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe created %d entries under HOME, want none", len(entries))
	}
}

func TestRemoteProbeRefusesUnconfiguredKinds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()

	if _, err := TestRemote(context.Background(), cfg, "embed"); err == nil {
		t.Fatal("embed probe accepted a local embedder")
	}
	if _, err := TestRemote(context.Background(), cfg, "rerank"); err == nil {
		t.Fatal("rerank probe accepted an empty rerank_base_url")
	}
	if _, err := TestRemote(context.Background(), cfg, "unknown"); err == nil {
		t.Fatal("probe accepted an unknown kind")
	}
}
