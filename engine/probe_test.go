package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func probeDescriptor() embed.Descriptor {
	return embed.Descriptor{
		Provider:  embed.ProviderRemote,
		Ref:       "bge-m3",
		Dim:       4,
		Domain:    "v1",
		Provision: embed.ProvisionRemote,
	}
}

func probeOptions(t *testing.T, d embed.Descriptor, base string) Options {
	t.Helper()
	return Options{
		CacheDir: t.TempDir(),
		RemoteEmbedders: map[string]embed.Descriptor{
			d.Ref: {BaseURL: base, APIKey: "secret-key"},
		},
	}
}

func embeddingsServer(t *testing.T, width int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		values := make([]string, width)
		for i := range values {
			values[i] = "0.1"
		}
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[` + strings.Join(values, ",") + `]}]}`))
	}))
}

// A model that returns a width the user did not configure fails before any
// write. The error is the typed descriptor mismatch, and it leaks no URL or
// key.
func TestProbeEmbedReportsMismatchedDimension(t *testing.T) {
	srv := embeddingsServer(t, 3)
	defer srv.Close()
	d := probeDescriptor()
	opts := probeOptions(t, d, srv.URL)
	_, err := Probe(context.Background(), opts, d, ProbeEmbed, QueryOptions{})
	if err == nil {
		t.Fatal("Probe accepted a 3-wide vector for a 4-wide descriptor")
	}
	if !errors.Is(err, embed.ErrDescriptorMismatch) {
		t.Fatalf("error = %v, want ErrDescriptorMismatch", err)
	}
	if strings.Contains(err.Error(), srv.URL) || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("probe error leaks a transport value: %v", err)
	}
	entries, readErr := os.ReadDir(opts.CacheDir)
	if readErr != nil {
		t.Fatalf("read cache dir: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("probe wrote %d entries into the cache dir, want none", len(entries))
	}
}

func TestProbeEmbedReportsConfiguredDimension(t *testing.T) {
	srv := embeddingsServer(t, 4)
	defer srv.Close()
	d := probeDescriptor()
	got, err := Probe(context.Background(), probeOptions(t, d, srv.URL), d, ProbeEmbed, QueryOptions{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if got.Kind != ProbeEmbed || got.Dim != 4 || got.Samples != 1 {
		t.Fatalf("ProbeResult = %+v, want embed / dim 4 / 1 sample", got)
	}
}

// The registry is the authorization source. A descriptor that is not a key of
// Options.RemoteEmbedders is refused, even when d itself carries a URL.
func TestProbeRefusesUnregisteredDescriptor(t *testing.T) {
	d := probeDescriptor()
	d.BaseURL = "http://127.0.0.1:1"
	_, err := Probe(context.Background(), Options{}, d, ProbeEmbed, QueryOptions{})
	if err == nil {
		t.Fatal("Probe accepted an unregistered descriptor")
	}
	var got *Error
	if !errors.As(err, &got) || got.Code != CodeInvalidArgument {
		t.Fatalf("error = %v, want INVALID_ARGUMENT", err)
	}
}

func TestProbeRerankChecksShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`))
	}))
	defer srv.Close()
	d := probeDescriptor()
	q := QueryOptions{RerankBaseURL: srv.URL, RerankDialect: "cohere_v1", RerankModel: "rerank-model"}
	got, err := Probe(context.Background(), probeOptions(t, d, srv.URL), d, ProbeRerank, q)
	if err != nil {
		t.Fatalf("Probe rerank: %v", err)
	}
	if got.Kind != ProbeRerank || got.Samples != 2 || got.Dim != 0 {
		t.Fatalf("ProbeResult = %+v, want rerank / 2 samples / dim 0", got)
	}
}

// A response without a score is malformed, not a document scored zero.
func TestProbeRerankRefusesMissingScore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0},{"index":1}]}`))
	}))
	defer srv.Close()
	d := probeDescriptor()
	q := QueryOptions{RerankBaseURL: srv.URL, RerankDialect: "cohere_v1", RerankModel: "rerank-model"}
	_, err := Probe(context.Background(), probeOptions(t, d, srv.URL), d, ProbeRerank, q)
	if err == nil {
		t.Fatal("Probe accepted a rerank response with no scores")
	}
}

// A transport failure must not put the endpoint URL into an error cause.
func TestProbeRerankErrorCarriesNoURL(t *testing.T) {
	d := probeDescriptor()
	q := QueryOptions{RerankBaseURL: "http://127.0.0.1:1", RerankDialect: "cohere_v1"}
	_, err := Probe(context.Background(), probeOptions(t, d, "http://127.0.0.1:1"), d, ProbeRerank, q)
	if err == nil {
		t.Fatal("Probe accepted an unreachable rerank endpoint")
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("probe error leaks a transport value: %v", err)
	}
}

// A host with a local embedder can still probe a remote rerank endpoint.
// The rerank authorization source is QueryOptions.RerankBaseURL, not the
// remote embedding registry.
func TestProbeRerankNeedsNoRemoteEmbedder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9},{"index":1,"relevance_score":0.1}]}`))
	}))
	defer srv.Close()
	q := QueryOptions{RerankBaseURL: srv.URL, RerankDialect: "cohere_v1", RerankModel: "rerank-model"}
	got, err := Probe(context.Background(), Options{}, embed.Descriptor{}, ProbeRerank, q)
	if err != nil {
		t.Fatalf("Probe rerank with a local embedder: %v", err)
	}
	if got.Kind != ProbeRerank || got.Samples != 2 {
		t.Fatalf("ProbeResult = %+v, want rerank / 2 samples", got)
	}
}

// The engine never opens a socket the host did not authorize. A rerank probe
// without an injected base URL is an invalid argument, not a retrieval error.
func TestProbeRerankRefusesMissingBaseURL(t *testing.T) {
	_, err := Probe(context.Background(), Options{}, embed.Descriptor{}, ProbeRerank, QueryOptions{})
	if err == nil {
		t.Fatal("Probe rerank accepted an empty RerankBaseURL")
	}
	var got *Error
	if !errors.As(err, &got) || got.Code != CodeInvalidArgument {
		t.Fatalf("error = %v, want INVALID_ARGUMENT", err)
	}
	if !strings.Contains(err.Error(), "RerankBaseURL") {
		t.Fatalf("error = %v, want a missing RerankBaseURL reason", err)
	}
}
