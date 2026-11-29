package embed

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewLocalProvider(t *testing.T) {
	e, err := New(ProviderLocal, "")
	if err != nil {
		t.Fatalf("New(local): %v", err)
	}
	if _, ok := e.(*localEmbedder); !ok {
		t.Fatalf("New(local) = %T, want *localEmbedder", e)
	}
	if got := e.Dim(); got != Dim {
		t.Errorf("Dim() = %d, want %d", got, Dim)
	}
	if got := e.Version(); got != LocalVersion {
		t.Errorf("Version() = %q, want %q", got, LocalVersion)
	}
}

// The local provider ignores modelRef; its version stays the hashing key.
func TestNewLocalProviderIgnoresModelRef(t *testing.T) {
	e, err := New(ProviderLocal, "intfloat/multilingual-e5-small")
	if err != nil {
		t.Fatalf("New(local): %v", err)
	}
	if got := e.Version(); got != LocalVersion {
		t.Errorf("Version() = %q, want %q", got, LocalVersion)
	}
}

func TestNewUnknownProvider(t *testing.T) {
	cases := []string{"", "foo", "LOCAL", "sentence-transformers"}
	for _, provider := range cases {
		t.Run(provider, func(t *testing.T) {
			_, err := New(provider, "")
			if err == nil {
				t.Fatal("New(unknown): want error, got nil")
			}
			if provider != "" && !strings.Contains(err.Error(), provider) {
				t.Errorf("error should name the rejected provider %q, got: %v", provider, err)
			}
			if !strings.Contains(err.Error(), ProviderLocal) || !strings.Contains(err.Error(), ProviderRembed) {
				t.Errorf("error should list valid providers, got: %v", err)
			}
		})
	}
}

func TestResolveRembedRef(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty defaults", "", DefaultRembedRef},
		{"whitespace defaults", "   ", DefaultRembedRef},
		{"trims surrounding space", "  org/name  ", "org/name"},
		{"passes through", "org/name", "org/name"},
		{"keeps hf prefix", "hf:org/name", "hf:org/name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveRembedRef(tc.in); got != tc.want {
				t.Errorf("resolveRembedRef(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRembedVersion(t *testing.T) {
	cases := []struct {
		ref  string
		want string
	}{
		{"org/name", "rembed:org/name#" + RembedDomainVersion},
		{DefaultRembedRef, "rembed:" + DefaultRembedRef + "#" + RembedDomainVersion},
	}
	for _, tc := range cases {
		t.Run(tc.ref, func(t *testing.T) {
			if got := rembedVersion(tc.ref); got != tc.want {
				t.Errorf("rembedVersion(%q) = %q, want %q", tc.ref, got, tc.want)
			}
		})
	}
	// The Embedder's Version() reports the same key derived from the ref.
	e := &rembedEmbedder{version: rembedVersion("org/name")}
	if got := e.Version(); got != "rembed:org/name#"+RembedDomainVersion {
		t.Errorf("Version() = %q, want %q", got, "rembed:org/name#"+RembedDomainVersion)
	}
}

// The rembed branch is selected without touching the network: an invalid local
// ref fails inside rembed.Load (no download), and the error carries the ref.
func TestNewRembedInvalidRefOffline(t *testing.T) {
	t.Setenv("HF_HOME", "")
	t.Setenv("REMBED_CACHE", "")
	ref := filepath.Join(t.TempDir(), "missing-model")
	_, err := New(ProviderRembed, ref)
	if err == nil {
		t.Fatal("New(rembed, invalid ref): want error, got nil")
	}
	if !strings.Contains(err.Error(), ref) {
		t.Errorf("error should carry the model ref %q, got: %v", ref, err)
	}
}

// When REMBED_CACHE is unset, New looks where rembed itself downloads: the
// user cache directory. Before Load existed, newRembed set REMBED_CACHE to
// <user cache dir>/rembed and left rembed to find the model there. The
// directory is the same; what changed is that nothing is written any more.
func TestNewRembedUsesTheUserCacheDir(t *testing.T) {
	isolateHome(t)
	useEmptyExecutableDir(t)
	t.Setenv("REMBED_CACHE", "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatalf("os.UserCacheDir: %v", err)
	}
	dir := filepath.Join(cache, "rembed", "intfloat--multilingual-e5-small")
	plantModel(t, dir)
	rec := recordRembedLoads(t)

	before := envSnapshot()
	if _, err := New(ProviderRembed, ""); !errors.Is(err, errLoadStub) {
		t.Fatalf("New(rembed) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, dir)
	assertEnvUnchanged(t, before)
}

// An already-configured REMBED_CACHE names the cache the model is read from,
// and New leaves the variable exactly as it found it.
func TestNewRembedUsesRembedCache(t *testing.T) {
	isolateHome(t)
	useEmptyExecutableDir(t)
	root := t.TempDir()
	dir := filepath.Join(root, "intfloat--multilingual-e5-small")
	plantModel(t, dir)
	t.Setenv("REMBED_CACHE", root)
	rec := recordRembedLoads(t)

	before := envSnapshot()
	if _, err := New(ProviderRembed, ""); !errors.Is(err, errLoadStub) {
		t.Fatalf("New(rembed) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, dir)
	assertEnvUnchanged(t, before)
}

// A full offline archive ships the pro-tier weights in rembed cache layout
// beside the binary. Load must prefer it over the Hub: the model is read from
// the archive, with downloads disabled, and the environment is not touched.
func TestLoadPrefersOfflineBundle(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	dir := filepath.Join(root, "model", "rembed", "intfloat--multilingual-e5-small")
	plantModel(t, dir)
	useExecutableDir(t, root)
	t.Setenv("REMBED_CACHE", "")
	rec := recordRembedLoads(t)

	before := envSnapshot()
	if _, err := Load(ProviderRembed, DefaultRembedRef, LoadOptions{}); !errors.Is(err, errLoadStub) {
		t.Fatalf("Load(rembed) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, dir)
	assertEnvUnchanged(t, before)
}

// An explicitly configured REMBED_CACHE outranks the bundle, as it always has
// for New: the variable is how an operator points kbcli at a copy of the model
// of their own instead of the one shipped beside the binary.
func TestLoadPrefersRembedCacheOverOfflineBundle(t *testing.T) {
	isolateHome(t)
	bundle := t.TempDir()
	plantModel(t, filepath.Join(bundle, "model", "rembed", "intfloat--multilingual-e5-small"))
	useExecutableDir(t, bundle)
	root := t.TempDir()
	dir := filepath.Join(root, "intfloat--multilingual-e5-small")
	plantModel(t, dir)
	t.Setenv("REMBED_CACHE", root)
	rec := recordRembedLoads(t)

	if _, err := Load(ProviderRembed, DefaultRembedRef, LoadOptions{}); !errors.Is(err, errLoadStub) {
		t.Fatalf("Load(rembed) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, dir)
}

// A partial or unrelated bundle must not be trusted, and an explicit cache
// wins over a bundle.
func TestBundledRembedCacheRejectsIncompleteAndUnsafeRefs(t *testing.T) {
	root := t.TempDir()
	orig := executableDir
	executableDir = func() string { return root }
	t.Cleanup(func() { executableDir = orig })

	if got := bundledRembedCache(DefaultRembedRef); got != "" {
		t.Fatalf("empty bundle = %q, want empty", got)
	}
	dir := filepath.Join(root, "model", "rembed", "intfloat--multilingual-e5-small")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := bundledRembedCache(DefaultRembedRef); got != "" {
		t.Fatalf("config-only bundle = %q, want empty", got)
	}
	for _, ref := range []string{"/absolute/model", "../escape/model", "no-slash", "org/../name"} {
		if got := bundledRembedCache(ref); got != "" {
			t.Errorf("bundledRembedCache(%q) = %q, want empty", ref, got)
		}
	}

	// An explicit cache wins over a bundle, and is left as it was.
	cache := t.TempDir()
	cached := filepath.Join(cache, "intfloat--multilingual-e5-small")
	plantModel(t, cached)
	t.Setenv("REMBED_CACHE", cache)
	rec := recordRembedLoads(t)
	before := envSnapshot()
	if _, err := New(ProviderRembed, DefaultRembedRef); !errors.Is(err, errLoadStub) {
		t.Fatalf("New(rembed) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, cached)
	assertEnvUnchanged(t, before)
}

// The default neural ref must be one rembed actually supports. The offline
// archive and the documented pro tier both depend on this exact model.
func TestDefaultRembedRefIsSupported(t *testing.T) {
	if DefaultRembedRef != "intfloat/multilingual-e5-small" {
		t.Fatalf("DefaultRembedRef = %q, want intfloat/multilingual-e5-small", DefaultRembedRef)
	}
	if !strings.Contains(DefaultRembedRef, "/") || filepath.IsAbs(DefaultRembedRef) {
		t.Fatalf("DefaultRembedRef %q is not a Hub model id", DefaultRembedRef)
	}
}
