package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/modelstore"
)

const testEmbedRef = "test/model"

func embedHub(t *testing.T) *httptest.Server {
	t.Helper()
	files := map[string]string{
		"config.json":             `{"model_type":"xlm-roberta"}`,
		"tokenizer_config.json":   `{"tokenizer_class":"XLMRobertaTokenizer"}`,
		"sentencepiece.bpe.model": "fake sentencepiece",
		"1_Pooling/config.json":   "{}",
		"modules.json":            "[]",
		"model.safetensors":       "fake weights",
	}
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/resolve/main/"
		i := strings.Index(r.URL.Path, prefix)
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		file := r.URL.Path[i+len(prefix):]
		mu.Lock()
		requests = append(requests, file)
		mu.Unlock()
		data, ok := files[file]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(data))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if len(requests) == 0 {
			t.Error("the hub saw no request")
		}
	})
	return server
}

func hubFetch(t *testing.T, server *httptest.Server) {
	t.Helper()
	old := app.FetchEmbedModel
	app.FetchEmbedModel = func(ctx context.Context, modelID, dir string, progress func(engine.ModelProgress)) error {
		return modelstore.Fetch(ctx, modelID, dir, func(p modelstore.Progress) {
			progress(engine.ModelProgress{
				File: p.File, Downloaded: p.Downloaded, Total: p.Total,
				FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
			})
		}, modelstore.WithBaseURL(server.URL))
	}
	t.Cleanup(func() { app.FetchEmbedModel = old })
}

func customCLIConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.APIKey = ""
	cfg.BaseURL = "http://127.0.0.1:1/v1"
	cfg.Profile = config.ProfileCustom
	cfg.Embedder = config.ProviderRembed
	cfg.EmbedModel = testEmbedRef
	return cfg
}

func embedModelDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(app.ModelRoot(), "rembed", "test--model")
}

func TestModelDownloadFetchesTheMissingModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := embedHub(t)
	hubFetch(t, server)
	out, errOut, err := runCommand(t, customCLIConfig(t), "model", "download", "--json")
	if err != nil {
		t.Fatalf("model download: %v (stdout %q, stderr %q)", err, out, errOut)
	}
	if !modelstore.Complete(embedModelDir(t)) {
		t.Fatal("the downloaded model is incomplete")
	}
	if _, statErr := os.Stat(filepath.Join(app.ModelRoot(), "download-state.json")); !os.IsNotExist(statErr) {
		t.Fatalf("the state file survived a successful download: %v", statErr)
	}
	var models []map[string]any
	if err := json.Unmarshal([]byte(out), &models); err != nil {
		t.Fatalf("decode model JSON: %v\n%s", err, out)
	}
	first := models[0]
	if first["state"] != "installed" {
		t.Fatalf("model = %v, want installed", first)
	}
}

func TestModelDownloadNothingToDo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := embedModelDir(t)
	for name, content := range map[string]string{
		"config.json":             `{"model_type":"xlm-roberta"}`,
		"tokenizer_config.json":   `{"tokenizer_class":"XLMRobertaTokenizer"}`,
		"sentencepiece.bpe.model": "fake sentencepiece",
		"1_Pooling/config.json":   "{}",
		"modules.json":            "[]",
		"model.safetensors":       "fake weights",
	} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := app.FetchEmbedModel
	app.FetchEmbedModel = func(context.Context, string, string, func(engine.ModelProgress)) error {
		t.Fatal("a complete model must not be fetched again")
		return nil
	}
	t.Cleanup(func() { app.FetchEmbedModel = old })
	out, errOut, err := runCommand(t, customCLIConfig(t), "model", "download")
	if err != nil {
		t.Fatalf("model download: %v (stdout %q, stderr %q)", err, out, errOut)
	}
	if !strings.Contains(out+errOut, "already installed") {
		t.Fatalf("output = %q / %q, want 'already installed'", out, errOut)
	}
}

func TestModelDownloadFailureMarksIncomplete(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	old := app.FetchEmbedModel
	app.FetchEmbedModel = func(_ context.Context, _, dir string, progress func(engine.ModelProgress)) error {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"xlm-roberta"}`), 0o600); err != nil {
			return err
		}
		progress(engine.ModelProgress{File: "config.json", Downloaded: 1, Total: 2, FilesDone: 0, FilesTotal: 6})
		return fmt.Errorf("test: hub offline")
	}
	t.Cleanup(func() { app.FetchEmbedModel = old })
	_, errOut, err := runCommand(t, customCLIConfig(t), "model", "download")
	if err == nil {
		t.Fatal("model download succeeded although the hub failed")
	}
	state, readErr := modelstore.ReadState(filepath.Join(app.ModelRoot(), "download-state.json"))
	if readErr != nil {
		t.Fatalf("read state: %v", readErr)
	}
	if state.State != "incomplete" {
		t.Fatalf("state = %+v, want incomplete", state)
	}
	if _, statErr := os.Stat(filepath.Join(embedModelDir(t), "model.safetensors")); !os.IsNotExist(statErr) {
		t.Fatalf("a failed download left a final file: %v", statErr)
	}
	if !strings.Contains(errOut, "hub offline") {
		t.Fatalf("stderr = %q, want the failure reason", errOut)
	}
}

func TestModelDownloadProgressLines(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := embedHub(t)
	hubFetch(t, server)
	_, errOut, err := runCommand(t, customCLIConfig(t), "model", "download")
	if err != nil {
		t.Fatalf("model download: %v", err)
	}
	for _, name := range []string{"config.json", "model.safetensors", "modules.json"} {
		if !strings.Contains(errOut, name) {
			t.Errorf("stderr = %q, want a progress line for %s", errOut, name)
		}
	}
	if !strings.Contains(errOut, "%") {
		t.Errorf("stderr = %q, want a percent on the progress lines", errOut)
	}
}
