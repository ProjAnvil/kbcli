package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
)

func runCommand(t *testing.T, cfg *config.Config, args ...string) (string, string, error) {
	t.Helper()
	cmd := NewRootCmd(cfg, "test")
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

func proCLIConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.APIKey = ""
	cfg.BaseURL = "http://127.0.0.1:1/v1"
	cfg.Profile = config.ProfilePro
	cfg.ApplyProfile()
	return cfg
}

// A command that needs a missing model stops before it touches the corpus,
// and the hint tells the user what to run. The dead proxy is a guard: a
// request to the Hub would fail with a network error, not exit 2.
func TestIndexWithoutTheModelExitsTwo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n\nsome evidence\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runCommand(t, proCLIConfig(t), "index", root, "--yes")
	if code := ExitCode(err); code != 2 {
		t.Fatalf("ExitCode = %d, want 2 (err %v; out %q; stderr %q)", code, err, out, errOut)
	}
	if !strings.Contains(out+errOut, "intfloat/multilingual-e5-small") || !strings.Contains(out+errOut, errModelMissingHint) {
		t.Fatalf("output = %q / %q, want the model and the download hint", out, errOut)
	}
	if _, statErr := os.Stat(filepath.Join(os.Getenv("HOME"), ".kbcli", "model")); !os.IsNotExist(statErr) {
		t.Fatalf("the command downloaded a model: %v", statErr)
	}
}

func TestSearchAndAskWithoutTheModelExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{"search", "a question"},
		{"ask", "a question"},
	} {
		t.Run(args[0], func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			out, errOut, err := runCommand(t, proCLIConfig(t), args...)
			if code := ExitCode(err); code != 2 {
				t.Fatalf("ExitCode = %d, want 2 (err %v; out %q; stderr %q)", code, err, out, errOut)
			}
			if !strings.Contains(out+errOut, errModelMissingHint) {
				t.Fatalf("output = %q / %q, want the download hint", out, errOut)
			}
		})
	}
}

func TestUpdateWithoutTheModelExitsTwo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, errOut, err := runCommand(t, proCLIConfig(t), "update")
	if code := ExitCode(err); code != 2 {
		t.Fatalf("ExitCode = %d, want 2 (err %v; out %q; stderr %q)", code, err, out, errOut)
	}
	if !strings.Contains(out+errOut, errModelMissingHint) {
		t.Fatalf("output = %q / %q, want the download hint", out, errOut)
	}
}

func TestNoCommandSaysItMayDownload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("# A\n\nsome evidence\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.APIKey = ""
	cfg.BaseURL = "http://127.0.0.1:1/v1"
	out, errOut, err := runCommand(t, cfg, "index", root, "--yes")
	if err != nil {
		t.Fatalf("index: %v", err)
	}
	for _, args := range [][]string{
		{"index", root, "--yes"},
		{"reindex", "--dir", root},
		{"search", "evidence", "--dir", root},
		{"--help"},
	} {
		out, errOut, err = runCommand(t, cfg, args...)
		text := out + errOut
		if strings.Contains(text, "first use may download weights") {
			t.Fatalf("%v still says it may download weights: %q", args, text)
		}
		if err != nil && args[0] != "index" {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
