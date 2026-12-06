package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const testEmbedderRef = "test/model"

type testHub struct {
	mu       sync.Mutex
	files    map[string][]byte
	headers  map[string]string
	requests []string
	fail     func(string, http.ResponseWriter) bool
	server   *httptest.Server
}

func newTestHub(t *testing.T, files map[string][]byte) *testHub {
	t.Helper()
	h := &testHub{files: files, headers: map[string]string{}}
	h.server = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.server.Close)
	return h
}

func (h *testHub) serve(w http.ResponseWriter, r *http.Request) {
	const prefix = "/resolve/main/"
	path := strings.TrimPrefix(r.URL.Path, "/")
	i := strings.Index(path, prefix)
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	file := path[i+len(prefix):]
	h.mu.Lock()
	h.requests = append(h.requests, file)
	fail := h.fail
	h.mu.Unlock()
	if fail != nil && fail(file, w) {
		return
	}
	data, ok := h.files[file]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if etag := h.headers[file]; etag != "" {
		w.Header().Set("X-Linked-Etag", etag)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (h *testHub) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.requests...)
}

func (h *testHub) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests = nil
	h.fail = nil
}

func embedderFixtures(t *testing.T) map[string][]byte {
	t.Helper()
	names := []string{
		"config.json", "tokenizer_config.json", "sentencepiece.bpe.model",
		filepath.Join("1_Pooling", "config.json"), "modules.json", "model.safetensors",
	}
	files := map[string][]byte{}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.ToSlash(name)] = data
	}
	return files
}

var embedderOrder = []string{
	"config.json", "tokenizer_config.json", "sentencepiece.bpe.model",
	"1_Pooling/config.json", "modules.json", "model.safetensors",
}

func embedderSpec(dir string, opts ...Option) Spec {
	spec := Spec{Kind: Embedder, Ref: testEmbedderRef, Dir: dir}
	_ = opts
	return spec
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFetchEmbedderDownloadsEveryFile(t *testing.T) {
	files := embedderFixtures(t)
	hub := newTestHub(t, files)
	dir := t.TempDir()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := hub.asked(); !equalStrings(got, embedderOrder) {
		t.Fatalf("requested files = %v, want %v", got, embedderOrder)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s content mismatch", name)
		}
	}
}

func TestFetchEmbedderSkipsCompleteFiles(t *testing.T) {
	hub := newTestHub(t, embedderFixtures(t))
	dir := t.TempDir()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	hub.reset()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if got := hub.asked(); len(got) != 0 {
		t.Fatalf("a complete model made %d requests: %v", len(got), got)
	}
}

func TestFetchEmbedderResumeAfterInterruption(t *testing.T) {
	files := embedderFixtures(t)
	hub := newTestHub(t, files)
	dir := t.TempDir()
	hub.fail = func(file string, w http.ResponseWriter) bool {
		if file != "model.safetensors" {
			return false
		}
		w.Header().Set("Content-Length", "16")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("short weight"))
		return true
	}
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err == nil {
		t.Fatal("Fetch accepted a truncated weight file")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "model.safetensors")); err == nil && string(data) != string(files["model.safetensors"]) {
		t.Fatalf("an interrupted fetch left a partial final file: %q", data)
	}
	hub.reset()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if !Complete(embedderSpec(dir)) {
		t.Fatal("Complete is false after the resumed Fetch")
	}
}

func TestFetchEmbedderVerifiesPinnedChecksum(t *testing.T) {
	const ref = "intfloat/multilingual-e5-small"
	hub := newTestHub(t, map[string][]byte{
		"config.json": []byte(`{"model_type":"xlm-roberta"}`),
	})
	dir := t.TempDir()
	spec := Spec{Kind: Embedder, Ref: ref, Dir: dir}
	err := Fetch(context.Background(), spec, nil, WithBaseURL(hub.server.URL))
	if err == nil || !strings.Contains(err.Error(), "config.json") {
		t.Fatalf("Fetch error = %v, want an error naming config.json", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "config.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a failed checksum renamed config.json: %v", statErr)
	}
}

func TestFetchEmbedderRejectsUnsupportedArchitecture(t *testing.T) {
	hub := newTestHub(t, map[string][]byte{
		"config.json": []byte(`{"model_type":"llama"}`),
	})
	dir := t.TempDir()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); !errors.Is(err, ErrUnsupportedModel) {
		t.Fatalf("Fetch error = %v, want ErrUnsupportedModel", err)
	}
	if got := hub.asked(); !equalStrings(got, []string{"config.json"}) {
		t.Fatalf("requested files = %v, want config.json only", got)
	}
}

func TestFetchEmbedderRejectsEscapingShardName(t *testing.T) {
	hub := newTestHub(t, map[string][]byte{
		"config.json":                  []byte(`{"model_type":"bert"}`),
		"tokenizer_config.json":        []byte(`{"tokenizer_class":"BertTokenizer"}`),
		"vocab.txt":                    []byte("vocab"),
		"model.safetensors.index.json": []byte(`{"weight_map":{"w":"../x"}}`),
		"1_Pooling/config.json":        []byte("{}"),
		"modules.json":                 []byte("[]"),
	})
	dir := t.TempDir()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err == nil {
		t.Fatal("Fetch accepted a shard name that escapes")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a shard escaped: %v", err)
	}
}

func TestFetchEmbedderReportsProgress(t *testing.T) {
	hub := newTestHub(t, embedderFixtures(t))
	dir := t.TempDir()
	var reports []Progress
	spec := embedderSpec(dir)
	spec.Kind = Embedder
	if err := Fetch(context.Background(), spec, func(p Progress) {
		reports = append(reports, p)
	}, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(reports) == 0 {
		t.Fatal("Fetch reported no progress")
	}
	seen := map[string]bool{}
	var lastDownloaded int64
	lastFile := ""
	for _, p := range reports {
		if p.FilesTotal != len(embedderOrder) {
			t.Fatalf("FilesTotal = %d, want %d", p.FilesTotal, len(embedderOrder))
		}
		if p.File != lastFile {
			lastDownloaded = 0
			lastFile = p.File
		}
		if p.Downloaded < lastDownloaded {
			t.Fatalf("Downloaded went backwards for %s", p.File)
		}
		lastDownloaded = p.Downloaded
		seen[p.File] = true
		if p.Downloaded == p.Total {
			seen[p.File+"=done"] = true
		}
	}
	for _, name := range embedderOrder {
		if !seen[name] || !seen[name+"=done"] {
			t.Errorf("no completed progress report for %s", name)
		}
	}
}

func TestFetchEmbedderCancelled(t *testing.T) {
	files := embedderFixtures(t)
	files["model.safetensors"] = []byte(strings.Repeat("w", 1<<20))
	hub := newTestHub(t, files)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var canceled bool
	err := Fetch(ctx, embedderSpec(dir), func(p Progress) {
		if p.File == "model.safetensors" && p.Downloaded >= p.Total/2 && !canceled {
			canceled = true
			cancel()
		}
	}, WithBaseURL(hub.server.URL))
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch error = %v, want context.Canceled", err)
	}
	if data, readErr := os.ReadFile(filepath.Join(dir, "model.safetensors")); readErr == nil && string(data) != string(files["model.safetensors"]) {
		t.Fatal("a cancelled fetch left a partial file under its final name")
	}
}

func TestPinsMatchAssets(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "assets", "model.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	if string(embeddedPins) != string(want) {
		t.Fatal("the embedded pins differ from assets/model.sha256")
	}
}

func TestFetchEmbedderHonoursLinkedEtag(t *testing.T) {
	files := embedderFixtures(t)
	hub := newTestHub(t, files)
	hub.headers["modules.json"] = fmt.Sprintf("%x", sha256.Sum256(files["modules.json"]))
	dir := t.TempDir()
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	hub.files["modules.json"] = []byte("tampered")
	hub.reset()
	if err := os.Remove(filepath.Join(dir, "modules.json")); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), embedderSpec(dir), nil, WithBaseURL(hub.server.URL)); err == nil || !strings.Contains(err.Error(), "modules.json") {
		t.Fatalf("Fetch error = %v, want a checksum error for modules.json", err)
	}
}
