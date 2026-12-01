package modelstore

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

const testModelID = "test/model"

// testHub is a small Hugging Face-like host. It records every file request so
// a test can prove which files Fetch asked for and in what order.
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

// fixtureFiles are the six files of an xlm-roberta sentence-transformers
// model. They are small on purpose: no test loads real weights.
func fixtureFiles(t *testing.T) map[string][]byte {
	t.Helper()
	names := []string{
		"config.json",
		"tokenizer_config.json",
		"sentencepiece.bpe.model",
		filepath.Join("1_Pooling", "config.json"),
		"modules.json",
		"model.safetensors",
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

var defaultOrder = []string{
	"config.json", "tokenizer_config.json", "sentencepiece.bpe.model",
	"1_Pooling/config.json", "modules.json", "model.safetensors",
}

func TestFetchDownloadsEveryFileOfAnXLMRobertaModel(t *testing.T) {
	files := fixtureFiles(t)
	hub := newTestHub(t, files)
	dir := t.TempDir()

	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := hub.asked(); !equalStrings(got, defaultOrder) {
		t.Fatalf("requested files = %v, want %v", got, defaultOrder)
	}
	if !Complete(dir) {
		t.Fatal("Complete(dir) is false after Fetch")
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s content = %q, want %q", name, got, want)
		}
	}
}

func TestFetchSkipsCompleteFiles(t *testing.T) {
	hub := newTestHub(t, fixtureFiles(t))
	dir := t.TempDir()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	hub.reset()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if got := hub.asked(); len(got) != 0 {
		t.Fatalf("a complete model made %d requests, want none: %v", len(got), got)
	}
}

func TestFetchResumeAfterInterruption(t *testing.T) {
	files := fixtureFiles(t)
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
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err == nil {
		t.Fatal("Fetch accepted a truncated weight file")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "model.safetensors")); err == nil && string(data) != string(files["model.safetensors"]) {
		t.Fatalf("an interrupted fetch left a partial final file: %q", data)
	}

	hub.reset()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if !Complete(dir) {
		t.Fatal("Complete(dir) is false after the resumed Fetch")
	}
}

func TestFetchVerifiesPinnedChecksum(t *testing.T) {
	const ref = "intfloat/multilingual-e5-small"
	hub := newTestHub(t, map[string][]byte{
		"config.json": []byte(`{"model_type":"xlm-roberta"}`), // not the pinned bytes
	})
	dir := t.TempDir()

	err := Fetch(context.Background(), ref, dir, nil, WithBaseURL(hub.server.URL))
	if err == nil || !strings.Contains(err.Error(), "config.json") {
		t.Fatalf("Fetch error = %v, want an error naming config.json", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "config.json")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a failed checksum renamed config.json: %v", statErr)
	}
}

func TestFetchRejectsAnUnsupportedArchitecture(t *testing.T) {
	hub := newTestHub(t, map[string][]byte{
		"config.json": []byte(`{"model_type":"llama"}`),
	})
	dir := t.TempDir()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); !errors.Is(err, ErrUnsupportedModel) {
		t.Fatalf("Fetch error = %v, want ErrUnsupportedModel", err)
	}
	if got := hub.asked(); !equalStrings(got, []string{"config.json"}) {
		t.Fatalf("requested files = %v, want config.json only", got)
	}
}

func TestFetchRejectsAShardNameThatEscapes(t *testing.T) {
	hub := newTestHub(t, map[string][]byte{
		"config.json":                  []byte(`{"model_type":"bert"}`),
		"tokenizer_config.json":        []byte(`{"tokenizer_class":"BertTokenizer"}`),
		"vocab.txt":                    []byte("vocab"),
		"model.safetensors.index.json": []byte(`{"weight_map":{"w":"../x"}}`),
		"1_Pooling/config.json":        []byte("{}"),
		"modules.json":                 []byte("[]"),
	})
	dir := t.TempDir()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err == nil {
		t.Fatal("Fetch accepted a shard name that escapes the model directory")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a shard escaped the model directory: %v", err)
	}
}

func TestFetchReportsProgress(t *testing.T) {
	hub := newTestHub(t, fixtureFiles(t))
	dir := t.TempDir()
	var reports []Progress
	if err := Fetch(context.Background(), testModelID, dir, func(p Progress) {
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
		if p.FilesTotal != len(defaultOrder) {
			t.Fatalf("FilesTotal = %d, want %d", p.FilesTotal, len(defaultOrder))
		}
		if p.File != lastFile {
			lastDownloaded = 0
			lastFile = p.File
		}
		if p.Downloaded < lastDownloaded {
			t.Fatalf("Downloaded went backwards for %s: %d after %d", p.File, p.Downloaded, lastDownloaded)
		}
		lastDownloaded = p.Downloaded
		if p.Total > 0 && p.Downloaded > p.Total {
			t.Fatalf("Downloaded %d exceeds Total %d for %s", p.Downloaded, p.Total, p.File)
		}
		seen[p.File] = true
		if p.Downloaded == p.Total {
			seen[p.File+"=done"] = true
		}
	}
	for _, name := range defaultOrder {
		if !seen[name] || !seen[name+"=done"] {
			t.Errorf("no completed progress report for %s", name)
		}
	}
}

func TestFetchCancelled(t *testing.T) {
	files := fixtureFiles(t)
	files["model.safetensors"] = []byte(strings.Repeat("w", 1<<20))
	hub := newTestHub(t, files)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var canceled bool
	err := Fetch(ctx, testModelID, dir, func(p Progress) {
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

func sha256Of(data []byte) [32]byte { return sha256.Sum256(data) }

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

func TestFetchHonoursTheLinkedEtag(t *testing.T) {
	files := fixtureFiles(t)
	hub := newTestHub(t, files)
	hub.headers["modules.json"] = fmt.Sprintf("%x", sha256Of(files["modules.json"]))
	dir := t.TempDir()
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	hub.files["modules.json"] = []byte("tampered")
	hub.reset()
	if err := os.Remove(filepath.Join(dir, "modules.json")); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(context.Background(), testModelID, dir, nil, WithBaseURL(hub.server.URL)); err == nil || !strings.Contains(err.Error(), "modules.json") {
		t.Fatalf("Fetch error = %v, want a checksum error for modules.json", err)
	}
}
