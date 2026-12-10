// Package app wires ingestion, indexing, retrieval, the agent and the TUI
// into one application object. It owns no UI concerns.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/model"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/i18n"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/scan"
	"github.com/ProjAnvil/kbcli/internal/session"
	"github.com/ProjAnvil/kbcli/internal/settings"
	"github.com/ProjAnvil/kbcli/internal/tui"
)

// ensureRerankModel is the download/copy hook. It is a package variable so
// tests can inject a fake without touching the network.
var ensureRerankModel = func(ctx context.Context, name, dir string, on func(model.Progress)) (bool, error) {
	spec := model.Spec{Kind: model.Reranker, Ref: name, Dir: dir}
	complete := model.Complete(spec)
	if complete {
		if on != nil {
			on(model.Progress{Kind: model.Reranker, Phase: "done", Total: 1, FilesDone: 1, FilesTotal: 1})
		}
		return false, nil
	}
	if err := model.Fetch(ctx, spec, on); err != nil {
		return false, err
	}
	return true, nil
}

// runTUI is the bubbletea entry point, replaceable in tests.
var runTUI = tui.Run

// App holds the state of one kbcli session.
//
// global is the config.yaml configuration; cfg is the effective configuration
// for the current workspace (global plus any sparse workspace overrides). The
// settings store keeps the workspace-to-configuration relation on disk.
type App struct {
	global    *config.Config
	cfg       *config.Config
	settings  settings.Store
	root      string
	indexPath string
	version   string

	mu     sync.RWMutex
	eng    *engine.Engine
	store  index.Store // the host's read-only view of the engine's index
	runner agent.Answerer
	sess   *session.Store
	sink   agent.Sink
	bg     *backgroundWriters // fire-and-forget session writes of every window
}

// Open prepares a session. A missing index is not an error: the TUI can still
// start and tell the user to run `kbcli index`.
func Open(cfg *config.Config, root, indexPath string) (*App, error) {
	a, err := OpenFresh(cfg, root)
	if err != nil {
		return nil, err
	}
	if indexPath == "" {
		indexPath = Discover(a.root, cfg)
	}
	a.indexPath = indexPath
	// No index here. The TUI shows a command hint; it never scans or builds
	// on startup. Indexing starts only after the user runs :index <dir>.
	if indexPath == "" {
		return a, nil
	}
	if _, err := os.Stat(indexPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return a, nil
		}
		return nil, fmt.Errorf("app: stat index %s: %w", indexPath, err)
	}
	// The header names the root the index was built from and proves the file
	// is one this host can read; Status then checks what the engine sees.
	h, err := index.PeekHeader(indexPath)
	if err != nil {
		return nil, fmt.Errorf("app: read index header %s: %w", indexPath, err)
	}
	root = h.Root
	if resolved, err := ResolveRoot(root); err == nil {
		root = resolved
	}
	if err := a.install(root, indexPath); err != nil {
		return nil, err
	}
	return a, nil
}

// OpenFresh prepares a session without reading any existing vector file. Use
// it for full rebuilds: loading an old index whose embedder domain differs
// from the current config would be rejected, even though rebuilding is exactly
// what the user asked for.
func OpenFresh(cfg *config.Config, root string) (*App, error) {
	if cfg == nil {
		return nil, errors.New("app: nil config")
	}
	absRoot, err := ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	st, err := settings.Open()
	if err != nil {
		return nil, fmt.Errorf("app: open settings: %w", err)
	}
	effective, err := st.Resolve(cfg, absRoot)
	if err != nil {
		return nil, fmt.Errorf("app: resolve workspace settings: %w", err)
	}
	a := &App{
		global:   cfg,
		cfg:      effective,
		settings: st,
		sess:     openSession(effective, absRoot),
		root:     absRoot,
		version:  buildVersion(),
		sink:     agent.NewSink(),
		bg:       newBackgroundWriters(),
	}
	eng, err := engine.Open(a.engineOptions())
	if err != nil {
		return nil, fmt.Errorf("app: open engine: %w", err)
	}
	a.eng = eng
	return a, nil
}

// Close releases the engine of this app. It is safe to call more than once.
// It also cancels and waits for every fire-and-forget session writer, so no
// background work can write to HOME after Close returns.
func (a *App) Close() error {
	a.mu.Lock()
	eng := a.eng
	a.eng = nil
	bg := a.bg
	a.mu.Unlock()
	if bg != nil {
		bg.close()
	}
	if eng == nil {
		return nil
	}
	return eng.Close()
}

// NewWindow builds a fresh runner and sink for TUI window id. The session
// file key derives from the workspace plus the id, so each window keeps its
// own turns and facts. Failures fall back to a runner without session memory.
func (a *App) NewWindow(id int) (agent.Answerer, agent.Sink) {
	a.mu.RLock()
	cfg, root, eng, base, indexPath, bg := a.cfg, a.root, a.eng, a.runner, a.indexPath, a.bg
	a.mu.RUnlock()
	// No index means there is no runner to clone. Stay silent: writing to
	// stderr here leaks into the alt-screen TUI and corrupts a rendered row.
	if eng == nil || base == nil || indexPath == "" {
		return base, nil
	}
	sink := agent.NewSink()
	sess := openSessionKeyed(cfg, root, fmt.Sprintf("window-%d", id))
	return newAnswerer(cfg, eng, hostKB(root, indexPath), sink, sess, bg), sink
}

// openSession attaches Porto-style per-workspace session memory. A broken
// session file must never prevent the app from starting, so failures degrade
// to in-memory-only chat with a stderr note.
func openSession(cfg *config.Config, root string) *session.Store {
	return openSessionKeyed(cfg, root, "")
}

// openSessionQuiet is the alt-screen-safe variant used while the TUI is
// running. Writing to stderr at that point corrupts a rendered row.
func openSessionQuiet(cfg *config.Config, root string) *session.Store {
	return openSessionKeyedQuiet(cfg, root, "", true)
}

// openSessionKeyed derives the session file key from root and key. An empty
// key keeps the original per-workspace session identity.
func openSessionKeyed(cfg *config.Config, root, key string) *session.Store {
	return openSessionKeyedQuiet(cfg, root, key, false)
}

func openSessionKeyedQuiet(cfg *config.Config, root, key string, quiet bool) *session.Store {
	if !cfg.SessionEnabled {
		return nil
	}
	dir, err := config.SessionsDir()
	if err != nil {
		if !quiet {
			fmt.Fprintf(os.Stderr, "kbcli: session directory: %v\n", err)
		}
		return nil
	}
	sessionKey := root
	if key != "" {
		sessionKey = root + "#" + key
	}
	st, err := session.Open(session.Options{
		Dir:                 dir,
		Workspace:           sessionKey,
		Lang:                i18n.Parse(cfg.Language),
		Enabled:             true,
		FactsEnabled:        cfg.FactsEnabled,
		MaxFactsPerCategory: cfg.FactsMaxPerCategory,
		SimilarityThreshold: cfg.FactsSimilarityThreshold,
		RecentContextTurns:  cfg.FactsRecentContextTurns,
		MemoryTopK:          cfg.SessionMemoryTopK,
		CompactAfterTurns:   cfg.CompactAfterTurns,
		Complete:            agent.CompleteWith(buildModel(cfg)),
	})
	if err != nil {
		if !quiet {
			fmt.Fprintf(os.Stderr, "kbcli: session memory unavailable: %v\n", err)
		}
		return nil
	}
	return st
}

// Session returns the active session store, or nil when disabled.
func (a *App) Session() *session.Store {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sess
}

// managedRerankModel reports the model name and directory when the managed
// cross-encoder is in use, or two empty strings when it is not.
func (a *App) managedRerankModel() (string, string) {
	return managedRerankModelFor(a.cfg)
}

// NeedsRerankModel reports whether the managed cross-encoder is missing files.
// The TUI uses it to decide whether to open on the boot screen.
func (a *App) NeedsRerankModel() bool {
	name, dir := a.managedRerankModel()
	if name == "" {
		return false
	}
	return !model.Complete(model.Spec{Kind: model.Reranker, Ref: name, Dir: dir})
}

// EnsureRerankModel provisions the managed cross-encoder model when aikit
// reranking is enabled without an explicit model path. It reports whether any
// work was done.
func (a *App) EnsureRerankModel(ctx context.Context, onProgress func(model.Progress)) (bool, error) {
	name, dir := a.managedRerankModel()
	if name == "" {
		return false, nil
	}
	return ensureRerankModel(ctx, name, dir, onProgress)
}

// IndexRoot reads the source directory recorded in a vector file header
// without loading its vectors.
func IndexRoot(path string) (string, error) {
	return index.PeekRoot(path)
}

// Discover locates the kbcli vector file. KBCLI_INDEX wins, then only the
// current directory is searched. Parent directories are deliberately not
// searched, to avoid attaching a large parent index to a small working
// directory. The legacy ".kbcli.kbvec" name is still accepted.
func Discover(root string, cfg *config.Config) string {
	if env := strings.TrimSpace(os.Getenv("KBCLI_INDEX")); env != "" {
		if p, err := filepath.Abs(env); err == nil {
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	name := index.DefaultFileName
	if cfg != nil && cfg.IndexFileName != "" {
		name = cfg.IndexFileName
	}
	// Accept the original double-dot name so existing indexes keep working.
	// New builds write only DefaultFileName.
	names := []string{name}
	if name == index.DefaultFileName {
		names = append(names, index.LegacyFileName)
	}
	dir, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	// Only the current directory is searched. Walking up to parents used to
	// make subdirectories convenient, but it silently attached a huge parent
	// index (for example a home directory) to a small working directory.
	for _, candidateName := range names {
		candidate := filepath.Join(dir, candidateName)
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate
		}
	}
	return ""
}

// ResolveRoot turns an optional directory argument into an absolute path.
func ResolveRoot(arg string) (string, error) {
	if strings.TrimSpace(arg) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("app: resolve working directory: %w", err)
		}
		return wd, nil
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", fmt.Errorf("app: resolve %q: %w", arg, err)
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("app: stat %s: %w", abs, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("app: %s is not a directory", abs)
	}
	return abs, nil
}

// ResolveIndexPath returns the explicit output path or the default vector
// file inside root.
func ResolveIndexPath(root, out string, cfg *config.Config) string {
	if strings.TrimSpace(out) != "" {
		if abs, err := filepath.Abs(out); err == nil {
			return abs
		}
		return out
	}
	name := index.DefaultFileName
	if cfg != nil && cfg.IndexFileName != "" {
		name = cfg.IndexFileName
	}
	return filepath.Join(root, name)
}

// Ready reports whether an index and an agent are available.
func (a *App) Ready() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.store != nil && a.runner != nil
}

// Root returns the directory the index is relative to.
func (a *App) Root() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store != nil {
		return a.store.Root()
	}
	return a.root
}

// IndexPath returns the active vector file path.
func (a *App) IndexPath() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.indexPath
}

// Config returns the active settings.
func (a *App) Config() *config.Config {
	return a.cfg
}

// LastMeta returns diagnostics from the most recent Ask call. Headless
// consumers need these signals to tell a clean answer from a degraded route.
func (a *App) LastMeta() agent.AnswerMeta {
	a.mu.RLock()
	runner := a.runner
	a.mu.RUnlock()
	if m, ok := runner.(agent.MetaAnswerer); ok {
		return m.LastMeta()
	}
	return agent.AnswerMeta{}
}

// Progress phase values. LoadingModel is emitted before the embedder is
// created; models are provisioned on request, never by a question.
const (
	ProgressLoadingModel = "loading_model"
	ProgressScanning     = "scanning"
	ProgressIndexing     = "indexing"
	ProgressSaving       = "saving"
	ProgressDone         = "done"
)

// Progress is one indexing checkpoint. The TUI renders it under a spinner.
type Progress struct {
	Phase      string // ProgressLoadingModel | ProgressScanning | ProgressIndexing | ProgressSaving | ProgressDone
	FilesDone  int
	FilesTotal int
	Chunks     int
	Current    string
}

// Preflight runs a bounded, read-only scan before any indexing. It never reads
// file contents and never writes anything.
func Preflight(root string) (scan.Report, error) {
	abs, err := ResolveRoot(root)
	if err != nil {
		return scan.Report{}, err
	}
	return scan.Scan(abs, scan.DefaultLimits())
}

// Build performs a full index of root and writes the vector file to out.
func (a *App) Build(ctx context.Context, root, out string) (int, error) {
	return a.build(ctx, root, out, nil)
}

// BuildWithProgress is Build with a progress callback for the confirmation
// screen. A nil callback is allowed.
func (a *App) BuildWithProgress(ctx context.Context, root, out string, on func(Progress)) (int, error) {
	return a.build(ctx, root, out, on)
}

func (a *App) build(ctx context.Context, root, out string, on func(Progress)) (int, error) {
	// A build is a command the user asked for, but it still must not fetch a
	// model behind their back: provisioning happens on the boot screen or via
	// `kbcli model download`.
	if a.NeedsEmbedModel() {
		return 0, fmt.Errorf("model %s is not downloaded; run 'kbcli model download'", embedModelRef(a.cfg))
	}
	report := func(p Progress) {
		if on != nil {
			on(p)
		}
	}
	absRoot, err := ResolveRoot(root)
	if err != nil {
		return 0, err
	}
	outPath := ResolveIndexPath(absRoot, out, a.cfg)
	a.mu.RLock()
	eng := a.eng
	a.mu.RUnlock()
	if eng == nil {
		return 0, errors.New("app: the engine is closed")
	}
	// A model with an input limit caps chunks at split time. The engine owns
	// the loader, so the note is taken from the models it has loaded at the
	// first progress callback that names one.
	noted := false
	noteTokens := func() {
		if noted {
			return
		}
		for _, m := range eng.Models() {
			if m.MaxTokens > 0 {
				fmt.Fprintf(os.Stderr, "kbcli: %s caps chunks at %d tokens; chunk_size=%d is bounded at split time\n", a.cfg.Embedder, m.MaxTokens, a.cfg.ChunkSize)
				noted = true
				return
			}
		}
	}
	info, err := eng.Index(ctx, hostKB(absRoot, outPath), indexOptions(a.cfg), func(p engine.Progress) {
		noteTokens()
		report(Progress{
			Phase:      p.Phase,
			FilesDone:  p.FilesDone,
			FilesTotal: p.FilesTotal,
			Chunks:     p.Chunks,
			Current:    p.Current,
		})
	})
	if err != nil {
		return 0, err
	}
	// Remember which vector file belongs to this workspace. This is metadata
	// only: the build has already succeeded, so a settings write failure must
	// not misreport an otherwise successful build. Log it and carry on.
	ws := a.settings.Get(absRoot)
	ws.IndexPath = outPath
	if ws.Mode == "" {
		ws.Mode = settings.ModeGlobal
	}
	if err := a.settings.Set(absRoot, ws); err != nil {
		fmt.Fprintf(os.Stderr, "kbcli: could not record workspace settings: %v\n", err)
	}
	// A zero-chunk build writes nothing, so there is nothing to install: the
	// session keeps whatever index it had already loaded.
	if info.Chunks == 0 {
		report(Progress{Phase: ProgressDone, FilesTotal: info.Files, Chunks: info.Chunks})
		return 0, nil
	}
	if err := a.install(absRoot, outPath); err != nil {
		return 0, err
	}
	report(Progress{Phase: ProgressDone, FilesTotal: info.Files, Chunks: info.Chunks})
	return info.Chunks, nil
}

// Reindex rebuilds the whole index from its recorded root.
func (a *App) Reindex(ctx context.Context) (int, error) {
	return a.ReindexWithProgress(ctx, nil)
}

// ReindexWithProgress is Reindex with the same progress stream as a first
// build. A nil callback is allowed.
func (a *App) ReindexWithProgress(ctx context.Context, on func(Progress)) (int, error) {
	root := a.Root()
	out := a.IndexPath()
	if out == "" {
		out = ResolveIndexPath(root, "", a.cfg)
	}
	return a.BuildWithProgress(ctx, root, out, on)
}

// Update incrementally re-indexes target, which may be a directory or one
// file. Unchanged files are skipped by SHA-256; deleted files are dropped.
func (a *App) Update(ctx context.Context, target string) (int, error) {
	a.mu.RLock()
	store, eng, root, indexPath := a.store, a.eng, a.root, a.indexPath
	a.mu.RUnlock()
	if store == nil || eng == nil || indexPath == "" {
		return 0, errors.New("no kbcli index found; run 'kbcli index <dir>' first")
	}
	info, err := eng.Update(ctx, hostKB(root, indexPath), target, "", nil)
	if err != nil {
		return 0, err
	}
	// The engine has written the new file; the host's view of it follows. The
	// done checkpoint is the host's, as it was when it owned the writer.
	if err := a.refreshStore(root, indexPath); err != nil {
		return info.Changed, err
	}
	return info.Changed, nil
}

// Ask answers one question through the engine. The host's session memory and
// the engine's per-answer state meet in the answerer.
func (a *App) Ask(ctx context.Context, history []agent.Turn, question string) (string, []index.Hit, error) {
	a.mu.RLock()
	runner := a.runner
	a.mu.RUnlock()
	if runner == nil {
		return "", nil, errors.New("no kbcli index found; run 'kbcli index <dir>' first")
	}
	return runner.Ask(ctx, history, question)
}

// AskStreamHooked answers one question and delivers the answer text through
// hooks. It is the headless CLI's streaming entry point: the engine streams
// every intent route and every fallback, so the CLI needs no route of its
// own. A runner without streaming support still delivers its answer as one
// delta, so the caller sees the same stream either way.
func (a *App) AskStreamHooked(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (string, []index.Hit, error) {
	a.mu.RLock()
	runner := a.runner
	a.mu.RUnlock()
	if runner == nil {
		return "", nil, errors.New("no kbcli index found; run 'kbcli index <dir>' first")
	}
	if hooked, ok := runner.(agent.HookedStreamAnswerer); ok {
		return hooked.AskStreamHooked(ctx, history, question, hooks)
	}
	if streamed, ok := runner.(agent.StreamAnswerer); ok {
		return streamed.AskStream(ctx, history, question, hooks.OnDelta)
	}
	answer, hits, err := runner.Ask(ctx, history, question)
	if err == nil && hooks.OnDelta != nil && answer != "" {
		hooks.OnDelta(answer)
	}
	return answer, hits, err
}

// Search returns ranked evidence without invoking the agent. The engine runs
// the same retrieval pipeline the chat TUI uses, so every query-time knob
// applies to `kbcli search` as well.
func (a *App) Search(ctx context.Context, query string, k int) ([]index.Hit, error) {
	a.mu.RLock()
	store, eng, root, indexPath, cfg := a.store, a.eng, a.root, a.indexPath, a.cfg
	a.mu.RUnlock()
	if store == nil || eng == nil {
		return nil, errors.New("no kbcli index found; run 'kbcli index <dir>' first")
	}
	opts := queryOptions(cfg)
	if k > 0 {
		opts.TopK = k
	}
	out, err := eng.Search(ctx, engine.SearchRequest{
		KBs:     []engine.KB{hostKB(root, indexPath)},
		Query:   query,
		Model:   buildModel(cfg),
		Profile: engine.Profile(cfg.Profile),
		Options: opts,
		Policy:  engine.PolicyLenient,
	})
	if err != nil {
		return nil, err
	}
	return hostHits(out.Hits), nil
}

// IndexStale reports whether the index was built with different index-affecting
// settings than the effective configuration. A legacy version-1 vector file
// (empty build signature) is never reported stale.
func (a *App) IndexStale() (bool, []string) {
	a.mu.RLock()
	store, eng, root, indexPath, cfg := a.store, a.eng, a.root, a.indexPath, a.cfg
	a.mu.RUnlock()
	if store == nil || eng == nil {
		return false, nil
	}
	status, err := eng.Status(context.Background(), []engine.KB{hostKB(root, indexPath)}, statusRequest(cfg))
	if err != nil || len(status) == 0 {
		return false, nil
	}
	return status[0].State == engine.KBStale, status[0].Index.StaleFields
}

// LoadSettings returns an editable draft of the effective configuration plus
// the metadata the settings screen needs.
func (a *App) LoadSettings() (*config.Config, tui.SettingsInfo, error) {
	root := a.Root()
	stale, staleFields := a.IndexStale()
	a.mu.RLock()
	draft := a.cfg.Clone()
	global := a.global.Clone()
	a.mu.RUnlock()
	info := tui.SettingsInfo{
		Root:        root,
		Mode:        a.settings.Get(root).Mode,
		Overrides:   a.settings.OverrideKeys(root),
		Global:      global,
		FilePath:    a.settings.Path(),
		IndexStale:  stale,
		StaleFields: staleFields,
	}
	return draft, info, nil
}

// SaveSettings persists an edited configuration draft. In global mode the
// draft becomes the new config.yaml; in workspace mode only the marked fields
// are stored as sparse overrides. It returns whether a re-index is needed.
func (a *App) SaveSettings(draft *config.Config, mode string, overrides map[string]bool) (tui.ApplyResult, error) {
	var result tui.ApplyResult

	draft.Normalize()
	if err := draft.Validate(); err != nil {
		return result, fmt.Errorf("app: validate settings: %w", err)
	}

	before := a.cfg.Clone()
	changed := config.IndexAffectingChanges(before, draft)
	// A profile switch changes the effective retrieval tier even when the
	// profile rules leave every index field untouched. Ask for a rebuild so
	// the vectors match the tier the user just selected.
	if config.EffectiveProfile(before) != config.EffectiveProfile(draft) {
		changed = append(changed, "profile")
	}
	result.ReindexRequired = len(changed) > 0
	result.ChangedFields = changed

	if mode != settings.ModeGlobal && mode != settings.ModeWorkspace {
		return result, fmt.Errorf("app: invalid settings mode %q", mode)
	}

	root := a.Root()
	ws := a.settings.Get(root)
	ws.Mode = mode

	if mode == settings.ModeGlobal {
		if err := draft.Save(); err != nil {
			return result, fmt.Errorf("app: save global config: %w", err)
		}
		a.mu.Lock()
		a.global = draft.Clone()
		a.mu.Unlock()
		// Keep ws.Overrides: they are inactive in global mode but retained so
		// switching back to workspace mode restores the user's choices.
	} else {
		sparse := make(map[string]any)
		for key, marked := range overrides {
			if !marked {
				continue
			}
			v, err := draft.GetField(key)
			if err != nil {
				return result, fmt.Errorf("app: read override %s: %w", key, err)
			}
			sparse[key] = overrideValue(v)
		}
		ws.Overrides = sparse
	}

	if err := a.settings.Set(root, ws); err != nil {
		return result, fmt.Errorf("app: persist workspace settings: %w", err)
	}

	effective, err := a.settings.Resolve(a.global, root)
	if err != nil {
		return result, fmt.Errorf("app: resolve settings: %w", err)
	}

	// Install the effective config under the lock; the engine needs no rebuild
	// when only query-time settings change.
	a.mu.Lock()
	sessionChanged := a.cfg.SessionEnabled != effective.SessionEnabled
	a.cfg = effective
	lang := i18n.Parse(effective.Language)
	if sessionChanged {
		a.sess = openSession(effective, root)
	} else if a.sess != nil {
		a.sess.SetLang(lang)
	}
	store, indexPath := a.store, a.indexPath
	a.mu.Unlock()

	if store != nil {
		if err := a.install(root, indexPath); err != nil {
			return result, err
		}
	}

	if len(changed) > 0 {
		result.Message = fmt.Sprintf("settings saved; %s changed - run :reindex to rebuild the index", strings.Join(changed, ", "))
	} else {
		result.Message = "settings saved"
	}
	return result, nil
}

// overrideValue converts a typed config value into a type the settings store
// accepts. encoding/json yields string/float64/bool/json.Number, so a Go int
// must become float64: otherwise a Resolve on the same store instance would
// reject it as an unsupported type.
func overrideValue(v any) any {
	if n, ok := v.(int); ok {
		return float64(n)
	}
	return v
}

// setupProbeTimeout bounds the first-run connectivity check so an unreachable
// endpoint never blocks the TUI for long.
const setupProbeTimeout = 5 * time.Second

// setupProbeEndpoint is replaceable in tests to keep the wizard offline. Any
// HTTP response counts as reachable: a 401 or 404 still proves the host and
// port answer, while a transport error means the endpoint is unusable.
var setupProbeEndpoint = func(baseURL string, timeout time.Duration) error {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return errors.New("empty base_url")
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(base)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return nil
}

// SetupApply persists the first-run wizard draft and rebuilds every object
// that captured the old config snapshot. Without the rebuild, buildModel
// would keep the empty API key for the rest of the session.
//
// skipCheck bypasses the connectivity probe. The returned status is shown in
// the chat pane; a non-nil error means persistence failed and the wizard must
// stay open.
func (a *App) SetupApply(draft *config.Config, skipCheck bool) (string, error) {
	if draft == nil {
		return "", errors.New("app: nil setup draft")
	}
	draft.Normalize()
	if err := draft.Validate(); err != nil {
		return "", fmt.Errorf("app: validate setup: %w", err)
	}

	lang := i18n.Parse(draft.Language)
	status := ""
	if !skipCheck {
		if err := setupProbeEndpoint(draft.BaseURL, setupProbeTimeout); err != nil {
			status = lang.T("setup.offline_warn")
		}
	}
	if status == "" && !skipCheck {
		status = lang.T("setup.saved_prefix")
	}
	if skipCheck {
		status = lang.T("setup.skipped")
	}

	if err := draft.Save(); err != nil {
		return "", fmt.Errorf("app: save setup config: %w", err)
	}
	a.mu.Lock()
	a.global = draft.Clone()
	a.cfg = draft.Clone()
	a.mu.Unlock()

	if err := a.rebuildAfterSetup(); err != nil {
		return "", err
	}
	return status, nil
}

// rebuildAfterSetup swaps in a new answerer and session built from the
// updated config. With no index there is nothing to rebuild; the next :index
// builds those objects from the new cfg anyway.
func (a *App) rebuildAfterSetup() error {
	a.mu.RLock()
	store, indexPath, root := a.store, a.indexPath, a.root
	a.mu.RUnlock()
	if store == nil {
		return nil
	}
	a.mu.Lock()
	a.sess = openSessionQuiet(a.cfg, root)
	a.mu.Unlock()
	return a.install(root, indexPath)
}

// NeedsSetup reports whether the first-run API key wizard should open.
// A configured key or an explicitly dismissed wizard suppresses it.
func (a *App) NeedsSetup() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return strings.TrimSpace(a.cfg.APIKey) == "" && !a.cfg.SetupDone
}

// TUI starts the two-pane chat interface.
func (a *App) TUI() error {
	a.mu.RLock()
	store, runner, sink, indexPath := a.store, a.runner, a.sink, a.indexPath
	a.mu.RUnlock()
	// Models are provisioned on the first question, not at startup. The TUI
	// checks NeedsModel on submit; a missing model opens the progress modal
	// and the question is replayed after the download succeeds.
	needsModel := func() bool { return a.NeedsEmbedModel() || a.NeedsRerankModel() }
	ensureModel := func(progress func(tui.ModelProgress)) error {
		return a.provisionModels(context.Background(), progress)
	}
	return runTUI(tui.Options{
		NeedsModel:         needsModel,
		EnsureModel:        ensureModel,
		ModelDownloadBytes: ModelDownloadBytes,
		Config:             a.cfg,
		Store:              store,
		Runner:             runner,
		Sink:               sink,
		IndexPath:          indexPath,
		OnCommand:          a.HandleCommand,
		NewWindow:          a.NewWindow,
		SetupNeeded:        a.NeedsSetup(),
		SetupApply:         a.SetupApply,
		Refresh: func() (index.Store, agent.Answerer) {
			a.mu.RLock()
			defer a.mu.RUnlock()
			return a.store, a.runner
		},
		LoadSettings: a.LoadSettings,
		SaveSettings: a.SaveSettings,
		TestRemote: func(kind string) (string, error) {
			a.mu.RLock()
			cfg := a.cfg.Clone()
			a.mu.RUnlock()
			return TestRemote(context.Background(), cfg, kind)
		},
		Preflight: Preflight,
		RunIndex: func(root string, progress func(tui.IndexProgress)) (int, error) {
			out := ResolveIndexPath(root, "", a.cfg)
			return a.BuildWithProgress(context.Background(), root, out, func(p Progress) {
				progress(tui.IndexProgress{
					Phase:      p.Phase,
					FilesDone:  p.FilesDone,
					FilesTotal: p.FilesTotal,
					Chunks:     p.Chunks,
					Current:    p.Current,
				})
			})
		},
		ReindexWithProgress: func(progress func(tui.IndexProgress)) (int, error) {
			return a.ReindexWithProgress(context.Background(), func(p Progress) {
				progress(tui.IndexProgress{
					Phase:      p.Phase,
					FilesDone:  p.FilesDone,
					FilesTotal: p.FilesTotal,
					Chunks:     p.Chunks,
					Current:    p.Current,
				})
			})
		},
		WorkspaceRoot: a.root,
		Version:       a.version,
	})
}

// provisionModels runs on the boot screen. It provisions the neural embedder
// first and the managed cross-encoder second, and blocks chat until both are
// present. A profile that needs neither opens no boot screen.
func (a *App) provisionModels(ctx context.Context, onProgress func(tui.ModelProgress)) error {
	report := func(p tui.ModelProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	if _, err := a.EnsureEmbedModel(ctx, report); err != nil {
		return err
	}
	_, err := a.EnsureRerankModel(ctx, func(p model.Progress) {
		report(tui.ModelProgress{
			Phase:      p.Phase,
			File:       p.File,
			Downloaded: p.Downloaded,
			Total:      p.Total,
			FilesDone:  p.FilesDone,
			FilesTotal: p.FilesTotal,
		})
	})
	return err
}

// HandleCommand implements the in-TUI command language.
func (a *App) HandleCommand(line string) (string, error) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), ":"))
	if line == "" {
		return "", nil
	}
	fields := strings.Fields(line)
	switch strings.ToLower(fields[0]) {
	case "help":
		return "commands: :reindex | :update [path] | :settings | :stale | :clear | :q | :help", nil
	case "clear":
		return "", nil
	case "settings", "config", "index":
		// The TUI opens these screens locally; these aliases only reach this
		// handler as a fallback, so return a hint instead of an error.
		return "settings are managed in the :settings screen", nil
	case "stale":
		stale, changed := a.IndexStale()
		if stale {
			return fmt.Sprintf("index is STALE - %s changed; run :reindex", strings.Join(changed, ", ")), nil
		}
		return "index is up to date", nil
	case "reindex":
		start := time.Now()
		n, err := a.Reindex(context.Background())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("reindex done: %d chunks in %s -> %s", n, time.Since(start).Round(time.Millisecond), a.IndexPath()), nil
	case "update":
		target := ""
		if len(fields) > 1 {
			target = strings.Join(fields[1:], " ")
		}
		start := time.Now()
		n, err := a.Update(context.Background(), target)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("update done: %d files changed in %s (index: %d chunks)", n, time.Since(start).Round(time.Millisecond), a.storeLen()), nil
	default:
		return "", fmt.Errorf("unknown command %q (try :help)", fields[0])
	}
}

func (a *App) storeLen() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store == nil {
		return 0
	}
	return a.store.Len()
}

// hostKB is the knowledge base of one index file as the engine names it. The
// host's stable ID is the workspace's base name, which is also what the
// headless search envelope reports as "kb".
func hostKB(root, indexPath string) engine.KB {
	return engine.KB{ID: filepath.Base(root), Root: root, IndexPath: indexPath}
}

// install binds the host's read-only view of an index file and a fresh
// answerer to the current configuration. The engine owns all writes and
// opens the same file on demand.
func (a *App) install(root, indexPath string) error {
	a.mu.RLock()
	eng, cfg, sess, sink := a.eng, a.cfg, a.sess, a.sink
	a.mu.RUnlock()
	if eng == nil {
		return errors.New("app: the engine is closed")
	}
	if _, err := eng.Status(context.Background(), []engine.KB{hostKB(root, indexPath)}, statusRequest(cfg)); err != nil {
		return fmt.Errorf("app: status index %s: %w", indexPath, err)
	}
	store, err := openRootStore(indexPath, root)
	if err != nil {
		return fmt.Errorf("app: load index %s: %w", indexPath, err)
	}
	a.mu.Lock()
	a.root = root
	a.indexPath = indexPath
	a.store = store
	a.runner = newAnswerer(cfg, eng, hostKB(root, indexPath), sink, sess, a.bg)
	a.mu.Unlock()
	return nil
}

// refreshStore re-reads the file after an engine write, keeping the host's
// view and its answerer in step with the engine's live index.
func (a *App) refreshStore(root, indexPath string) error {
	store, err := openRootStore(indexPath, root)
	if err != nil {
		return fmt.Errorf("app: reload index %s: %w", indexPath, err)
	}
	a.mu.Lock()
	a.store = store
	a.mu.Unlock()
	return nil
}

// Chunks returns a defensive copy of every indexed chunk. The eval command
// uses it to build a self-retrieval smoke test without an LLM or a model
// download. A nil store returns nil.
func (a *App) Chunks() []index.Chunk {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store == nil {
		return nil
	}
	return a.store.Chunks()
}

// Sources returns sorted relative source paths, useful for diagnostics.
func (a *App) Sources() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.store == nil {
		return nil
	}
	m := a.store.Sources()
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return info.Main.Version
}
