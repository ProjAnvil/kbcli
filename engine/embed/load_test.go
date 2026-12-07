package embed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rostamlabs/rembed"
)

// defaultLeaf is the directory name of DefaultRembedRef below a cache root:
// rembed keeps one directory per Hub model id and replaces every "/" by "--".
const defaultLeaf = "intfloat--multilingual-e5-small"

// errLoadStub is what the recording rembed.Load answers with. No test owns
// real weights; a load that fails is enough to see what Load asked for.
var errLoadStub = errors.New("test: rembed.Load stub")

// loadRecorder stands in for rembed.Load and writes down every call.
type loadRecorder struct {
	refs    []string
	workers []int
}

// recordRembedLoads replaces the rembed.Load call for the rest of the test so
// that no weights are ever read or downloaded, and returns what it recorded.
func recordRembedLoads(t *testing.T) *loadRecorder {
	t.Helper()
	rec := &loadRecorder{}
	orig := loadRembedModel
	loadRembedModel = func(ref string, workers int) (*rembed.Embedder, error) {
		rec.refs = append(rec.refs, ref)
		rec.workers = append(rec.workers, workers)
		return nil, errLoadStub
	}
	t.Cleanup(func() { loadRembedModel = orig })
	return rec
}

// assertLoadedFrom fails unless rembed was asked for dir, once, and for
// nothing else.
func (r *loadRecorder) assertLoadedFrom(t *testing.T, dir string) {
	t.Helper()
	if len(r.refs) != 1 || r.refs[0] != dir {
		t.Fatalf("rembed.Load was asked for %q, want exactly one load of %q", r.refs, dir)
	}
}

// assertNotCalled fails if rembed was asked for anything at all.
func (r *loadRecorder) assertNotCalled(t *testing.T) {
	t.Helper()
	if len(r.refs) != 0 {
		t.Fatalf("rembed.Load was asked for %q, want no load at all", r.refs)
	}
}

// envSnapshot copies the process environment so a test can prove that a call
// left it alone.
func envSnapshot() []string {
	return os.Environ()
}

// envDiff returns the names of the variables that were added, removed or
// changed between two snapshots. Values are left out on purpose: a process
// environment can hold secrets, and a test log is no place for them.
func envDiff(before, after []string) []string {
	decode := func(env []string) map[string]string {
		m := make(map[string]string, len(env))
		for _, kv := range env {
			name, value, _ := strings.Cut(kv, "=")
			m[name] = value
		}
		return m
	}
	old, new := decode(before), decode(after)
	var names []string
	for name, value := range new {
		if was, ok := old[name]; !ok || was != value {
			names = append(names, name)
		}
	}
	for name := range old {
		if _, ok := new[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// assertEnvUnchanged fails when the process environment differs from before.
func assertEnvUnchanged(t *testing.T, before []string) {
	t.Helper()
	if names := envDiff(before, envSnapshot()); len(names) != 0 {
		t.Fatalf("the process environment changed: %s", strings.Join(names, ", "))
	}
}

// isolateHome moves the user cache directory, and so every lookup Load makes
// through it, into a temporary directory: no test may read or depend on a
// model under the real home directory.
func isolateHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", "")
}

// useExecutableDir stands in for a host that passes the directory of a
// bundled model beside its binary as LoadOptions.CacheDir. Load itself never
// looks next to the executable any more.
func useExecutableDir(t *testing.T, root string) {
	t.Helper()
	t.Setenv("REMBED_CACHE", filepath.Join(root, "model", "rembed"))
}

// useEmptyExecutableDir points the lookup at an empty directory, so a test
// never sees a real archive beside the test binary.
func useEmptyExecutableDir(t *testing.T) {
	t.Helper()
	t.Setenv("REMBED_CACHE", t.TempDir())
}

// plantFile creates path, and the directories above it, as a small regular
// file.
func plantFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// plantModel lays out what Load treats as a finished model: config.json and
// model.safetensors. The recorder never reads them.
func plantModel(t *testing.T, dir string) {
	t.Helper()
	for _, f := range []string{"config.json", "model.safetensors"} {
		plantFile(t, filepath.Join(dir, f))
	}
}

// Load reads the environment to find out where rembed would look for a model,
// but it must never write it. The old constructor set REMBED_CACHE for the
// library, and a library that edits the process environment changes what every
// other library in the process sees.
func TestLoadNeverMutatesEnvironment(t *testing.T) {
	cacheDir := t.TempDir()
	bundle := t.TempDir()

	cases := []struct {
		name string
		// setup arranges the environment and the files before the snapshot.
		setup func(t *testing.T)
		// run is the call under test, and nothing else.
		run     func(t *testing.T) error
		wantErr error
	}{
		{"local provider", nil, func(t *testing.T) error {
			_, err := Load(context.Background(), ProviderLocal, "", LoadOptions{}, nil)
			return err
		}, nil},
		{"explicit CacheDir", nil, func(t *testing.T) error {
			_, err := Load(context.Background(), ProviderRembed, "", LoadOptions{CacheDir: cacheDir}, nil)
			return err
		}, ErrModelMissing},
		{"REMBED_CACHE set", func(t *testing.T) {
			t.Setenv("REMBED_CACHE", t.TempDir())
		}, func(t *testing.T) error {
			_, err := Load(context.Background(), ProviderRembed, "", LoadOptions{}, nil)
			return err
		}, ErrModelMissing},
		// This is the case the old constructor wrote the variable in.
		{"REMBED_CACHE unset", func(t *testing.T) {
			t.Setenv("REMBED_CACHE", "")
		}, func(t *testing.T) error {
			_, err := Load(context.Background(), ProviderRembed, "", LoadOptions{}, nil)
			return err
		}, ErrModelMissing},
		{"model bundled beside the executable", func(t *testing.T) {
			t.Setenv("REMBED_CACHE", "")
			useExecutableDir(t, bundle)
			plantModel(t, filepath.Join(bundle, "model", "rembed", defaultLeaf))
		}, func(t *testing.T) error {
			_, err := Load(context.Background(), ProviderRembed, "", LoadOptions{}, nil)
			return err
		}, errLoadStub},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateHome(t)
			useEmptyExecutableDir(t)
			if tc.setup != nil {
				tc.setup(t)
			}
			recordRembedLoads(t)

			before := envSnapshot()
			err := tc.run(t)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Load error = %v, want %v", err, tc.wantErr)
			}
			assertEnvUnchanged(t, before)
		})
	}
}

// A model that is not on disk is refused before rembed is asked for anything.
// With downloads disabled that is the rule; and until kbcli has a downloader
// of its own it also holds under an explicit CacheDir, whatever AllowDownload
// says, because rembed would fetch into its own cache instead of that one.
func TestLoadMissingModelIsErrModelMissing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) LoadOptions
	}{
		{"REMBED_CACHE names an empty directory and downloads are off", func(t *testing.T) LoadOptions {
			t.Setenv("REMBED_CACHE", t.TempDir())
			return LoadOptions{}
		}},
		{"CacheDir names an empty directory", func(t *testing.T) LoadOptions {
			return LoadOptions{CacheDir: t.TempDir(), AllowDownload: true}
		}},
		{"CacheDir names a directory that holds config.json only", func(t *testing.T) LoadOptions {
			root := t.TempDir()
			plantFile(t, filepath.Join(root, defaultLeaf, "config.json"))
			return LoadOptions{CacheDir: root, AllowDownload: true}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateHome(t)
			useEmptyExecutableDir(t)
			rec := recordRembedLoads(t)

			if _, err := Load(context.Background(), ProviderRembed, "", tc.setup(t), nil); !errors.Is(err, ErrModelMissing) {
				t.Fatalf("Load error = %v, want ErrModelMissing", err)
			}
			rec.assertNotCalled(t)
		})
	}
}

// DomainVersion is what the engine records and compares before any model is
// loaded, so it has to come from the arguments alone: the same value whether
// the model is in the cache or not, and without asking rembed for anything.
func TestDomainVersionIsStatic(t *testing.T) {
	rec := recordRembedLoads(t)

	cases := []struct {
		name, provider, ref, want string
	}{
		{"local", ProviderLocal, "", "local-v1"},
		{"local ignores the ref", ProviderLocal, "org/name", "local-v1"},
		{"rembed default", ProviderRembed, "", "rembed:intfloat/multilingual-e5-small#v2"},
		{"rembed blank ref is the default", ProviderRembed, "   ", "rembed:intfloat/multilingual-e5-small#v2"},
		{"rembed ref", ProviderRembed, "org/name", "rembed:org/name#v2"},
		{"rembed ref is trimmed", ProviderRembed, " org/name ", "rembed:org/name#v2"},
		{"rembed keeps the hf prefix", ProviderRembed, "hf:org/name", "rembed:hf:org/name#v2"},
		// A remote domain belongs to its descriptor: the width and domain tag
		// are host-supplied, so no static key can be derived from the ref.
		{"remote has no static domain", ProviderRemote, "bge-m3", ""},
		{"unknown provider has none", "sentence-transformers", "", ""},
	}
	states := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"model in the cache", func(t *testing.T) {
			root := t.TempDir()
			plantModel(t, filepath.Join(root, defaultLeaf))
			t.Setenv("REMBED_CACHE", root)
		}},
		{"model absent", func(t *testing.T) {
			t.Setenv("REMBED_CACHE", "")
		}},
	}
	for _, state := range states {
		for _, tc := range cases {
			t.Run(state.name+"/"+tc.name, func(t *testing.T) {
				isolateHome(t)
				useEmptyExecutableDir(t)
				state.setup(t)

				if got := DomainVersion(tc.provider, tc.ref); got != tc.want {
					t.Fatalf("DomainVersion(%q, %q) = %q, want %q", tc.provider, tc.ref, got, tc.want)
				}
			})
		}
	}
	rec.assertNotCalled(t)

	// The key a loaded embedder reports is the one an index header stores.
	local, err := Load(context.Background(), ProviderLocal, "org/name", LoadOptions{}, nil)
	if err != nil {
		t.Fatalf("Load(local): %v", err)
	}
	if got := local.Version(); got != DomainVersion(ProviderLocal, "org/name") {
		t.Fatalf("a loaded local embedder reports %q, DomainVersion says %q", got, DomainVersion(ProviderLocal, "org/name"))
	}
}

// A model that is already on disk is loaded from its directory. rembed never
// touches the network for a directory, so this is what lets a machine that
// holds the model work offline; handed a Hub model id instead, rembed would
// download whatever is missing.
func TestLoadLocalDirDoesNotUseHub(t *testing.T) {
	cases := []struct {
		name  string
		ref   string
		setup func(t *testing.T) (opts LoadOptions, dir string)
	}{
		{"CacheDir", "", func(t *testing.T) (LoadOptions, string) {
			root := t.TempDir()
			dir := filepath.Join(root, defaultLeaf)
			plantModel(t, dir)
			return LoadOptions{CacheDir: root}, dir
		}},
		// rembed stores a Hub model id under its name without the hf: prefix.
		{"CacheDir and an hf: ref", "hf:org/name", func(t *testing.T) (LoadOptions, string) {
			root := t.TempDir()
			dir := filepath.Join(root, "org--name")
			plantModel(t, dir)
			return LoadOptions{CacheDir: root}, dir
		}},
		{"REMBED_CACHE", "", func(t *testing.T) (LoadOptions, string) {
			root := t.TempDir()
			dir := filepath.Join(root, defaultLeaf)
			plantModel(t, dir)
			t.Setenv("REMBED_CACHE", root)
			// Downloads are allowed here, as they are for New: a model that is
			// present is still loaded, not fetched.
			return LoadOptions{AllowDownload: true}, dir
		}},
		{"the user cache directory", "", func(t *testing.T) (LoadOptions, string) {
			t.Setenv("REMBED_CACHE", "")
			cache, err := os.UserCacheDir()
			if err != nil {
				t.Fatalf("os.UserCacheDir: %v", err)
			}
			dir := filepath.Join(cache, "rembed", defaultLeaf)
			plantModel(t, dir)
			return LoadOptions{}, dir
		}},
		{"a bundle passed by the host", "", func(t *testing.T) (LoadOptions, string) {
			t.Setenv("REMBED_CACHE", "")
			root := t.TempDir()
			dir := filepath.Join(root, "model", "rembed", defaultLeaf)
			plantModel(t, dir)
			return LoadOptions{CacheDir: filepath.Join(root, "model", "rembed")}, dir
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateHome(t)
			useEmptyExecutableDir(t)
			rec := recordRembedLoads(t)
			opts, dir := tc.setup(t)

			if _, err := Load(context.Background(), ProviderRembed, tc.ref, opts, nil); !errors.Is(err, errLoadStub) {
				t.Fatalf("Load(rembed) error = %v, want the stub's error: the model was not loaded from %q", err, dir)
			}
			rec.assertLoadedFrom(t, dir)
		})
	}
}

// A model ref that names a directory is loaded from that directory, as rembed
// has always done for New. No cache is consulted and no download is involved,
// so it works with downloads disabled.
func TestLoadReadsAModelDirectory(t *testing.T) {
	dir := t.TempDir()
	rec := recordRembedLoads(t)

	if _, err := Load(context.Background(), ProviderRembed, dir, LoadOptions{CacheDir: t.TempDir()}, nil); !errors.Is(err, errLoadStub) {
		t.Fatalf("Load(rembed, directory) error = %v, want the stub's error", err)
	}
	rec.assertLoadedFrom(t, dir)
}

// Downloads are allowed only when the host injects a downloader. Without one
// a missing model is refused, and no Hub model id is ever handed to rembed.
func TestLoadNeverCallsTheHubForm(t *testing.T) {
	cases := []struct{ name, ref string }{
		{"default ref", ""},
		{"model id", "org/name"},
		{"hf-prefixed id", "hf:org/name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateHome(t)
			useEmptyExecutableDir(t)
			rec := recordRembedLoads(t)

			if _, err := Load(context.Background(), ProviderRembed, tc.ref,
				LoadOptions{AllowDownload: true}, nil); !errors.Is(err, ErrModelMissing) {
				t.Fatalf("Load(rembed) error = %v, want ErrModelMissing", err)
			}
			rec.assertNotCalled(t)
		})
	}
}

// With a host downloader, the files land under CacheDir and rembed is pointed
// at that directory. The progress callback sees the downloader's checkpoints.
func TestLoadDownloadsIntoCacheDir(t *testing.T) {
	isolateHome(t)
	useEmptyExecutableDir(t)
	rec := recordRembedLoads(t)
	cache := t.TempDir()
	wantDir := filepath.Join(cache, defaultLeaf)
	var fetchedID, fetchedDir string
	var reports []Progress
	fetch := func(_ context.Context, modelID, dir string, progress func(Progress)) error {
		fetchedID, fetchedDir = modelID, dir
		plantModel(t, dir)
		progress(Progress{File: "model.safetensors", Downloaded: 6, Total: 6, FilesDone: 6, FilesTotal: 6})
		return nil
	}

	_, err := Load(context.Background(), ProviderRembed, "", LoadOptions{
		CacheDir: cache, AllowDownload: true, Fetch: fetch,
	}, func(p Progress) { reports = append(reports, p) })
	if !errors.Is(err, errLoadStub) {
		t.Fatalf("Load(rembed) error = %v, want the stub's error", err)
	}
	if fetchedID != DefaultRembedRef || fetchedDir != wantDir {
		t.Fatalf("fetch = (%q, %q), want (%q, %q)", fetchedID, fetchedDir, DefaultRembedRef, wantDir)
	}
	rec.assertLoadedFrom(t, wantDir)
	if len(reports) != 1 || reports[0].FilesTotal != 6 || reports[0].Downloaded != 6 {
		t.Fatalf("progress = %+v, want one completed report of six files", reports)
	}
}

// Only a Hub model id has a directory in a cache. A path, or an id containing
// "..", is never looked up under a cache root, so a crafted ref cannot make
// Load open a directory of someone else's choosing. The files are laid out
// where a naive join would look, which is the only way the refusal shows:
// without them an unchecked join finds nothing and looks like a refusal too.
func TestLoadDoesNotLookUpARefThatIsNotAModelID(t *testing.T) {
	isolateHome(t)
	refs := []string{
		"../escape/model",
		"no-slash",
		"org/../name",
		filepath.Join(t.TempDir(), "absolute", "model"),
	}
	// The files go under an explicit cache root and under the bundled one.
	cacheDir := t.TempDir()
	bundle := t.TempDir()
	for _, ref := range refs {
		plantModel(t, filepath.Join(cacheDir, naiveLeaf(ref)))
		plantModel(t, filepath.Join(bundle, "model", "rembed", naiveLeaf(ref)))
	}
	t.Setenv("REMBED_CACHE", "")
	rec := recordRembedLoads(t)

	for _, ref := range refs {
		for _, opts := range []LoadOptions{{CacheDir: cacheDir}, {}} {
			if _, err := Load(context.Background(), ProviderRembed, ref, opts, nil); !errors.Is(err, ErrModelMissing) {
				t.Errorf("Load(rembed, %q, CacheDir %q) error = %v, want ErrModelMissing", ref, opts.CacheDir, err)
			}
		}
	}
	rec.assertNotCalled(t)
}

// naiveLeaf is the cache directory name a model ref would get if every "/"
// were replaced and nothing else were checked.
func naiveLeaf(ref string) string {
	return strings.ReplaceAll(ref, "/", "--")
}

// Workers caps the CPU one embedding call uses. Load hands it to rembed
// unchanged, and zero stays zero so that rembed keeps its own default.
func TestLoadPassesWorkersToRembed(t *testing.T) {
	root := t.TempDir()
	plantModel(t, filepath.Join(root, defaultLeaf))
	rec := recordRembedLoads(t)

	for _, workers := range []int{0, 4} {
		if _, err := Load(context.Background(), ProviderRembed, "", LoadOptions{CacheDir: root, Workers: workers}, nil); !errors.Is(err, errLoadStub) {
			t.Fatalf("Load(rembed, Workers %d) error = %v, want the stub's error", workers, err)
		}
		if got := rec.workers[len(rec.workers)-1]; got != workers {
			t.Errorf("rembed.Load was asked for %d workers, want %d", got, workers)
		}
	}
}

// The engine maps this sentinel to MODEL_UNSUPPORTED, so a provider Load does
// not know must carry it, and must not be mistaken for a missing model.
func TestLoadUnknownProviderIsErrModelUnsupported(t *testing.T) {
	rec := recordRembedLoads(t)

	for _, provider := range []string{"", "foo", "LOCAL"} {
		_, err := Load(context.Background(), provider, "", LoadOptions{AllowDownload: true}, nil)
		if !errors.Is(err, ErrModelUnsupported) {
			t.Errorf("Load(%q) error = %v, want ErrModelUnsupported", provider, err)
		}
		if errors.Is(err, ErrModelMissing) {
			t.Errorf("Load(%q) error = %v, must not look like a missing model", provider, err)
		}
	}
	rec.assertNotCalled(t)
}
