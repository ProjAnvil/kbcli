package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/model"
)

// Options configures an Engine. A zero Workers, MaxOpenKBs or IndexSlots takes
// the default named on the field; Open rejects a negative one.
type Options struct {
	CacheDir      string // model cache root; "" = rembed's own lookup. Never set through the process environment.
	Workers       int    // cap on embedding and inference workers; 0 = GOMAXPROCS
	MaxOpenKBs    int    // LRU bound on loaded knowledge bases; 0 = 8
	IndexSlots    int    // concurrent index jobs across the engine; 0 = 1
	AllowDownload bool   // may a missing model be downloaded? Default false.
	// ModelFetch overrides the built-in downloader for both model kinds. nil
	// means model.Fetch is used when AllowDownload is true. It is called only
	// when a model is missing.
	ModelFetch func(ctx context.Context, spec model.Spec, progress func(model.Progress)) error
	// ModelStateFile is the file cross-process progress is read from. "" disables
	// progress query.
	ModelStateFile string
	// ModelBundleRoot is the root of bundled offline models. "" = none.
	ModelBundleRoot string
}

// ModelInfo describes one embedder the engine has loaded, as Models reports it.
type ModelInfo struct {
	Provider  string // "local" | "rembed"
	Model     string // the model ref; "" for the hash embedder
	Precision string // "hash" | "int8" | "fp32"
	MaxTokens int    // input token limit; 0 when the provider has none
	LoadedAt  time.Time
}

const (
	defaultMaxOpenKBs = 8
	defaultIndexSlots = 1
)

// Engine is kbcli's engine. It owns the embedders it loads, and it is safe for
// use by several goroutines at once. Create one with Open; a zero Engine is not
// ready for use.
type Engine struct {
	opts      Options
	mu        sync.Mutex
	embedders map[embedKey]*embedEntry
	kbs       *kbCache // the knowledge bases with an index in memory, by IndexPath
	closed    atomic.Bool

	// Sources read from a cold index file, kept only while the file is
	// unchanged. A Status on an open knowledge base reuses that snapshot.
	statusMu    sync.Mutex
	statusFiles map[string]coldSources

	slots chan struct{} // one token per concurrent Index build
}

type coldSources struct {
	size, modTime int64
	chunks        int
	sources       []index.FileState
}

// embedKey identifies one loaded embedder: the provider it came from and the
// model ref it was asked for. Model is empty for the local provider, which
// takes none.
type embedKey struct{ Provider, Model string }

// embedEntry is one loaded embedder and what Models reports about it.
type embedEntry struct {
	emb  embed.Embedder
	info ModelInfo
}

// testHooks are white-box seams for the phase 3 swap tests. Both are nil in
// production: BeforeSwap runs after the rename and before the pointer moves,
// and AfterPublish runs after every publish.
var testHooks struct {
	sync.Mutex
	BeforeSwap   func()
	AfterPublish func(kb resolvedKB, rev *index.Revision)
}

// defaultLoadEmbedder is the real loader with the context and progress the
// embed package asks for. The package variable below keeps the older, narrow
// signature that most engine tests stub.
var defaultLoadEmbedder = func(provider, modelRef string, opts embed.LoadOptions) (embed.Embedder, error) {
	return embed.Load(context.Background(), provider, modelRef, opts, nil)
}

// loadEmbedder builds an embedder for a provider and a model ref. It is a
// package variable so that tests can stand in for the real loader.
var loadEmbedder = defaultLoadEmbedder

// Open creates an engine configured by opts. A zero Workers, MaxOpenKBs or
// IndexSlots takes its default: GOMAXPROCS, 8 and 1. A negative one is
// INVALID_ARGUMENT. No model and no knowledge base is loaded until first use.
func Open(opts Options) (*Engine, error) {
	for _, count := range []struct {
		name  string
		value int
	}{
		{"Workers", opts.Workers},
		{"MaxOpenKBs", opts.MaxOpenKBs},
		{"IndexSlots", opts.IndexSlots},
	} {
		if count.value < 0 {
			return nil, &Error{
				Code:  CodeInvalidArgument,
				Cause: fmt.Errorf("Options.%s is %d; it must be 0 or more", count.name, count.value),
			}
		}
	}
	if opts.Workers == 0 {
		opts.Workers = runtime.GOMAXPROCS(0)
	}
	if opts.MaxOpenKBs == 0 {
		opts.MaxOpenKBs = defaultMaxOpenKBs
	}
	if opts.IndexSlots == 0 {
		opts.IndexSlots = defaultIndexSlots
	}
	return &Engine{
		opts:        opts,
		embedders:   make(map[embedKey]*embedEntry),
		kbs:         newKBCache(opts.MaxOpenKBs),
		statusFiles: make(map[string]coldSources),
		slots:       make(chan struct{}, opts.IndexSlots),
	}, nil
}

// Close marks the engine closed and releases every embedder it has loaded. A
// closed engine answers every call that follows with ENGINE_CLOSED, except
// Close itself. Close may be called again, and at the same time as any other
// call: it lets a call that is inside the engine finish, then refuses the
// next.
//
// Close returns nil when every embedder was released, and nothing is left to
// fail on a second call. A model that fails to release is reported (spec §19
// ruling 15): the rest are released all the same, and the call then returns
// *Error{Code: CodeCloseFailed, Cause: err} for the first failure. The
// embedders are released in the order Models lists them, so that which failure
// is the first is the same on every call.
func (e *Engine) Close() error {
	e.closed.Store(true)
	e.mu.Lock()
	defer e.mu.Unlock()
	// Taken out of the engine before any is released, so that Models reports
	// none of them from here on and a second call finds nothing to do.
	entries := make([]*embedEntry, 0, len(e.embedders))
	for _, entry := range e.embedders {
		entries = append(entries, entry)
	}
	e.embedders = make(map[embedKey]*embedEntry)
	slices.SortFunc(entries, func(a, b *embedEntry) int { return compareModelInfo(a.info, b.info) })
	// Held as an error, never as a nil *Error: a nil *Error returned as an
	// error is not nil to the caller.
	var failure error
	for _, entry := range entries {
		// A release that fails does not stop the rest: every model gets its
		// chance to be released, and the first failure is what the call reports.
		if err := entry.emb.Close(); err != nil && failure == nil {
			failure = &Error{Code: CodeCloseFailed, Cause: err}
		}
	}
	return failure
}

// Models reports the embedders the engine has loaded, one entry each, ordered
// by LoadedAt, the earliest first. Entries loaded in one instant are ordered
// by Provider and then by Model, so that the order is the same on every call
// and a host can compare two snapshots. The slice is the caller's to change.
// There is no entry after Open and none after Close.
func (e *Engine) Models() []ModelInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	var infos []ModelInfo
	for _, entry := range e.embedders {
		infos = append(infos, entry.info)
	}
	slices.SortFunc(infos, compareModelInfo)
	return infos
}

// compareModelInfo orders two models as Models lists them: by LoadedAt, the
// earliest first, then by Provider and by Model when two were loaded in one
// instant.
func compareModelInfo(a, b ModelInfo) int {
	return cmp.Or(
		a.LoadedAt.Compare(b.LoadedAt),
		cmp.Compare(a.Provider, b.Provider),
		cmp.Compare(a.Model, b.Model),
	)
}

// embedder returns the embedder for provider and model, loading it the first
// time it is asked for. One embedder is loaded per key: callers that ask for
// one key at the same time wait for that one load and get the same embedder.
//
// A caller passes a resolved model ref. For rembed, "" and the default ref
// would be two keys, so indexOptionsFor turns "" into the default ref before
// calling. The local provider takes no model: whatever ref is passed with it,
// there is one key and Models reports no model.
//
// A load follows Options.AllowDownload, as Index and Update do. A search does
// not call this method: it calls embedderWith with false, which says why.
func (e *Engine) embedder(provider, model string) (embed.Embedder, ModelInfo, error) {
	return e.embedderWith(provider, model, e.opts.AllowDownload)
}

// embedderWith is embedder with the download flag named by the caller in place
// of Options.AllowDownload. A search passes false whatever the engine was
// opened with: nothing is downloaded to satisfy a question (spec §19 ruling
// 4), so a recorded model that is not on disk is MODEL_UNAVAILABLE and is never
// fetched, and a question never puts kbcli on the network.
//
// A load is made with the engine's CacheDir and Workers. A model that is
// missing is PROFILE_UNSUPPORTED, one that cannot be used is
// MODEL_UNSUPPORTED, and any other failure to load one is MODEL_UNAVAILABLE;
// each keeps the loader's error as its cause. A failed load is not kept, so a
// load that may not download never stands in the way of one that may.
//
// The embedders loaded are one cache, whatever flag they were loaded with: an
// embedder already in memory is returned, since handing it out downloads
// nothing.
func (e *Engine) embedderWith(provider, model string, allowDownload bool) (embed.Embedder, ModelInfo, error) {
	// The lock is held across the load: callers that arrive together wait for
	// it and find the entry it makes.
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.checkOpen(); err != nil {
		return nil, ModelInfo{}, err
	}
	if provider == embed.ProviderLocal {
		// The local embedder takes no model, so a ref passed with it is
		// neither part of the key nor reported.
		model = ""
	}
	key := embedKey{Provider: provider, Model: model}
	if entry, ok := e.embedders[key]; ok {
		return entry.emb, entry.info, nil
	}
	emb, err := loadEmbedder(provider, model, embed.LoadOptions{
		CacheDir:      e.opts.CacheDir,
		Workers:       e.opts.Workers,
		AllowDownload: allowDownload,
		Fetch:         e.opts.fetchFor(),
	})
	if err != nil {
		return nil, ModelInfo{}, loadError(err)
	}
	// Close may have been called while the model was loading. That load is
	// not kept: the caller is refused like any other, and the embedder is
	// released here instead of being left loaded in a closed engine.
	if e.closed.Load() {
		_ = emb.Close()
		return nil, ModelInfo{}, &Error{Code: CodeEngineClosed}
	}
	entry := &embedEntry{emb: emb, info: newModelInfo(provider, model, emb, time.Now())}
	e.embedders[key] = entry
	return entry.emb, entry.info, nil
}

// checkOpen answers ENGINE_CLOSED once Close has been called. Every entry point
// that can fail asks it before it does anything.
func (e *Engine) checkOpen() error {
	if e.closed.Load() {
		return &Error{Code: CodeEngineClosed}
	}
	return nil
}

// newModelInfo describes the embedder a load returned. model is the model ref
// the key holds. The local embedder hashes and takes no model. A neural
// embedder's precision is not reported yet.
func newModelInfo(provider, model string, emb embed.Embedder, loadedAt time.Time) ModelInfo {
	info := ModelInfo{Provider: provider, Model: model, LoadedAt: loadedAt}
	if provider == embed.ProviderLocal {
		info.Precision = "hash"
	}
	if counter, ok := embed.TokenCounterOf(emb); ok {
		info.MaxTokens = counter.MaxTokens()
	}
	return info
}

// loadError turns a loader failure into an Error with the Code the contract
// gives it: a model that is missing while nothing may be downloaded, an
// embedder or model that cannot be used, and any other failure to load a
// model.
func loadError(err error) error {
	code := CodeModelUnavailable
	switch {
	case errors.Is(err, embed.ErrModelMissing):
		code = CodeProfileUnsupported
	case errors.Is(err, embed.ErrModelUnsupported):
		code = CodeModelUnsupported
	}
	return &Error{Code: code, Cause: err}
}
