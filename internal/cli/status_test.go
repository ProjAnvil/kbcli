package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/modelstore"
)

func statusJSON(t *testing.T, raw string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode status JSON: %v\n%s", err, raw)
	}
	return out
}

func TestStatusText(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, errOut, err := runCommand(t, config.Default(), "status")
	if err != nil {
		t.Fatalf("status: %v (stderr %q)", err, errOut)
	}
	for _, want := range []string{"config:", "profile:  lite", "chat:", "knowledge base:"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output = %q, want %q", out, want)
		}
	}
}

func TestStatusJSON(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := proCLIConfig(t)
	out, errOut, err := runCommand(t, cfg, "status", "--json")
	if err != nil {
		t.Fatalf("status --json: %v (stderr %q)", err, errOut)
	}
	obj := statusJSON(t, out)
	for _, key := range []string{"config", "profile", "chat", "models", "knowledge_base"} {
		if _, ok := obj[key]; !ok {
			t.Errorf("status JSON has no %q: %s", key, out)
		}
	}
	models, ok := obj["models"].([]any)
	if !ok || len(models) == 0 {
		t.Fatalf("models = %v, want a non-empty list", obj["models"])
	}
	first, ok := models[0].(map[string]any)
	if !ok || first["kind"] != "embedder" || first["state"] != "missing" {
		t.Fatalf("first model = %v, want a missing embedder", first)
	}
	if first["dir"] != filepath.Join(app.ModelRoot(), "rembed", "intfloat--multilingual-e5-small") {
		t.Fatalf("model dir = %v, want it under ~/.kbcli/model/rembed", first["dir"])
	}
}

func TestStatusShowsDownloadProgress(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := modelstore.State{
		Model:      "intfloat/multilingual-e5-small",
		State:      "downloading",
		Downloaded: 199229440,
		Total:      471000000,
		File:       "model.safetensors",
		UpdatedAt:  time.Now().UTC(),
	}
	if err := modelstore.WriteState(filepath.Join(app.ModelRoot(), "download-state.json"), state); err != nil {
		t.Fatal(err)
	}
	cfg := proCLIConfig(t)
	text, _, err := runCommand(t, cfg, "status")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(text, "downloading 42%") || !strings.Contains(text, "model.safetensors") {
		t.Fatalf("status text = %q, want 42 percent and the file", text)
	}
	out, _, err := runCommand(t, cfg, "status", "--json")
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	models := statusJSON(t, out)["models"].([]any)
	first := models[0].(map[string]any)
	if first["state"] != "downloading" || first["percent"] != float64(42) {
		t.Fatalf("model = %v, want downloading at 42 percent", first)
	}
}

func TestStatusNeverPrintsTheAPIKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := proCLIConfig(t)
	cfg.APIKey = "sk-do-not-print-this"
	for _, args := range [][]string{{"status"}, {"status", "--json"}} {
		out, errOut, err := runCommand(t, cfg, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.Contains(out+errOut, cfg.APIKey) {
			t.Fatalf("%v printed the API key", args)
		}
		if !strings.Contains(out+errOut, "set") {
			t.Fatalf("%v did not say that a key is set", args)
		}
	}
}

func TestStatusWithAnIndex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n\nsome evidence\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.APIKey = ""
	cfg.BaseURL = "http://127.0.0.1:1/v1"
	if _, _, err := runCommand(t, cfg, "index", root, "--yes"); err != nil {
		t.Fatalf("index: %v", err)
	}
	out, _, err := runCommand(t, cfg, "status", "--dir", root, "--json")
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	kb, ok := statusJSON(t, out)["knowledge_base"].(map[string]any)
	if !ok || kb["state"] != "ready" || kb["dir"] != root {
		t.Fatalf("knowledge_base = %v, want the indexed directory ready", kb)
	}
}
