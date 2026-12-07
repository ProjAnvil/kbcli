package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/ProjAnvil/kbcli/internal/config"
)

var errProbeRefused = errors.New("endpoint refused the request")

func errUnknownProbeKind(kind string) error {
	return fmt.Errorf("app: unknown remote test kind %q (want embed or rerank)", kind)
}

// stubTestRemote keeps the CLI tests offline. The real probe is exercised with
// an HTTP server in internal/app/probe_test.go.
func stubTestRemote(t *testing.T, fn func(context.Context, *config.Config, string) (string, error)) {
	t.Helper()
	old := testRemote
	testRemote = fn
	t.Cleanup(func() { testRemote = old })
}

func TestConfigTestEmbedPrintsProbeStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	var gotKind string
	stubTestRemote(t, func(_ context.Context, _ *config.Config, kind string) (string, error) {
		gotKind = kind
		return "embed: ok (6 dims, 1 ms)", nil
	})

	out, err := runCmd(t, config.Default(), "config", "test", "embed")
	if err != nil {
		t.Fatalf("config test embed: %v\n%s", err, out)
	}
	if gotKind != "embed" {
		t.Fatalf("probe kind = %q, want embed", gotKind)
	}
	if !strings.Contains(out, "embed: ok (6 dims, 1 ms)") {
		t.Fatalf("output = %q, want the probe status", out)
	}
}

func TestConfigTestRerankPrintsProbeStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KBCLI_INDEX", "")
	var gotKind string
	stubTestRemote(t, func(_ context.Context, _ *config.Config, kind string) (string, error) {
		gotKind = kind
		return "rerank: ok (2 documents, 1 ms)", nil
	})

	out, err := runCmd(t, config.Default(), "config", "test", "rerank")
	if err != nil {
		t.Fatalf("config test rerank: %v\n%s", err, out)
	}
	if gotKind != "rerank" {
		t.Fatalf("probe kind = %q, want rerank", gotKind)
	}
	if !strings.Contains(out, "rerank: ok (2 documents, 1 ms)") {
		t.Fatalf("output = %q, want the probe status", out)
	}
}

func TestConfigTestRejectsUnknownKind(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubTestRemote(t, func(_ context.Context, _ *config.Config, kind string) (string, error) {
		return "", errUnknownProbeKind(kind)
	})
	out, err := runCmd(t, config.Default(), "config", "test", "download")
	if err == nil {
		t.Fatalf("config test accepted an unknown kind: %s", out)
	}
	if !strings.Contains(err.Error(), "unknown remote test kind") {
		t.Fatalf("error = %v, want an unknown-kind reason from the probe", err)
	}
}

func TestConfigTestPropagatesProbeError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubTestRemote(t, func(context.Context, *config.Config, string) (string, error) {
		return "", errProbeRefused
	})
	out, err := runCmd(t, config.Default(), "config", "test", "embed")
	if err == nil {
		t.Fatalf("config test hid the probe error: %s", out)
	}
	if !strings.Contains(err.Error(), "endpoint refused") {
		t.Fatalf("error = %v, want the probe failure", err)
	}
}

func TestConfigTestWritesNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KBCLI_INDEX", "")
	stubTestRemote(t, func(context.Context, *config.Config, string) (string, error) {
		return "embed: ok", nil
	})

	if out, err := runCmd(t, config.Default(), "config", "test", "embed"); err != nil {
		t.Fatalf("config test embed: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("read HOME: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("config test created %d entries under HOME, want none", len(entries))
	}
}

// A failing "config test rerank" must name the command and keep the typed,
// actionable timeout text. A bare engine error gives no context.
func TestConfigTestRerankErrorNamesTheCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubTestRemote(t, func(context.Context, *config.Config, string) (string, error) {
		return "", &retrieval.RerankError{
			Failure: retrieval.RerankFailureTimeout,
			Timeout: 15 * time.Second,
		}
	})
	_, err := runCmd(t, config.Default(), "config", "test", "rerank")
	if err == nil {
		t.Fatal("config test hid the rerank failure")
	}
	msg := err.Error()
	for _, want := range []string{"config test rerank", "timed out", "rerank_timeout_seconds"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want %q", msg, want)
		}
	}
}

// The classified HTTP advice must survive into the CLI error, so a 401
// tells the user which setting to fix.
func TestConfigTestRerankShowsHTTPAdvice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stubTestRemote(t, func(context.Context, *config.Config, string) (string, error) {
		return "", &retrieval.RerankError{
			Failure: retrieval.RerankFailureHTTP,
			Status:  401,
			Detail:  "check rerank_api_key",
		}
	})
	_, err := runCmd(t, config.Default(), "config", "test", "rerank")
	if err == nil {
		t.Fatal("config test hid the HTTP failure")
	}
	msg := err.Error()
	for _, want := range []string{"config test rerank", "HTTP 401", "rerank_api_key"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want %q", msg, want)
		}
	}
}
