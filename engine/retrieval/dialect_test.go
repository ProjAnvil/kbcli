package retrieval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/index"
)

func dialectHits() []index.Hit { return optHits("a", "b", "c") }

func dialectConfig(dialect, base string) Settings {
	cfg := DefaultSettings()
	cfg.RerankEnabled = true
	cfg.RerankType = RerankCrossEncoder
	cfg.RerankDialect = dialect
	cfg.RerankBaseURL = base
	cfg.RerankTopN = 2
	return cfg
}

// Each dialect sends its own request shape to its own endpoint and reads its
// own response shape. The local RerankTopN is the only truncation point.
func TestRerankDialects(t *testing.T) {
	cases := []struct {
		name, dialect, endpoint string
		checkBody               func(*testing.T, map[string]any)
		response                string
		wantIDs                 []string
	}{
		{
			name: "cohere_v1", dialect: "cohere_v1", endpoint: "/rerank",
			checkBody: func(t *testing.T, body map[string]any) {
				docs, ok := body["documents"].([]any)
				if !ok || len(docs) != 3 {
					t.Fatalf("documents = %v, want 3 objects", body["documents"])
				}
				if _, ok := docs[0].(map[string]any); !ok {
					t.Fatalf("documents[0] = %T, want an object", docs[0])
				}
				if _, present := body["top_n"]; present {
					t.Fatal("top_n must not be sent: truncation is local only")
				}
			},
			response: `{"results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.5},{"index":1,"relevance_score":0.1}]}`,
			wantIDs:  []string{"c", "a"},
		},
		{
			name: "cohere_v2", dialect: "cohere_v2", endpoint: "/v2/rerank",
			checkBody: func(t *testing.T, body map[string]any) {
				docs, ok := body["documents"].([]any)
				if !ok || len(docs) != 3 {
					t.Fatalf("documents = %v, want 3 strings", body["documents"])
				}
				if _, ok := docs[0].(string); !ok {
					t.Fatalf("documents[0] = %T, want a string", docs[0])
				}
			},
			response: `{"results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.5},{"index":1,"relevance_score":0.1}]}`,
			wantIDs:  []string{"c", "a"},
		},
		{
			name: "tei", dialect: "tei", endpoint: "/rerank",
			checkBody: func(t *testing.T, body map[string]any) {
				texts, ok := body["texts"].([]any)
				if !ok || len(texts) != 3 {
					t.Fatalf("texts = %v, want 3 strings", body["texts"])
				}
			},
			response: `[{"index":2,"score":4.0},{"index":0,"score":1.0},{"index":1,"score":-2.0}]`,
			wantIDs:  []string{"c", "a"},
		},
		{
			name: "infinity", dialect: "infinity", endpoint: "/rerank",
			checkBody: func(t *testing.T, body map[string]any) {
				docs, ok := body["documents"].([]any)
				if !ok || len(docs) != 3 {
					t.Fatalf("documents = %v, want 3 objects", body["documents"])
				}
			},
			response: `{"results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.5},{"index":1,"relevance_score":0.1}]}`,
			wantIDs:  []string{"c", "a"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode request: %v", err)
				}
				tc.checkBody(t, body)
				_, _ = w.Write([]byte(tc.response))
			}))
			defer srv.Close()
			out, err := rerankHits(context.Background(), "q", dialectHits(), dialectConfig(tc.dialect, srv.URL), nil)
			if err != nil {
				t.Fatalf("rerankHits: %v", err)
			}
			if gotPath != tc.endpoint {
				t.Fatalf("path = %q, want %q", gotPath, tc.endpoint)
			}
			assertOptIDs(t, out, tc.wantIDs...)
		})
	}
}

// TEI returns logits. They must be normalized monotonically, not clamped, so
// ordering survives and scores stay on the 0..1 scale used by min_score.
func TestTEILogitsAreNormalizedNotClamped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"index":0,"score":3.0},{"index":1,"score":1.0},{"index":2,"score":-1.0}]`))
	}))
	defer srv.Close()
	cfg := dialectConfig("tei", srv.URL)
	cfg.RerankTopN = 0
	out, err := rerankHits(context.Background(), "q", dialectHits(), cfg, nil)
	if err != nil {
		t.Fatalf("rerankHits: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("got %d hits, want 3", len(out))
	}
	for i := range out {
		if out[i].Score <= 0 || out[i].Score >= 1 {
			t.Fatalf("hit %d score = %f, want a sigmoid in (0,1)", i, out[i].Score)
		}
	}
	if out[0].Score <= out[1].Score || out[1].Score <= out[2].Score {
		t.Fatalf("logit order was lost: %v, %v, %v", out[0].Score, out[1].Score, out[2].Score)
	}
}

// RerankTimeout is independent of Timeout. A slow endpoint must be cut at
// RerankTimeout, not at the much longer cfg.Timeout. Fail-open keeps the
// original hits and reports no error to the caller.
func TestRerankTimeoutIsIndependent(t *testing.T) {
	// The handler is bounded. Waiting on r.Context().Done() alone leaves the
	// connection active when the server does not observe the client cancel,
	// so httptest.Server.Close blocks. A finite fallback keeps Close bounded.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(250 * time.Millisecond):
		}
		// A valid response catches a regression where RerankTimeout is ignored
		// and the longer cfg.Timeout lets the rerank reorder the hits.
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}]}`))
	}))
	defer srv.Close()
	cfg := dialectConfig("cohere_v1", srv.URL)
	cfg.Timeout = 10 * time.Second
	cfg.RerankTimeout = 30 * time.Millisecond
	start := time.Now()
	out, err := rerankHits(context.Background(), "q", dialectHits(), cfg, nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("rerankHits: %v", err)
	}
	assertOptIDs(t, out, "a", "b", "c")
	if elapsed > time.Second {
		t.Fatalf("rerankHits took %v, want the 30ms RerankTimeout, not the 10s Timeout", elapsed)
	}
}
