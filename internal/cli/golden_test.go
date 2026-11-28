package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
)

// TestCliOutputGolden is a characterization anchor. It pins the exact text
// four commands print today, so later work on the engine API can prove the CLI
// output did not move. The goldens hold the whole output of each command. Only
// two values are masked, the temporary corpus root and the elapsed time, and
// the comparison is byte-exact: spinner frames and the carriage returns that
// overwrite them are part of the golden.
//
// There is no update mode on purpose. A changed golden is a behaviour change
// that has to be read by a person, not regenerated.

const (
	// goldenCorpusDir is the corpus every case indexes: three short Markdown
	// files with disjoint vocabulary, one of them in Chinese.
	goldenCorpusDir = "testdata/corpus"
	// goldenDir holds one <name>.golden file per case.
	goldenDir = "testdata/golden"
	// goldenDirArg stands in for the fresh corpus copy in an argument list.
	goldenDirArg = "<dir>"
	// goldenDirMask replaces that copy's path in the captured output.
	goldenDirMask = "<dir>"
	// goldenElapsedMask replaces the whole "elapsed:" line.
	goldenElapsedMask = "elapsed: <elapsed>"
	// goldenModelEndpoint is the default chat endpoint, and the only host a
	// language model call from these commands could go to.
	goldenModelEndpoint = "https://api.openai.com/v1/chat/completions"
	// goldenDeadProxy is a local port nothing listens on.
	goldenDeadProxy = "http://127.0.0.1:1"
)

// goldenElapsedLine matches the duration line "kbcli index" prints last.
var goldenElapsedLine = regexp.MustCompile(`(?m)^elapsed: .*$`)

func TestCliOutputGolden(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		// A fresh corpus copy is indexed: the preflight report, the progress
		// line, the chunk count and the index path are all pinned.
		{name: "index", args: []string{"index", goldenDirArg, "--yes"}},
		// The three remaining commands need the copy's index, so --dir points
		// them at it. "update" also takes the copy as its target; the index
		// was just built from the same bytes, so nothing has changed.
		{name: "reindex", args: []string{"reindex", "--dir", goldenDirArg}},
		{name: "search", args: []string{"search", "retry backoff", "--top-k", "2", "--dir", goldenDirArg}},
		{name: "update", args: []string{"update", goldenDirArg, "--dir", goldenDirArg}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runGolden(t, tc.name, tc.args...)
		})
	}
}

// runGolden runs one CLI case and compares its whole output with
// testdata/golden/<name>.golden. It returns the masked output.
func runGolden(t *testing.T, name string, args ...string) string {
	t.Helper()
	got := captureGolden(t, args...)

	want, err := os.ReadFile(filepath.Join(goldenDir, name+".golden"))
	if err != nil {
		t.Fatalf("%s: read the golden: %v", name, err)
	}
	if got != string(want) {
		t.Fatalf("%s: the CLI output differs from the golden.\n--- golden ---\n%s\n--- got ---\n%s",
			name, showControl(string(want)), showControl(got))
	}
	return got
}

// captureGolden runs args through a fresh root command and returns the masked
// output. Every call gets its own isolated environment and its own fresh copy
// of the corpus; a "<dir>" argument is replaced with that copy's path. Every
// command except "index" needs an existing index, so the copy is indexed first
// with "index <dir> --yes". That setup output is not compared here; the
// "index" golden is the same command's output.
func captureGolden(t *testing.T, args ...string) string {
	t.Helper()
	goldenEnv(t)

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(goldenCorpusDir)); err != nil {
		t.Fatalf("copy %s: %v", goldenCorpusDir, err)
	}
	cfg := goldenConfig()
	if args[0] != "index" {
		if out, err := runCmd(t, cfg, "index", dir, "--yes"); err != nil {
			t.Fatalf("index the golden corpus: %v\n%s", err, showControl(out))
		}
	}

	expanded := make([]string, len(args))
	for i, a := range args {
		if a == goldenDirArg {
			a = dir
		}
		expanded[i] = a
	}
	out, err := runCmd(t, cfg, expanded...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, showControl(out))
	}

	masked := maskGolden(dir, out)
	// The two masks above are the only normalization allowed, so make sure no
	// other machine-specific path reached the output.
	for _, path := range []string{os.Getenv("HOME"), os.TempDir()} {
		if path != "" && strings.Contains(masked, path) {
			t.Fatalf("%v: the output still names %q after masking:\n%s", args, path, showControl(masked))
		}
	}
	return masked
}

// goldenConfig returns the configuration every case runs with. Condensing and
// query translation are switched off so retrieval makes no language model
// call.
//
// The translation switch alone is not what keeps "search" offline: the default
// lite profile forces query_translation back to "auto" whenever the app and the
// retriever normalize their configuration. The search case stays offline
// because its query is English and the corpus is detected as English (two
// English chunks against one Chinese), which closes the translation gate. A
// corpus detected as another language would attempt a translation through the
// model; goldenEnv's dead proxy is what stops that from reaching the network.
func goldenConfig() *config.Config {
	cfg := config.Default()
	cfg.QueryTranslation = config.QueryTranslationOff
	cfg.CondenseEnabled = false
	return cfg
}

// goldenEnv isolates a case from this machine and from the network. HOME is a
// fresh temporary directory, so nothing under ~/.kbcli is read or written, and
// KBCLI_INDEX is cleared so the environment cannot select an index.
//
// HTTPS_PROXY points at a local port nothing listens on, so a language model
// call cannot leave the machine. NO_PROXY is cleared because an ambient
// exemption would route around the proxy. Go reads the proxy environment once
// per process, so the guard is checked before it is relied on: if an earlier
// test in this binary already made an HTTP request, the check fails here
// instead of leaving the case unguarded.
func goldenEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	t.Setenv("HTTPS_PROXY", goldenDeadProxy)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	req, err := http.NewRequest(http.MethodPost, goldenModelEndpoint, nil)
	if err != nil {
		t.Fatalf("build the probe request: %v", err)
	}
	proxy, err := http.ProxyFromEnvironment(req)
	if err != nil {
		t.Fatalf("resolve the proxy for %s: %v", goldenModelEndpoint, err)
	}
	if proxy == nil || proxy.String() != goldenDeadProxy {
		t.Fatalf("the dead proxy is not in effect for %s: got %v, want %s", goldenModelEndpoint, proxy, goldenDeadProxy)
	}
}

// maskGolden replaces the two values that differ from run to run: the
// temporary corpus root and the "elapsed:" line. Everything else is kept.
func maskGolden(dir, out string) string {
	out = strings.ReplaceAll(out, dir, goldenDirMask)
	return goldenElapsedLine.ReplaceAllString(out, goldenElapsedMask)
}

// showControl renders captured output for a failure message, making the
// carriage returns that overwrite the progress line visible.
func showControl(s string) string {
	return strings.ReplaceAll(s, "\r", `\r`)
}
