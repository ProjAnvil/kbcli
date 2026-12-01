package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

func TestOpenAppliesDefaults(t *testing.T) {
	t.Run("zero options take the defaults", func(t *testing.T) {
		want := Options{Workers: runtime.GOMAXPROCS(0), MaxOpenKBs: 8, IndexSlots: 1}
		if got := mustOpen(t, Options{}).opts; !reflect.DeepEqual(got, want) {
			t.Errorf("Open(Options{}) keeps %+v, want %+v", got, want)
		}
	})
	t.Run("explicit options are kept", func(t *testing.T) {
		want := Options{CacheDir: "/models", Workers: 3, MaxOpenKBs: 2, IndexSlots: 4, AllowDownload: true}
		if got := mustOpen(t, want).opts; !reflect.DeepEqual(got, want) {
			t.Errorf("Open(%+v) keeps %+v, want the options as given", want, got)
		}
	})
}

func TestEmbedderPassesOptionsToTheLoader(t *testing.T) {
	tests := []struct {
		name     string
		opts     Options
		provider string
		model    string
		want     embed.LoadOptions
	}{
		{
			name:     "the defaults",
			opts:     Options{},
			provider: embed.ProviderLocal,
			want:     embed.LoadOptions{Workers: runtime.GOMAXPROCS(0)},
		},
		{
			name:     "every option",
			opts:     Options{CacheDir: "/models", Workers: 2, AllowDownload: true},
			provider: embed.ProviderRembed,
			model:    "org/name",
			want:     embed.LoadOptions{CacheDir: "/models", Workers: 2, AllowDownload: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := stubLoader(t, nil)
			e := mustOpen(t, tt.opts)
			if _, _, err := e.embedder(tt.provider, tt.model); err != nil {
				t.Fatalf("embedder(%q, %q): %v", tt.provider, tt.model, err)
			}
			call := loader.call(t, 0)
			if call.provider != tt.provider || call.model != tt.model {
				t.Errorf("the loader was asked for provider %q and model %q, want %q and %q",
					call.provider, call.model, tt.provider, tt.model)
			}
			if !reflect.DeepEqual(call.opts, tt.want) {
				t.Errorf("the loader received %+v, want %+v", call.opts, tt.want)
			}
		})
	}
}

func TestEmbedderLoadsAKeyOnce(t *testing.T) {
	t.Run("one call after the other", func(t *testing.T) {
		loader := stubLoader(t, nil)
		e := mustOpen(t, Options{})
		first, _, err := e.embedder(embed.ProviderLocal, "")
		if err != nil {
			t.Fatalf("first embedder(local): %v", err)
		}
		second, _, err := e.embedder(embed.ProviderLocal, "")
		if err != nil {
			t.Fatalf("second embedder(local): %v", err)
		}
		if got := loader.count(); got != 1 {
			t.Errorf("the loader was called %d times for one key, want 1", got)
		}
		if first != second {
			t.Errorf("the second call returned another embedder, want the one already loaded")
		}
	})

	t.Run("another key is another load", func(t *testing.T) {
		loader := stubLoader(t, nil)
		e := mustOpen(t, Options{})
		local, _, err := e.embedder(embed.ProviderLocal, "")
		if err != nil {
			t.Fatalf("embedder(local): %v", err)
		}
		neural, _, err := e.embedder(embed.ProviderRembed, "org/name")
		if err != nil {
			t.Fatalf("embedder(rembed, org/name): %v", err)
		}
		if got := loader.count(); got != 2 {
			t.Errorf("the loader was called %d times for two keys, want 2", got)
		}
		if local == neural {
			t.Errorf("two keys got one embedder, want one each")
		}
	})

	t.Run("the local provider whatever model ref is passed", func(t *testing.T) {
		// The hash embedder has no model, so a ref passed with it is not part
		// of the key (ruling P57).
		loader := stubLoader(t, nil)
		e := mustOpen(t, Options{})
		withRef, _, err := e.embedder(embed.ProviderLocal, "x")
		if err != nil {
			t.Fatalf("embedder(local, x): %v", err)
		}
		withoutRef, _, err := e.embedder(embed.ProviderLocal, "")
		if err != nil {
			t.Fatalf(`embedder(local, ""): %v`, err)
		}
		if withRef != withoutRef {
			t.Errorf(`embedder(local, "x") and embedder(local, "") returned different embedders, want one`)
		}
		if got := loader.count(); got != 1 {
			t.Errorf("the loader was called %d times for the local provider, want 1", got)
		}
		if got := e.Models(); len(got) != 1 {
			t.Errorf("Models() = %+v, want one entry", got)
		}
	})

	t.Run("many callers at once", func(t *testing.T) {
		// The load stays open long enough for every caller to ask for the key.
		// Callers that do not wait for one another would each load the model.
		loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
			time.Sleep(20 * time.Millisecond)
			return newTrackedEmbedder(), nil
		})
		e := mustOpen(t, Options{})
		const callers = 8
		start := make(chan struct{})
		results := make(chan embed.Embedder, callers)
		errs := make(chan error, callers)
		var wg sync.WaitGroup
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				emb, _, err := e.embedder(embed.ProviderLocal, "")
				results <- emb
				errs <- err
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("embedder(local) = %v, want no error", err)
			}
		}
		var first embed.Embedder
		for emb := range results {
			if first == nil {
				first = emb
			} else if emb != first {
				t.Errorf("callers that asked for one key got different embedders, want one")
			}
		}
		if got := loader.count(); got != 1 {
			t.Errorf("the loader was called %d times for one key that %d callers asked for at once, want 1", got, callers)
		}
	})
}

func TestEmbedderMapsLoadErrors(t *testing.T) {
	missing := fmt.Errorf("%w: org/name is not in /models/org--name", embed.ErrModelMissing)
	unsupported := fmt.Errorf(`embed: unknown provider "x" (valid providers: "local", "rembed"): %w`, embed.ErrModelUnsupported)
	corrupt := errors.New(`embed: load rembed model "org/name": corrupt weights`)
	tests := []struct {
		name  string
		load  error
		want  Code
		cause error // the loader's error, which the returned error must still match
	}{
		{"a model that is missing", missing, CodeProfileUnsupported, embed.ErrModelMissing},
		{"an embedder or model that cannot be used", unsupported, CodeModelUnsupported, embed.ErrModelUnsupported},
		{"any other failure to load", corrupt, CodeModelUnavailable, corrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			attempts := 0
			stubLoader(t, func(call loadCall) (embed.Embedder, error) {
				attempts++
				if attempts == 1 {
					return nil, tt.load
				}
				return newTrackedEmbedder(), nil
			})
			e := mustOpen(t, Options{})
			emb, info, err := e.embedder(embed.ProviderRembed, "org/name")
			if emb != nil || info != (ModelInfo{}) {
				t.Errorf("a failed load returned the embedder %v and the model %+v, want neither", emb, info)
			}
			got := assertError(t, err, tt.want, "")
			if got.Stage != "" {
				t.Errorf("the error names the stage %q, want none (error: %v)", got.Stage, err)
			}
			if !errors.Is(got, tt.cause) {
				t.Errorf("errors.Is(error, the loader's error) = false, want true (error: %v)", got)
			}
			if models := e.Models(); len(models) != 0 {
				t.Errorf("a failed load left %+v in Models(), want no entry", models)
			}

			// A failure is not cached: the next call asks the loader again.
			if _, _, err := e.embedder(embed.ProviderRembed, "org/name"); err != nil {
				t.Fatalf("embedder(rembed, org/name) after the failure: %v", err)
			}
			if got := attempts; got != 2 {
				t.Errorf("the loader was called %d times in all, want 2: the failure was not cached", got)
			}
			if models := e.Models(); len(models) != 1 {
				t.Errorf("Models() after the second call = %+v, want one entry", models)
			}
		})
	}
}

func TestEmbedderRejectsUnknownProvider(t *testing.T) {
	// The real loader, not a fake: what an unknown provider gets must not
	// depend on what a test's loader accepts (ruling P44).
	e := mustOpen(t, Options{})
	emb, _, err := e.embedder("no-such-provider", "")
	if emb != nil {
		t.Errorf("embedder(no-such-provider) returned %v, want none", emb)
	}
	got := assertError(t, err, CodeModelUnsupported, "")
	if !errors.Is(got, embed.ErrModelUnsupported) {
		t.Errorf("errors.Is(error, embed.ErrModelUnsupported) = false, want true (error: %v)", got)
	}
	if models := e.Models(); len(models) != 0 {
		t.Errorf("Models() after the refused provider = %+v, want no entry", models)
	}
}

func TestModelsReportsLoadedEmbedders(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	if got := e.Models(); len(got) != 0 {
		t.Errorf("Models() after Open = %+v, want no entry", got)
	}

	before := time.Now()
	_, info, err := e.embedder(embed.ProviderLocal, "")
	if err != nil {
		t.Fatalf("embedder(local): %v", err)
	}
	after := time.Now()

	got := e.Models()
	if len(got) != 1 {
		t.Fatalf("Models() after the first use = %+v, want one entry", got)
	}
	if got[0].Provider != "local" || got[0].Model != "" || got[0].Precision != "hash" || got[0].MaxTokens != 0 {
		t.Errorf("Models()[0] = %+v, want Provider %q, Model %q, Precision %q and MaxTokens 0",
			got[0], "local", "", "hash")
	}
	if got[0].LoadedAt.Before(before) || got[0].LoadedAt.After(after) {
		t.Errorf("Models()[0].LoadedAt = %s, want the time of the load, between %s and %s",
			got[0].LoadedAt.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano), after.Format(time.RFC3339Nano))
	}
	if info != got[0] {
		t.Errorf("embedder returned %+v and Models() reports %+v, want the same", info, got[0])
	}

	// A host may sort or filter the slice it was handed; the engine's own list must not change.
	got[0].Provider = "written by a caller"
	if again := e.Models(); len(again) != 1 || again[0].Provider != "local" {
		t.Errorf("Models() = %+v after a caller wrote into an earlier result, want one local entry", again)
	}
}

func TestLocalEmbedderReportsNoModel(t *testing.T) {
	// The local embedder takes no model, whatever model ref came with it
	// (ruling P55): Models() must not name one.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	_, info, err := e.embedder(embed.ProviderLocal, "not-a-model-the-local-embedder-takes")
	if err != nil {
		t.Fatalf("embedder(local, a model ref): %v", err)
	}
	if info.Provider != "local" || info.Model != "" || info.Precision != "hash" || info.MaxTokens != 0 {
		t.Errorf("embedder returned %+v, want Provider %q, Model %q, Precision %q and MaxTokens 0",
			info, "local", "", "hash")
	}
	if models := e.Models(); len(models) != 1 || models[0] != info {
		t.Errorf("Models() = %+v, want the one entry %+v", models, info)
	}
}

func TestModelsReportsANeuralEmbedder(t *testing.T) {
	// The loader's embedder counts tokens and has an input limit, as a neural
	// one does. Its precision is not reported until task 3.6 (ruling P55).
	const maxTokens = 512
	stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		return &tokenLimitEmbedder{trackedEmbedder: newTrackedEmbedder(), maxTokens: maxTokens}, nil
	})
	e := mustOpen(t, Options{})
	_, info, err := e.embedder(embed.ProviderRembed, "org/name")
	if err != nil {
		t.Fatalf("embedder(rembed, org/name): %v", err)
	}
	if info.Provider != "rembed" || info.Model != "org/name" || info.Precision != "" || info.MaxTokens != maxTokens {
		t.Errorf("embedder returned %+v, want Provider %q, Model %q, Precision %q and MaxTokens %d",
			info, "rembed", "org/name", "", maxTokens)
	}
	if models := e.Models(); len(models) != 1 || models[0] != info {
		t.Errorf("Models() = %+v, want the one entry %+v", models, info)
	}
}

func TestModelsIsSortedByLoadedAt(t *testing.T) {
	// Task 3.6's plan names this test; ruling P56 brought its behaviour into
	// this task. A host compares snapshots of Models(), so the order cannot
	// depend on the map's iteration order.

	t.Run("by the time each model was loaded", func(t *testing.T) {
		stubLoader(t, nil)
		e := mustOpen(t, Options{})
		_, first, err := e.embedder(embed.ProviderRembed, "org/z")
		if err != nil {
			t.Fatalf("embedder(rembed, org/z): %v", err)
		}
		// Two loads have two times only once the clock has moved. Twenty
		// milliseconds is longer than the coarsest system clock Go reads.
		time.Sleep(20 * time.Millisecond)
		_, second, err := e.embedder(embed.ProviderLocal, "")
		if err != nil {
			t.Fatalf("embedder(local): %v", err)
		}
		if !first.LoadedAt.Before(second.LoadedAt) {
			t.Fatalf("the models were loaded at %s and %s, so the clock did not move and this case proves nothing",
				first.LoadedAt.Format(time.RFC3339Nano), second.LoadedAt.Format(time.RFC3339Nano))
		}
		// By provider alone the local embedder would come first: only the
		// load time can put the rembed model before it.
		assertModelsOrder(t, e, [][2]string{{"rembed", "org/z"}, {"local", ""}})
	})

	t.Run("loaded in one instant by provider, then model", func(t *testing.T) {
		// LoadedAt is the clock reading of a load, so one instant for several
		// entries cannot be had through embedder. The entries are written as
		// a load writes them, with times chosen by hand.
		e := mustOpen(t, Options{})
		base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
		entries := []struct {
			key      embedKey
			loadedAt time.Time
		}{
			{embedKey{Provider: "rembed", Model: "org/c"}, base.Add(3 * time.Second)},
			{embedKey{Provider: "rembed", Model: "org/b"}, base.Add(2 * time.Second)},
			{embedKey{Provider: "rembed", Model: "org/a"}, base.Add(2 * time.Second)},
			{embedKey{Provider: "rembed", Model: "org/0"}, base.Add(time.Second)},
			{embedKey{Provider: "local", Model: ""}, base.Add(time.Second)},
			{embedKey{Provider: "rembed", Model: "org/z"}, base},
		}
		for _, entry := range entries {
			e.embedders[entry.key] = &embedEntry{
				emb:  newTrackedEmbedder(),
				info: ModelInfo{Provider: entry.key.Provider, Model: entry.key.Model, LoadedAt: entry.loadedAt},
			}
		}
		// org/z was loaded before every other model although its provider and
		// name sort last: only the time counts. The local embedder and org/0
		// share an instant and go by provider; org/a and org/b share one and
		// go by model.
		want := [][2]string{
			{"rembed", "org/z"}, {"local", ""}, {"rembed", "org/0"}, {"rembed", "org/a"}, {"rembed", "org/b"}, {"rembed", "org/c"},
		}
		assertModelsOrder(t, e, want)
	})

	t.Run("pair by pair", func(t *testing.T) {
		// The rule itself, two entries at a time, with no map order in the
		// way. Through the map the provider half of the tie-break cannot be
		// seen: the local embedder's model is "", which sorts before every
		// ref, so the model half would give the same order.
		at := func(seconds int) time.Time {
			return time.Date(2026, 11, 29, 10, 0, seconds, 0, time.UTC)
		}
		tests := []struct {
			name string
			a, b ModelInfo
			want int // the sign of the wanted answer
		}{
			{
				name: "an earlier model comes first, whatever the provider",
				a:    ModelInfo{Provider: "rembed", Model: "z", LoadedAt: at(0)},
				b:    ModelInfo{Provider: "local", LoadedAt: at(1)},
				want: -1,
			},
			{
				name: "a later model comes after",
				a:    ModelInfo{Provider: "local", LoadedAt: at(1)},
				b:    ModelInfo{Provider: "rembed", Model: "z", LoadedAt: at(0)},
				want: 1,
			},
			{
				name: "one instant, another provider",
				a:    ModelInfo{Provider: "local", LoadedAt: at(1)},
				b:    ModelInfo{Provider: "rembed", Model: "a", LoadedAt: at(1)},
				want: -1,
			},
			{
				name: "one instant and provider, another model",
				a:    ModelInfo{Provider: "rembed", Model: "a", LoadedAt: at(1)},
				b:    ModelInfo{Provider: "rembed", Model: "b", LoadedAt: at(1)},
				want: -1,
			},
			{
				name: "one instant and one model, so the provider decides",
				a:    ModelInfo{Provider: "local", LoadedAt: at(1)},
				b:    ModelInfo{Provider: "rembed", LoadedAt: at(1)},
				want: -1,
			},
			{
				name: "the same model",
				a:    ModelInfo{Provider: "rembed", Model: "a", LoadedAt: at(1)},
				b:    ModelInfo{Provider: "rembed", Model: "a", LoadedAt: at(1)},
				want: 0,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := 0
				if c := compareModelInfo(tt.a, tt.b); c < 0 {
					got = -1
				} else if c > 0 {
					got = 1
				}
				if got != tt.want {
					t.Errorf("compareModelInfo(%+v, %+v) has the sign %d, want %d", tt.a, tt.b, got, tt.want)
				}
			})
		}
	})
}

// assertModelsOrder fails unless Models() lists the keys of want, in that
// order, on each of twenty calls. The map's iteration order changes from one
// call to the next, so one right answer would prove nothing.
func assertModelsOrder(t *testing.T, e *Engine, want [][2]string) {
	t.Helper()
	for call := 1; call <= 20; call++ {
		got := e.Models()
		if len(got) != len(want) {
			t.Fatalf("Models() = %+v, want %d entries", got, len(want))
		}
		for i, info := range got {
			if info.Provider != want[i][0] || info.Model != want[i][1] {
				t.Fatalf("Models() on call %d = %+v, want the keys %q in that order", call, got, want)
			}
		}
	}
}

func TestClosedEngineRefusesEveryOperation(t *testing.T) {
	// Tasks 1.8 and 1.9 added Search and Ask and extended this test with each
	// (ruling P53). The entry points are Models, embedder, resolveKB, Index,
	// Update, Status, Search and Ask.
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nalpha\n")
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	if _, _, err := e.embedder(embed.ProviderLocal, ""); err != nil {
		t.Fatalf("embedder(local) before Close: %v", err)
	}
	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	kb := KB{ID: "docs", Root: root}
	entryPoints := []struct {
		name string
		call func() error
	}{
		{"embedder for a key loaded before Close", func() error {
			emb, _, err := e.embedder(embed.ProviderLocal, "")
			if emb != nil {
				t.Errorf("embedder(local) after Close returned %v, want none", emb)
			}
			return err
		}},
		{"embedder for a key never loaded", func() error {
			_, _, err := e.embedder(embed.ProviderRembed, "org/name")
			return err
		}},
		{"resolveKB for a root that exists", func() error {
			_, err := e.resolveKB(kb)
			return err
		}},
		{"Index", func() error {
			_, err := e.Index(context.Background(), kb, IndexOptions{SourceTag: "v1"}, nil)
			return err
		}},
		{"Update", func() error {
			_, err := e.Update(context.Background(), kb, "", "v1", nil)
			return err
		}},
		{"Status", func() error {
			_, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
			return err
		}},
		{"Search", func() error {
			out, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "alpha", Policy: PolicyLenient})
			if out.Hits != nil || out.KBs != nil || out.Stages != nil {
				t.Errorf("Search after Close returned %+v, want no outcome", out)
			}
			return err
		}},
		{"Ask", func() error {
			// A closed engine is refused before its request is read: the nil
			// Model would be MODEL_REQUIRED on an open one.
			out, err := e.Ask(context.Background(), AskRequest{KBs: []KB{kb}, Question: "alpha", Policy: PolicyLenient}, Hooks{})
			if out.Status != "" || out.Answer != "" || out.Hits != nil || out.Stages != nil || out.KBs != nil {
				t.Errorf("Ask after Close returned %+v, want no outcome", out)
			}
			return err
		}},
	}
	for _, entry := range entryPoints {
		t.Run(entry.name, func(t *testing.T) {
			assertError(t, entry.call(), CodeEngineClosed, "")
		})
	}

	t.Run("Models", func(t *testing.T) {
		// Decided in this task: a closed engine reports no model, as a nil slice.
		if got := e.Models(); got != nil {
			t.Errorf("Models() after Close = %+v, want nil", got)
		}
	})

	t.Run("nothing was written", func(t *testing.T) {
		// The root holds the one file the test wrote, and nothing else: no
		// index, and no temporary file a save left behind.
		entries, err := os.ReadDir(root)
		if err != nil {
			t.Fatalf("read %s: %v", root, err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if want := []string{"a.md"}; !slices.Equal(names, want) {
			t.Errorf("the root holds %v after the refused calls, want %v", names, want)
		}
	})

	if got := loader.count(); got != 1 {
		t.Errorf("the loader was called %d times, want 1: only the load before Close", got)
	}
}

func TestCloseClosesLoadedEmbeddersOnce(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	local, _, err := e.embedder(embed.ProviderLocal, "")
	if err != nil {
		t.Fatalf("embedder(local): %v", err)
	}
	neural, _, err := e.embedder(embed.ProviderRembed, "org/name")
	if err != nil {
		t.Fatalf("embedder(rembed, org/name): %v", err)
	}
	// The same key once more, which must not be a second embedder.
	if _, _, err := e.embedder(embed.ProviderLocal, ""); err != nil {
		t.Fatalf("embedder(local) again: %v", err)
	}
	loaded := []struct {
		name string
		emb  *trackedEmbedder
	}{
		{"local", local.(*trackedEmbedder)},
		{"rembed org/name", neural.(*trackedEmbedder)},
	}

	if err := e.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, it := range loaded {
		if got := it.emb.closes; got != 1 {
			t.Errorf("Close closed the %s embedder %d times, want once", it.name, got)
		}
	}

	if err := e.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	for _, it := range loaded {
		if got := it.emb.closes; got != 1 {
			t.Errorf("after two Close calls the %s embedder was closed %d times, want once", it.name, got)
		}
	}
	if got := loader.count(); got != 2 {
		t.Errorf("the loader was called %d times, want 2: one per key", got)
	}
}

// TestCloseReportsAFailedRelease pins ruling 15: Close releases every loaded
// embedder as before, and when one fails to release it answers CLOSE_FAILED
// with that failure as its cause, once the rest are released. Nothing else
// changes: the engine is closed afterwards, and a second Close answers nil.
func TestCloseReportsAFailedRelease(t *testing.T) {
	stuck := errors.New("the model is still mapped")
	// The neural embedder cannot be released; the hash embedder can.
	var failing *failingCloseEmbedder
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.provider == embed.ProviderRembed {
			failing = &failingCloseEmbedder{trackedEmbedder: newTrackedEmbedder(), err: stuck}
			return failing, nil
		}
		return newTrackedEmbedder(), nil
	})
	e := mustOpen(t, Options{})
	local, _, err := e.embedder(embed.ProviderLocal, "")
	if err != nil {
		t.Fatalf("embedder(local): %v", err)
	}
	if _, _, err := e.embedder(embed.ProviderRembed, "org/name"); err != nil {
		t.Fatalf("embedder(rembed, org/name): %v", err)
	}
	loads := loader.count()

	err = e.Close()
	got := assertError(t, err, CodeCloseFailed, "")
	if got.Stage != "" {
		t.Errorf("Close returned %v, want no stage on it: a release belongs to no stage", err)
	}
	if got.Cause == nil || !errors.Is(err, stuck) {
		t.Errorf("Close returned the cause %v, want one that wraps the embedder's own error %q", got.Cause, stuck)
	}
	// The one that failed was asked, and the rest were released after it.
	if failing.closes != 1 || local.(*trackedEmbedder).closes != 1 {
		t.Errorf("Close asked for the neural embedder %d times and the hash embedder %d times, want once each: every loaded embedder is released", failing.closes, local.(*trackedEmbedder).closes)
	}
	// The engine is closed, as after any Close.
	assertError(t, e.checkOpen(), CodeEngineClosed, "")
	if models := e.Models(); models != nil {
		t.Errorf("Models() after a Close that failed = %+v, want nil", models)
	}
	_, _, err = e.embedder(embed.ProviderLocal, "")
	assertError(t, err, CodeEngineClosed, "")

	// A second Close has nothing left to release, and answers nil.
	if err := e.Close(); err != nil {
		t.Errorf("a second Close returned %v, want nil: nothing is left to fail", err)
	}
	if failing.closes != 1 || local.(*trackedEmbedder).closes != 1 {
		t.Errorf("after two Close calls the neural embedder was asked %d times and the hash embedder closed %d times, want once each", failing.closes, local.(*trackedEmbedder).closes)
	}
	if n := loader.count() - loads; n != 0 {
		t.Errorf("the loader was called %d more times, want none", n)
	}

	t.Run("the first failure, in the order Models lists them", func(t *testing.T) {
		// Two that cannot be released. They are released in the order Models
		// lists them, by load time and then by provider and model, so the
		// hash embedder, loaded first and sorted first, is the one whose
		// failure is reported, whichever the map's order is.
		hashStuck, neuralStuck := errors.New("the hash embedder is stuck"), errors.New("the neural embedder is stuck")
		loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
			err := neuralStuck
			if call.provider == embed.ProviderLocal {
				err = hashStuck
			}
			return &failingCloseEmbedder{trackedEmbedder: newTrackedEmbedder(), err: err}, nil
		})
		e := mustOpen(t, Options{})
		for _, key := range [][2]string{{embed.ProviderLocal, ""}, {embed.ProviderRembed, "org/name"}} {
			if _, _, err := e.embedder(key[0], key[1]); err != nil {
				t.Fatalf("embedder(%s, %s): %v", key[0], key[1], err)
			}
		}
		err := e.Close()
		assertError(t, err, CodeCloseFailed, "")
		if !errors.Is(err, hashStuck) || errors.Is(err, neuralStuck) {
			t.Errorf("Close returned %v, want the first failure %q as the cause, and not the second %q", err, hashStuck, neuralStuck)
		}
		if got := loader.count(); got != 2 {
			t.Errorf("the loader was called %d times, want 2", got)
		}
	})
}

func TestCloseDuringSearchDoesNotRace(t *testing.T) {
	// Tasks 1.8 and 1.9 added Search and Ask and extended this test with each
	// (ruling P53). Callers load in a loop while Close runs, one caller builds
	// a knowledge base in a loop (task 1.7), one searches it in a loop (task
	// 1.8) and one asks it in a loop (task 1.9): so the test does what its
	// name says.
	var mu sync.Mutex // guards created
	var created []*trackedEmbedder
	loaded := make(chan struct{}, 64)
	stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		emb := newTrackedEmbedder()
		mu.Lock()
		created = append(created, emb)
		mu.Unlock()
		select {
		case loaded <- struct{}{}:
		default:
		}
		return emb, nil
	})
	e := mustOpen(t, Options{})

	const callers = 4
	stop := make(chan struct{})
	var wg sync.WaitGroup
	// Each caller reports at most one error, and so do the builder, the
	// searcher and the asker below.
	unexpected := make(chan error, callers+3)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A new key each time, so that every call loads and Close has work.
			for n := 0; ; n++ {
				select {
				case <-stop:
					return
				default:
				}
				_, _, err := e.embedder(embed.ProviderRembed, strconv.Itoa(n))
				if err == nil {
					continue
				}
				code, ok := errorCode(err)
				if !ok || code != CodeEngineClosed {
					unexpected <- err
				}
				return
			}
		}()
	}
	// A builder at work on one knowledge base. Its first call loads the local
	// embedder; the ones after it reuse it and build.
	kbRoot := t.TempDir()
	writeFile(t, filepath.Join(kbRoot, "a.md"), "# A\n\nalpha\n")
	kb := KB{ID: "docs", Root: kbRoot}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			_, err := e.Index(context.Background(), kb, IndexOptions{SourceTag: strconv.Itoa(n)}, nil)
			if err == nil {
				continue
			}
			code, ok := errorCode(err)
			if !ok || code != CodeEngineClosed {
				unexpected <- err
			}
			return
		}
	}()
	// A searcher over the knowledge base the builder works on. Until the
	// builder's first save there is no index file, which is not the engine's
	// fault; every other failure is.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "alpha", Policy: PolicyLenient})
			if err == nil {
				continue
			}
			code, ok := errorCode(err)
			if ok && code == CodeIndexNotFound {
				continue
			}
			if !ok || code != CodeEngineClosed {
				unexpected <- err
			}
			return
		}
	}()
	// An asker over the same knowledge base, whose model answers at once.
	// Until the builder's first save there is no index file, which is not the
	// engine's fault; every other failure is.
	asker := &askModel{rounds: []askRound{say("ok")}, repeat: true}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, err := e.Ask(context.Background(), askRequest(kb, asker), Hooks{})
			if err == nil {
				continue
			}
			code, ok := errorCode(err)
			if ok && code == CodeIndexNotFound {
				continue
			}
			if !ok || code != CodeEngineClosed {
				unexpected <- err
			}
			return
		}
	}()
	for i := 0; i < 8; i++ {
		select {
		case <-loaded:
		case <-time.After(5 * time.Second):
			t.Fatal("fewer than 8 loads in 5 seconds")
		}
	}
	if err := e.Close(); err != nil {
		t.Errorf("Close() while callers load = %v, want nil", err)
	}
	// A caller that calls after Close finds the engine closed and stops by
	// itself. stop ends the others, so that a Close which closes nothing
	// fails the checks below instead of keeping them loading forever.
	close(stop)
	wg.Wait()
	close(unexpected)
	for err := range unexpected {
		t.Errorf("a caller got %v, want ENGINE_CLOSED once the engine is closed", err)
	}

	// Every embedder a caller had loaded is released by then, and only once.
	mu.Lock()
	loadedCount := len(created)
	for i, emb := range created {
		if got := emb.closes; got != 1 {
			t.Errorf("embedder %d of the %d loaded was closed %d times, want once", i+1, loadedCount, got)
		}
	}
	mu.Unlock()
	if loadedCount < 8 {
		t.Errorf("%d embedders were loaded before Close, want the 8 the test waited for", loadedCount)
	}

	_, _, err := e.embedder(embed.ProviderRembed, "0")
	assertError(t, err, CodeEngineClosed, "")

	// The five operations refuse a closed engine and write nothing. A call
	// that was inside the engine when Close ran may have finished its build;
	// whatever is on disk now stays as it is.
	before := stampTree(t, kbRoot)
	_, err = e.Index(context.Background(), kb, IndexOptions{SourceTag: "late"}, nil)
	assertError(t, err, CodeEngineClosed, "")
	_, err = e.Update(context.Background(), kb, "", "late", nil)
	assertError(t, err, CodeEngineClosed, "")
	_, err = e.Status(context.Background(), []KB{kb}, StatusRequest{})
	assertError(t, err, CodeEngineClosed, "")
	_, err = e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "alpha", Policy: PolicyLenient})
	assertError(t, err, CodeEngineClosed, "")
	_, err = e.Ask(context.Background(), askRequest(kb, asker), Hooks{})
	assertError(t, err, CodeEngineClosed, "")
	if after := stampTree(t, kbRoot); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused call changed the knowledge base: before %v, after %v", before, after)
	}
}

func TestCloseDuringALoadIsStillRefused(t *testing.T) {
	// A load that begins before Close and ends after it must not hand out an
	// embedder: the engine is closed, and a caller that kept it would be using
	// a model that is closed.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	// releaseLoad ends the load. Its cleanup is registered after the one of
	// mustOpen, so that it runs first when the test fails early: the blocked
	// loader then lets go of the lock before the Close of that cleanup wants it.
	releaseLoad := func() { releaseOnce.Do(func() { close(release) }) }
	var loaded *trackedEmbedder
	stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		loaded = newTrackedEmbedder()
		return loaded, nil
	})
	e := mustOpen(t, Options{})
	t.Cleanup(releaseLoad)

	callDone := make(chan error, 1)
	go func() {
		_, _, err := e.embedder(embed.ProviderLocal, "")
		callDone <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the loader was not called in 5 seconds")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- e.Close() }()

	// Close marks the engine closed before it waits for the lock the load holds.
	deadline := time.Now().Add(5 * time.Second)
	for e.checkOpen() == nil {
		if time.Now().After(deadline) {
			t.Fatal("Close did not mark the engine closed in 5 seconds")
		}
		time.Sleep(time.Millisecond)
	}
	releaseLoad()
	select {
	case err := <-callDone:
		assertError(t, err, CodeEngineClosed, "")
	case <-time.After(5 * time.Second):
		t.Fatal("embedder did not return in the 5 seconds after its load ended")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Errorf("Close() = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return in 5 seconds")
	}

	if loaded == nil || loaded.closes != 1 {
		t.Errorf("the embedder of the refused load was closed %d times, want once", closesOf(loaded))
	}
	if models := e.Models(); len(models) != 0 {
		t.Errorf("Models() after the refused load = %+v, want no entry", models)
	}
}

// loadCall is one call a fake loader received.
type loadCall struct {
	provider string
	model    string
	opts     embed.LoadOptions
}

// fakeLoader stands in for loadEmbedder. It records every call it receives and
// answers each one as respond says; with a nil respond it returns the real
// local embedder.
type fakeLoader struct {
	mu      sync.Mutex
	calls   []loadCall
	respond func(call loadCall) (embed.Embedder, error)
}

func (f *fakeLoader) load(provider, model string, opts embed.LoadOptions) (embed.Embedder, error) {
	call := loadCall{provider: provider, model: model, opts: opts}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	respond := f.respond
	f.mu.Unlock()
	if respond == nil {
		return newTrackedEmbedder(), nil
	}
	return respond(call)
}

// count returns how many calls the loader has received.
func (f *fakeLoader) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// call returns the call at index i, and fails the test when there is none.
func (f *fakeLoader) call(t *testing.T, i int) loadCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if i >= len(f.calls) {
		t.Fatalf("the loader received %d calls, so there is no call %d", len(f.calls), i)
	}
	return f.calls[i]
}

// stubLoader replaces loadEmbedder with a fake for the test and returns the
// fake. The real loader is put back when the test ends.
func stubLoader(t *testing.T, respond func(call loadCall) (embed.Embedder, error)) *fakeLoader {
	t.Helper()
	loader := &fakeLoader{respond: respond}
	loadEmbedder = loader.load
	t.Cleanup(func() { loadEmbedder = defaultLoadEmbedder })
	return loader
}

// failingRetriever is a retriever whose every call fails with err.
type failingRetriever struct{ err error }

func (r failingRetriever) Search(context.Context, string, int) ([]index.Hit, error) {
	return nil, r.err
}

func (r failingRetriever) SearchQuick(context.Context, string, int) ([]index.Hit, error) {
	return nil, r.err
}

func (r failingRetriever) SearchWithHistory(context.Context, string, int, []retrieval.Turn) ([]index.Hit, error) {
	return nil, r.err
}

func (r failingRetriever) Run(context.Context, retrieval.Settings, retrieval.Input) (retrieval.Result, error) {
	return retrieval.Result{}, r.err
}

// stubRetriever replaces newSearchRetriever for the test: a knowledge base's
// retriever is what build returns for the real one over its index. The real
// builder is put back when the test ends. A retriever is built the first time
// a knowledge base is searched, so stub before that.
func stubRetriever(t *testing.T, build func(inner retrieval.TracedRetriever) (retrieval.TracedRetriever, error)) {
	t.Helper()
	real := newSearchRetriever
	newSearchRetriever = func(store index.Source, emb embed.Embedder) (retrieval.TracedRetriever, error) {
		inner, err := real(store, emb)
		if err != nil {
			return nil, err
		}
		return build(inner)
	}
	t.Cleanup(func() { newSearchRetriever = real })
}

// trackedEmbedder is the real local embedder with a count of its Close calls.
// It needs no model and no network.
type trackedEmbedder struct {
	embed.Embedder
	closes int
}

func newTrackedEmbedder() *trackedEmbedder {
	emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{}, nil)
	if err != nil {
		panic("engine test: load the local embedder: " + err.Error())
	}
	return &trackedEmbedder{Embedder: emb}
}

func (e *trackedEmbedder) Close() error {
	e.closes++
	return e.Embedder.Close()
}

// failingCloseEmbedder is a tracked embedder whose Close counts the call, as
// the tracked one does, and then fails with err.
type failingCloseEmbedder struct {
	*trackedEmbedder
	err error
}

func (e *failingCloseEmbedder) Close() error {
	_ = e.trackedEmbedder.Close()
	return e.err
}

// tokenLimitEmbedder is a trackedEmbedder that, like a neural embedder, counts
// tokens and has an input limit.
type tokenLimitEmbedder struct {
	*trackedEmbedder
	maxTokens int
}

func (e *tokenLimitEmbedder) CountForEmbedding(string) int { return 0 }

func (e *tokenLimitEmbedder) MaxTokens() int { return e.maxTokens }

// mustOpen opens an engine and closes it when the test ends.
func mustOpen(t *testing.T, opts Options) *Engine {
	t.Helper()
	e, err := Open(opts)
	if err != nil {
		t.Fatalf("Open(%+v): %v", opts, err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e
}

// assertError fails unless err is a *Error with the given code and knowledge
// base, and returns it.
func assertError(t *testing.T, err error, code Code, kb string) *Error {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got == nil {
		t.Fatalf("error = %v, want a *Error with code %s and knowledge base %q", err, code, kb)
	}
	if got.Code != code || got.KB != kb {
		t.Errorf("error = %v, want code %s and knowledge base %q", err, code, kb)
	}
	return got
}

// errorCode returns the code of the *Error in err, and whether there is one.
func errorCode(err error) (Code, bool) {
	var got *Error
	if !errors.As(err, &got) || got == nil {
		return "", false
	}
	return got.Code, true
}

// closesOf returns how often emb, which may be nil, was closed.
func closesOf(emb *trackedEmbedder) int {
	if emb == nil {
		return 0
	}
	return emb.closes
}
