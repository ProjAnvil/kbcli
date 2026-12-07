package retrieval

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// classifiedConfig reaches crossEncoderRerank through
// rerankHitsWithEmbedder, which keeps the reranker's error. rerankHits itself
// is fail-open and deliberately drops it.
func classifiedConfig(dialect, base string) Settings {
	cfg := dialectConfig(dialect, base)
	cfg.RerankTimeout = 2 * time.Second
	return cfg
}

func classifiedRerank(ctx context.Context, cfg Settings) error {
	_, err := rerankHitsWithEmbedder(ctx, "q", dialectHits(), cfg, nil, nil)
	return err
}

func assertRerankFailure(t *testing.T, err error, want RerankFailure) *RerankError {
	t.Helper()
	if err == nil {
		t.Fatalf("rerank error is nil, want %s", want)
	}
	var re *RerankError
	if !errors.As(err, &re) {
		t.Fatalf("error = %v (%T), want a *RerankError", err, err)
	}
	if re.Failure != want {
		t.Fatalf("failure = %q, want %q: %v", re.Failure, want, err)
	}
	return re
}

// A slow endpoint must be reported as a timeout with the bound and an
// actionable hint, not as a bare "context deadline exceeded".
func TestRerankTimeoutIsClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(250 * time.Millisecond):
		}
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}]}`))
	}))
	defer srv.Close()
	cfg := classifiedConfig(RerankDialectCohereV1, srv.URL)
	cfg.RerankTimeout = 30 * time.Millisecond
	cfg.RerankAPIKey = "secret-key"

	err := classifiedRerank(context.Background(), cfg)
	re := assertRerankFailure(t, err, RerankFailureTimeout)
	if re.Timeout != 30*time.Millisecond {
		t.Fatalf("timeout = %v, want 30ms", re.Timeout)
	}
	msg := err.Error()
	for _, want := range []string{"timed out", "30ms", "rerank_timeout_seconds"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want %q", msg, want)
		}
	}
	if strings.Contains(msg, srv.URL) || strings.Contains(msg, "secret-key") {
		t.Fatalf("timeout error leaks a transport value: %q", msg)
	}
}

// A cancelled caller is not a timeout. The typed error must still match
// context.Canceled so a host can stop reporting it as a failure.
func TestRerankCanceledIsClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}]}`))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := classifiedRerank(ctx, classifiedConfig(RerankDialectCohereV1, srv.URL))
	assertRerankFailure(t, err, RerankFailureCanceled)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want errors.Is(context.Canceled)", err)
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Fatalf("cancellation reported as a timeout: %v", err)
	}
}

// An unreachable endpoint must be classified without echoing the host or
// port back into a stage report.
func TestRerankTransportErrorHasNoURL(t *testing.T) {
	cfg := classifiedConfig(RerankDialectCohereV1, "http://127.0.0.1:1")
	cfg.RerankAPIKey = "secret-key"
	err := classifiedRerank(context.Background(), cfg)
	assertRerankFailure(t, err, RerankFailureTransport)
	msg := err.Error()
	if strings.Contains(msg, "127.0.0.1") || strings.Contains(msg, "secret-key") {
		t.Fatalf("transport error leaks a transport value: %q", msg)
	}
	if !strings.Contains(msg, "unreachable") {
		t.Fatalf("error = %q, want an unreachable reason", msg)
	}
}

// Each HTTP status class gets its own actionable advice. The status code is
// kept numerically so a host never parses a free-form status line.
func TestRerankHTTPStatusIsClassified(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{401, "rerank_api_key"},
		{403, "rerank_api_key"},
		{404, "rerank_base_url"},
		{400, "rerank_dialect"},
		{422, "rerank_dialect"},
		{429, "rate limited"},
		{503, "retry later"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":"refused"}`))
			}))
			defer srv.Close()
			cfg := classifiedConfig(RerankDialectCohereV1, srv.URL)
			cfg.RerankAPIKey = "secret-key"
			err := classifiedRerank(context.Background(), cfg)
			re := assertRerankFailure(t, err, RerankFailureHTTP)
			if re.Status != tc.status {
				t.Fatalf("status = %d, want %d", re.Status, tc.status)
			}
			msg := err.Error()
			if !strings.Contains(msg, "HTTP "+strconv.Itoa(tc.status)) {
				t.Fatalf("error = %q, want the numeric status", msg)
			}
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("error = %q, want advice %q", msg, tc.want)
			}
			if strings.Contains(msg, srv.URL) || strings.Contains(msg, "secret-key") {
				t.Fatalf("HTTP error leaks a transport value: %q", msg)
			}
		})
	}
}

// A non-2xx body often explains the real problem. Its text is kept short and
// any URL, base URL or API key it echoes is redacted.
func TestRerankHTTPErrorBodyIsScrubbed(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"bad model at ` + srv.URL + `/v2/rerank with key secret-key"}`))
	}))
	defer srv.Close()
	cfg := classifiedConfig(RerankDialectCohereV1, srv.URL)
	cfg.RerankAPIKey = "secret-key"
	err := classifiedRerank(context.Background(), cfg)
	assertRerankFailure(t, err, RerankFailureHTTP)
	msg := err.Error()
	for _, secret := range []string{srv.URL, "secret-key", "http://"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error body was not scrubbed, found %q in %q", secret, msg)
		}
	}
	if !strings.Contains(msg, "[redacted]") {
		t.Fatalf("error = %q, want a redaction marker", msg)
	}
}

// A malformed or incomplete response is a protocol failure, not a transport
// failure, so a host can tell a bad dialect from a dead endpoint.
func TestRerankMalformedResponseIsClassified(t *testing.T) {
	cases := []struct {
		name, body string
	}{
		{"invalid json", `not-json`},
		{"empty results", `{"results":[]}`},
		{"missing score", `{"results":[{"index":0}]}`},
		{"out of range index", `{"results":[{"index":99,"relevance_score":0.9}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			err := classifiedRerank(context.Background(), classifiedConfig(RerankDialectCohereV1, srv.URL))
			assertRerankFailure(t, err, RerankFailureResponse)
			if !strings.Contains(err.Error(), "invalid response") {
				t.Fatalf("error = %q, want an invalid-response reason", err)
			}
			if strings.Contains(err.Error(), srv.URL) {
				t.Fatalf("response error leaks the URL: %v", err)
			}
		})
	}
}

// An empty base URL and an unknown dialect are configuration errors. They
// must never be reported as a dead endpoint or a broken protocol.
func TestRerankConfigErrorsAreClassified(t *testing.T) {
	err := classifiedRerank(context.Background(), classifiedConfig(RerankDialectCohereV1, ""))
	assertRerankFailure(t, err, RerankFailureConfig)
	if !strings.Contains(err.Error(), "rerank_base_url") {
		t.Fatalf("error = %q, want the missing setting", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}]}`))
	}))
	defer srv.Close()
	cfg := classifiedConfig("no-such-dialect", srv.URL)
	err = classifiedRerank(context.Background(), cfg)
	assertRerankFailure(t, err, RerankFailureConfig)
	if !strings.Contains(err.Error(), "no-such-dialect") {
		t.Fatalf("error = %q, want the unknown dialect", err)
	}
}

// A zero RerankTimeout reads as the shared 15s default, and a timeout error
// reports that bound rather than a hardcoded string that could drift.
func TestRerankDefaultTimeoutIsReported(t *testing.T) {
	cfg := DefaultSettings().WithDefaults()
	if cfg.RerankTimeout != 15*time.Second {
		t.Fatalf("default rerank timeout = %v, want 15s", cfg.RerankTimeout)
	}
	e := &RerankError{Failure: RerankFailureTimeout, Timeout: cfg.RerankTimeout}
	if !strings.Contains(e.Error(), "15s") {
		t.Fatalf("error = %q, want the configured bound", e)
	}
}
