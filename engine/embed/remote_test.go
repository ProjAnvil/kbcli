package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func remoteDescriptor(base string) Descriptor {
	return Descriptor{
		Provider: ProviderRemote, Ref: "bge-m3", Dim: 4, Domain: "v1",
		QueryPrefix: "query: ", DocumentPrefix: "passage: ",
		Provision: ProvisionRemote, BaseURL: base, APIKey: "secret-key",
		Dialect: "openai", Timeout: 2 * time.Second,
	}
}

func serveEmbeddings(t *testing.T, width int, handler func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q, want /v1/embeddings", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-key" {
			t.Errorf("Authorization = %q", got)
		}
		if handler != nil {
			handler(w, r)
			return
		}
		var body struct {
			Input []string `json:"input"`
			Model string   `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(body.Input))
		for i := range body.Input {
			v := make([]float32, width)
			v[0] = float32(i + 1)
			data[i] = item{Index: i, Embedding: v}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "model": body.Model})
	}))
}

func TestRemoteEmbedderBatchKeepsInputOrder(t *testing.T) {
	srv := serveEmbeddings(t, 4, nil)
	defer srv.Close()
	d := remoteDescriptor(srv.URL)
	e, err := LoadDescriptor(context.Background(), d)
	if err != nil {
		t.Fatalf("LoadDescriptor: %v", err)
	}
	defer e.Close()

	if e.Dim() != 4 {
		t.Fatalf("Dim() = %d, want 4", e.Dim())
	}
	if e.Version() != d.Version() {
		t.Fatalf("Version() = %q, want %q", e.Version(), d.Version())
	}
	if descr, ok := interface{}(e).(Described); !ok || descr.Descriptor().Version() != d.Version() {
		t.Fatal("remote embedder must expose a Descriptor with the same Version")
	}
	vecs, err := e.EmbedBatch([]string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("EmbedBatch: %v", err)
	}
	if len(vecs) != 3 {
		t.Fatalf("got %d vectors, want 3", len(vecs))
	}
	for i, v := range vecs {
		if len(v) != 4 || v[0] != float32(i+1) {
			t.Fatalf("vector %d = %v, want width 4 with first value %d", i, v, i+1)
		}
	}
}

func TestRemoteEmbedderUsesContextAndPrefixes(t *testing.T) {
	var seen []string
	srv := serveEmbeddings(t, 4, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body.Input...)
		data := make([]map[string]any, len(body.Input))
		for i := range body.Input {
			data[i] = map[string]any{"index": i, "embedding": []float32{1, 0, 0, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	})
	defer srv.Close()
	e, err := LoadDescriptor(context.Background(), remoteDescriptor(srv.URL))
	if err != nil {
		t.Fatalf("LoadDescriptor: %v", err)
	}
	defer e.Close()

	if _, err := EmbedQueryCtx(context.Background(), e, "alpha"); err != nil {
		t.Fatalf("EmbedQueryCtx: %v", err)
	}
	if _, err := EmbedDocumentsCtx(context.Background(), e, []string{"beta"}); err != nil {
		t.Fatalf("EmbedDocumentsCtx: %v", err)
	}
	if strings.Join(seen, "|") != "query: alpha|passage: beta" {
		t.Fatalf("sent texts = %v", seen)
	}
}

func TestRemoteEmbedderRejectsBadStatusAndWidth(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		width  int
	}{
		{"unauthorized", http.StatusUnauthorized, 4},
		{"rate limited", http.StatusTooManyRequests, 4},
		{"server error", http.StatusInternalServerError, 4},
		{"wrong dimension", http.StatusOK, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := serveEmbeddings(t, tc.width, func(w http.ResponseWriter, r *http.Request) {
				if tc.status != http.StatusOK {
					w.WriteHeader(tc.status)
					return
				}
				var body struct {
					Input []string `json:"input"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				data := make([]map[string]any, len(body.Input))
				for i := range body.Input {
					v := make([]float32, tc.width)
					data[i] = map[string]any{"index": i, "embedding": v}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			})
			defer srv.Close()
			e, err := LoadDescriptor(context.Background(), remoteDescriptor(srv.URL))
			if err != nil {
				t.Fatalf("LoadDescriptor: %v", err)
			}
			defer e.Close()
			if _, err := e.Embed("a"); err == nil {
				t.Fatal("Embed = nil error, want a failure")
			}
		})
	}
}

func TestRemoteEmbedderCancelsWithContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
	}))
	defer srv.Close()
	d := remoteDescriptor(srv.URL)
	d.Timeout = 50 * time.Millisecond
	e, err := LoadDescriptor(context.Background(), d)
	if err != nil {
		t.Fatalf("LoadDescriptor: %v", err)
	}
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := e.(ContextEmbedder).EmbedContext(ctx, "a"); err == nil {
		t.Fatal("EmbedContext = nil error, want a cancellation")
	}
}

func TestLoadDescriptorCredentialRules(t *testing.T) {
	base := "http://127.0.0.1:1"
	cases := []struct {
		name    string
		mutate  func(*Descriptor)
		wantErr bool
	}{
		{"complete", func(*Descriptor) {}, false},
		{"no ref", func(d *Descriptor) { d.Ref = "" }, true},
		{"credential-bearing ref", func(d *Descriptor) { d.Ref = "https://x/y" }, true},
		{"no base url", func(d *Descriptor) { d.BaseURL = "" }, true},
		{"no key and gated dialect", func(d *Descriptor) { d.APIKey = "" }, true},
		{"no key on optional dialect", func(d *Descriptor) { d.APIKey = ""; d.Dialect = "ollama" }, false},
		{"zero dim", func(d *Descriptor) { d.Dim = 0 }, true},
		{"wrong provision", func(d *Descriptor) { d.Provision = ProvisionDownload }, true},
		{"empty domain", func(d *Descriptor) { d.Domain = "" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := remoteDescriptor(base)
			tc.mutate(&d)
			_, err := LoadDescriptor(context.Background(), d)
			if (err != nil) != tc.wantErr {
				t.Fatalf("LoadDescriptor error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestRemoteErrorsCarryNoSecret(t *testing.T) {
	srv := serveEmbeddings(t, 4, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	defer srv.Close()
	e, err := LoadDescriptor(context.Background(), remoteDescriptor(srv.URL))
	if err != nil {
		t.Fatalf("LoadDescriptor: %v", err)
	}
	defer e.Close()
	_, err = e.Embed("a")
	if err == nil {
		t.Fatal("Embed = nil error")
	}
	if strings.Contains(err.Error(), "secret-key") || strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("error leaks transport values: %v", err)
	}
	if !errors.Is(err, errRemoteRequest) {
		t.Fatalf("error = %v, want errRemoteRequest", err)
	}
}

// A remote service whose token limit is unknown must not cap ingest by
// tokens: zero means unknown, not a one-token budget.
func TestLoadDescriptorExposesTokenCounterOnlyWithAKnownLimit(t *testing.T) {
	d := remoteDescriptor("http://127.0.0.1:1")
	e, err := LoadDescriptor(context.Background(), d)
	if err != nil {
		t.Fatalf("LoadDescriptor: %v", err)
	}
	defer e.Close()
	if _, ok := TokenCounterOf(e); ok {
		t.Fatal("a descriptor with MaxTokens=0 exposed a token counter")
	}

	d.MaxTokens = 512
	limited, err := LoadDescriptor(context.Background(), d)
	if err != nil {
		t.Fatalf("LoadDescriptor with a token limit: %v", err)
	}
	defer limited.Close()
	counter, ok := TokenCounterOf(limited)
	if !ok || counter.MaxTokens() != 512 {
		t.Fatalf("token counter = %v, want a 512-token cap", counter)
	}
}
