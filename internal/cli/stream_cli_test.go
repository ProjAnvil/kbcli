package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
)

// setDeadProxyEnv pins the process-level proxy cache before these commands
// reach a model. Go reads the proxy environment once per process, and the
// golden tests assert the dead proxy is in effect, so every test here must
// fix the same value. The failed model call is what drives the fallback paths.
func setDeadProxyEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
}

func TestAnswerStreamWritesEveryDelta(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onDelta("Hel")
	s.onDelta("lo ")
	s.onDelta("world")
	s.finish("Hello world")

	if got := buf.String(); got != "Hello world\n" {
		t.Fatalf("output = %q, want %q", got, "Hello world\n")
	}
	if s.deltas != 3 {
		t.Fatalf("deltas = %d, want 3", s.deltas)
	}
}

func TestAnswerStreamDropsPreambleOnReset(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onDelta("Let me look")
	s.onReset()
	s.onDelta("The answer")
	s.finish("The answer")

	// A pipe cannot erase the preamble, so a reset separates it with a newline.
	if got := buf.String(); got != "Let me look\nThe answer\n" {
		t.Fatalf("output = %q, want %q", got, "Let me look\nThe answer\n")
	}
	if live := s.live.String(); live != "The answer" {
		t.Fatalf("live text = %q, want the final round only", live)
	}
}

func TestAnswerStreamFinishesWithoutDeltas(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.finish("plain answer")
	if got := buf.String(); got != "plain answer\n" {
		t.Fatalf("output = %q, want %q", got, "plain answer\n")
	}
}

func TestAnswerStreamRepairsAShortTail(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onDelta("part")
	s.finish("partial answer")
	if got := buf.String(); got != "partial answer\n" {
		t.Fatalf("output = %q, want %q", got, "partial answer\n")
	}
}

// TestAskStreamsByDefaultAndNoStreamMatches checks the headless command
// streams its answer in text mode and that --no-stream prints the same text.
// An unreachable model makes the engine take its deterministic fallback, so
// the test also covers a fallback route.
func TestAskStreamsByDefaultAndNoStreamMatches(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")

	streamed, err := runCmd(t, cfg, "ask", "what is the retry policy?", "--dir", dir)
	if err != nil {
		t.Fatalf("ask: %v\n%s", err, streamed)
	}
	plain, err := runCmd(t, cfg, "ask", "what is the retry policy?", "--no-stream", "--dir", dir)
	if err != nil {
		t.Fatalf("ask --no-stream: %v\n%s", err, plain)
	}
	if streamed != plain {
		t.Fatalf("streamed = %q, --no-stream = %q", streamed, plain)
	}
	if !strings.Contains(streamed, "LLM unavailable") {
		t.Fatalf("the fallback answer was not streamed: %q", streamed)
	}
	if !strings.HasSuffix(streamed, "\n") {
		t.Fatalf("the streamed answer has no final newline: %q", streamed)
	}
}

// TestAskSeveralDirsStreams checks the multi-knowledge-base path uses the
// same stream as the single-directory path.
func TestAskSeveralDirsStreams(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")
	code := multiKBDir(t, cfg, "code", "The retry policy backs off exponentially.")
	args := []string{"--dir", docs, "--dir", code}

	streamed, err := runCmd(t, cfg, append([]string{"ask", "what is the retry policy?"}, args...)...)
	if err != nil {
		t.Fatalf("ask over two dirs: %v\n%s", err, streamed)
	}
	plain, err := runCmd(t, cfg, append([]string{"ask", "what is the retry policy?", "--no-stream"}, args...)...)
	if err != nil {
		t.Fatalf("ask --no-stream over two dirs: %v\n%s", err, plain)
	}
	if streamed != plain {
		t.Fatalf("streamed = %q, --no-stream = %q", streamed, plain)
	}
}

// TestAskJSONStaysOneEnvelope checks --json writes one object and never
// streams partial text to stdout.
func TestAskJSONStaysOneEnvelope(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")

	out, err := runCmd(t, cfg, "ask", "what is the retry policy?", "--json", "--dir", dir)
	if err != nil {
		t.Fatalf("ask --json: %v\n%s", err, out)
	}
	var payload askResult
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("ask --json is not one envelope: %v\n%s", err, out)
	}
	if payload.Answer == "" {
		t.Fatal("ask --json returned an empty answer")
	}
}

func TestAnswerStreamIgnoresEmptyDelta(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onDelta("")
	if s.delivered || s.deltas != 0 || buf.Len() != 0 {
		t.Fatal("an empty delta must not start a live answer")
	}
	s.finish("plain answer")
	if got := buf.String(); got != "plain answer\n" {
		t.Fatalf("output = %q, want %q", got, "plain answer\n")
	}
}

func TestAnswerStreamResetWithoutDelivery(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onReset()
	if buf.Len() != 0 {
		t.Fatalf("a reset with no delivered text wrote %q", buf.String())
	}
}

func TestAnswerStreamTerminalResetClearsLine(t *testing.T) {
	var buf bytes.Buffer
	s := &answerStream{w: &buf, terminal: true}
	s.onDelta("preamble")
	s.onReset()
	s.onDelta("answer")
	s.finish("answer")
	if got := buf.String(); !strings.Contains(got, "\r\033[2K") {
		t.Fatalf("output %q has no ANSI line erase", got)
	}
	if live := s.live.String(); live != "answer" {
		t.Fatalf("live text = %q, want the final round", live)
	}
}

func TestAnswerStreamReplacesDifferentAnswer(t *testing.T) {
	var buf bytes.Buffer
	s := newAnswerStream(&buf)
	s.onDelta("stale")
	s.finish("fresh answer")
	if got := buf.String(); !strings.Contains(got, "fresh answer") {
		t.Fatalf("output %q does not contain the reported answer", got)
	}
}

func TestIsTerminalWriter(t *testing.T) {
	if isTerminalWriter(&bytes.Buffer{}) {
		t.Fatal("a bytes.Buffer is not a terminal")
	}
	f, err := os.CreateTemp(t.TempDir(), "plain")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminalWriter(f) {
		t.Fatal("a regular file is not a terminal")
	}
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	if !isTerminalWriter(devNull) {
		t.Fatal("a character device must be treated as a terminal")
	}
}

func TestAskExitCodeMapsFailures(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errors.New("retrieve evidence failed"), 5},
		{errors.New("reindex required"), 5},
		{errors.New("completion failed"), 4},
		{errors.New("chat model unavailable"), 4},
		{errors.New("LLM timeout"), 4},
		{errors.New("unknown"), 4},
	}
	for _, tc := range cases {
		if got := askExitCode(tc.err); got != tc.want {
			t.Errorf("askExitCode(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestAskExplainWritesDiagnostics(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")

	out, err := runCmd(t, cfg, "ask", "what is the retry policy?", "--dir", dir, "--explain")
	if err != nil {
		t.Fatalf("ask --explain: %v\n%s", err, out)
	}
	for _, want := range []string{"profile=", "intent=", "#1 score="} {
		if !strings.Contains(out, want) {
			t.Fatalf("ask --explain output has no %q: %q", want, out)
		}
	}
}

func TestAskWithoutIndexFails(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"

	if out, err := runCmd(t, cfg, "ask", "q", "--dir", t.TempDir()); err == nil {
		t.Fatalf("ask without an index succeeded: %q", out)
	}
}

func TestAskManyWithBadDirFails(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	docs := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")

	out, err := runCmd(t, cfg, "ask", "q", "--dir", docs, "--dir", t.TempDir())
	if err == nil {
		t.Fatalf("ask with an unindexed directory succeeded: %q", out)
	}
}

// TestAskPropagatesContextCancellation checks the single-KB streaming path
// reports an error instead of printing a partial answer when the caller
// cancels the request before the engine answers.
func TestAskPropagatesContextCancellation(t *testing.T) {
	setDeadProxyEnv(t)
	t.Setenv("HOME", t.TempDir())
	cfg := config.Default()
	cfg.BaseURL = "http://127.0.0.1:1"
	dir := multiKBDir(t, cfg, "docs", "The retry policy waits 200 milliseconds.")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	root := NewRootCmd(cfg, "test")
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetContext(ctx)
	root.SetArgs([]string{"ask", "what is the retry policy?", "--dir", dir})
	if err := root.Execute(); err == nil {
		t.Fatalf("ask succeeded with a canceled context: %q", buf.String())
	}
	if strings.Contains(buf.String(), "LLM unavailable") {
		t.Fatalf("a canceled request printed a fallback answer: %q", buf.String())
	}
}
