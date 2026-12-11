package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/tui"
)

// FetchModel is the root product's downloader seam, injected into the engine.
// It is a variable so tests can serve a small model without the Hub.
var FetchModel = func(ctx context.Context, spec model.Spec, progress func(model.Progress)) error {
	return FetchEmbedModel(ctx, spec, progress)
}

// FetchEmbedModel is the download seam tests stub. FetchModel delegates to it
// so a stubbed embedder downloader reaches the engine.
var FetchEmbedModel = func(ctx context.Context, spec model.Spec, progress func(model.Progress)) error {
	return model.Fetch(ctx, spec, progress)
}

// executableDir is the directory holding the running binary. It is a package
// variable so a test can point the bundled-model lookup at a synthetic
// offline archive. The engine never makes this lookup: the host does.
var executableDir = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// bundledCacheDir returns the rembed cache directory of a complete offline
// archive shipped beside the binary, or "" when there is none. The engine is
// given that directory explicitly; it never looks beside its own executable.
func bundledCacheDir() string {
	root := executableDir()
	if root == "" {
		return ""
	}
	leaf := bundledModelLeaf(embed.DefaultRembedRef)
	if leaf == "" {
		return ""
	}
	dir := filepath.Join(root, "model", "rembed", leaf)
	spec := model.Spec{Kind: model.Embedder, Ref: embed.DefaultRembedRef, Dir: dir}
	if !model.Complete(spec) {
		return ""
	}
	return filepath.Join(root, "model", "rembed")
}

// bundledModelLeaf is the cache directory name rembed gives a Hub model id:
// the id with every "/" replaced by "--". An unsafe ref never names a
// directory under the bundle.
func bundledModelLeaf(ref string) string {
	name := strings.TrimPrefix(ref, "hf:")
	if filepath.IsAbs(name) || !strings.Contains(name, "/") || strings.Contains(name, "..") {
		return ""
	}
	leaf := strings.ReplaceAll(name, "/", "--")
	if leaf == "" || strings.ContainsAny(leaf, `\/:`) {
		return ""
	}
	return leaf
}

// bundledRerankerModelDir returns the complete reranker tree of a full offline
// archive beside the executable, or "" when there is none. The directory is
// used directly: a bundled model needs no copy, no user selection and no
// profile-specific setup.
func bundledRerankerModelDir(name string) string {
	root := executableDir()
	if root == "" {
		return ""
	}
	clean := strings.TrimSpace(strings.ReplaceAll(name, `\`, "/"))
	if clean == "" || filepath.IsAbs(clean) {
		return ""
	}
	for _, segment := range strings.Split(clean, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, "\x00:") {
			return ""
		}
	}
	leaf := filepath.Base(clean)
	dir := filepath.Join(root, "model", leaf)
	spec := model.Spec{Kind: model.Reranker, Ref: name, Dir: dir}
	if !model.Complete(spec) {
		return ""
	}
	return dir
}

// ModelRoot is the directory kbcli owns for its models: ~/.kbcli/model.
func ModelRoot() string {
	dir, _ := config.Dir()
	return filepath.Join(dir, "model")
}

// EmbedCacheDir is the cache root handed to the engine. A complete offline
// archive beside the executable keeps today's rule; otherwise downloads go
// under ModelRoot()/rembed.
func EmbedCacheDir() string {
	if bundle := bundledCacheDir(); bundle != "" {
		return bundle
	}
	return filepath.Join(ModelRoot(), "rembed")
}

// engineOptions is the host's engine configuration. The cache is the model
// directory kbcli owns; the root downloader is injected because the engine is
// a self-contained module. AllowDownload stays true for an explicit Index:
// no question may download, and the commands check the model first.
func (a *App) engineOptions() engine.Options { return sharedEngineOptions(a.cfg) }

// remoteDescriptor builds the runtime descriptor of the configured remote
// embedder. Static model attributes and transport values come from config;
// nothing here is persisted into an index file.
func remoteDescriptor(cfg *config.Config) embed.Descriptor {
	return embed.Descriptor{
		Provider:       embed.ProviderRemote,
		Ref:            strings.TrimSpace(cfg.EmbedModel),
		Dim:            cfg.EmbedDim,
		Domain:         "v1",
		QueryPrefix:    cfg.EmbedPrefixQuery,
		DocumentPrefix: cfg.EmbedPrefixDocument,
		Precision:      "fp32",
		Provision:      embed.ProvisionRemote,
		BaseURL:        cfg.EmbedBaseURL,
		APIKey:         cfg.EmbedAPIKey,
		Timeout:        time.Duration(cfg.TimeoutSeconds) * time.Second,
		Dialect:        cfg.EmbedDialect,
	}
}

// sharedEngineOptions is the engine configuration of a host. A remote
// embedder is registered by ref and named as the current model, so the engine
// loads it for an index header and compares stale fields against it. A nil or
// non-remote config registers nothing.
func sharedEngineOptions(cfg *config.Config) engine.Options {
	opts := engine.Options{
		CacheDir: EmbedCacheDir(), AllowDownload: true, Workers: 0,
		ModelFetch:      FetchModel,
		ModelStateFile:  downloadStatePath(),
		ModelBundleRoot: executableDir(),
	}
	if cfg != nil && cfg.Embedder == config.ProviderRemote {
		d := remoteDescriptor(cfg)
		opts.RemoteEmbedders = map[string]embed.Descriptor{d.Ref: d}
		opts.CurrentEmbedder = d
	}
	return opts
}

// embedModelRef is the neural model the configuration selects.
func embedModelRef(cfg *config.Config) string {
	if ref := strings.TrimSpace(cfg.EmbedModel); ref != "" {
		return ref
	}
	return embed.DefaultRembedRef
}

// embedModelDir is the directory of that model under the cache, or "" when
// the reference cannot name one safely.
func embedModelDir(cfg *config.Config) string {
	leaf := bundledModelLeaf(embedModelRef(cfg))
	if leaf == "" {
		return ""
	}
	return filepath.Join(EmbedCacheDir(), leaf)
}

// needsEmbedder reports whether the profile and embedder selection uses a
// downloadable model. The profile rules are the engine's own.
func needsEmbedder(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	resolved, _, _ := engine.ApplyProfileOptions(engine.IndexOptions{
		Profile: engine.Profile(cfg.Profile), Embedder: cfg.Embedder,
	}, engine.QueryOptions{})
	provider := resolved.Embedder
	if provider == "" {
		switch engine.Profile(cfg.Profile) {
		case engine.ProfilePro:
			provider = embed.ProviderRembed
		default:
			provider = embed.ProviderLocal
		}
	}
	return provider == embed.ProviderRembed
}

// NeedsEmbedModel reports whether the selected neural model is missing or
// incomplete. The lite profile never needs one.
func NeedsEmbedModel(cfg *config.Config) bool {
	if !needsEmbedder(cfg) {
		return false
	}
	dir := embedModelDir(cfg)
	return dir == "" || !model.Complete(model.Spec{Kind: model.Embedder, Dir: dir})
}

// NeedsEmbedModel reports whether this app's profile needs a missing model.
func (a *App) NeedsEmbedModel() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return NeedsEmbedModel(a.cfg)
}

// EnsureEmbedModel provisions the selected neural model on request. It
// reports whether any work was done; the next build loads the model on use.
func (a *App) EnsureEmbedModel(ctx context.Context, onProgress func(tui.ModelProgress)) (bool, error) {
	if !a.NeedsEmbedModel() {
		return false, nil
	}
	a.mu.RLock()
	cfg, opts := a.cfg, a.engineOptions()
	a.mu.RUnlock()
	specs := opts.ModelSpecs(indexOptions(cfg), engine.QueryOptions{})
	if len(specs) == 0 {
		return false, fmt.Errorf("app: no embedder model for profile %q", cfg.Profile)
	}
	_, err := engine.EnsureModels(ctx, opts, specs, func(p model.Progress) {
		if onProgress == nil {
			return
		}
		onProgress(tui.ModelProgress{
			Phase: p.Phase, File: p.File,
			Downloaded: p.Downloaded, Total: p.Total,
			FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
		})
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// indexOptions maps the host's configuration onto what an engine build writes.
func indexOptions(cfg *config.Config) engine.IndexOptions {
	return engine.IndexOptions{
		Profile:    engine.Profile(cfg.Profile),
		Embedder:   cfg.Embedder,
		EmbedModel: cfg.EmbedModel,
		Ingest: &engine.IngestOptions{
			ChunkSize:     cfg.ChunkSize,
			ChunkOverlap:  engine.Int(cfg.ChunkOverlap),
			SectionSize:   cfg.SectionSize,
			ChunkStrategy: cfg.ChunkStrategy,
			ExcludeHidden: cfg.ExcludeHidden,
		},
	}
}

// statusRequest is the build the host would make, as Status needs to know what
// an existing index should be compared with.
func statusRequest(cfg *config.Config) engine.StatusRequest {
	return engine.StatusRequest{
		Profile:    engine.Profile(cfg.Profile),
		Embedder:   cfg.Embedder,
		EmbedModel: cfg.EmbedModel,
		Ingest:     indexOptions(cfg).Ingest,
	}
}

// queryOptions maps the host's configuration onto the options of one search or
// ask. The engine fills whatever the configuration leaves at its zero value.
func queryOptions(cfg *config.Config) engine.QueryOptions {
	return engine.QueryOptions{
		TopK:                 cfg.TopK,
		CandidateK:           cfg.CandidateK,
		BM25TopK:             cfg.BM25TopK,
		RetrievalMethod:      cfg.RetrievalMethod,
		HybridVectorWeight:   engine.Float(cfg.HybridVectorWeight),
		RRFK:                 cfg.RRFK,
		BM25K1:               engine.Float(cfg.BM25K1),
		BM25B:                engine.Float(cfg.BM25B),
		MinScore:             cfg.MinScore,
		ContextExpand:        cfg.ContextExpand,
		ContextCharBudget:    cfg.ContextCharBudget,
		ContextMaxChunkChars: cfg.ContextMaxChunkChars,
		RerankEnabled:        cfg.RerankEnabled,
		RerankType:           cfg.RerankType,
		RerankTopN:           cfg.RerankTopN,
		RerankModel:          cfg.RerankModel,
		RerankModelDir:       rerankModelDir(cfg),
		RerankBaseURL:        cfg.RerankBaseURL,
		RerankAPIKey:         cfg.RerankAPIKey,
		RerankDialect:        cfg.RerankDialect,
		RerankTimeout:        time.Duration(cfg.RerankTimeoutSeconds) * time.Second,
		KBLanguage:           cfg.KBLanguage,
		QueryTranslation:     cfg.QueryTranslation,
		QueryTransform:       cfg.QueryTransform,
		MultiQueryCount:      cfg.MultiQueryCount,
		CondenseEnabled:      engine.Bool(cfg.CondenseEnabled),
		IntentMode:           engine.IntentMode(cfg.IntentMode),
		Language:             engine.Lang(cfg.Language),
		Agent:                cfg.Agent,
		MaxToolRounds:        cfg.MaxIterations,
		Timeout:              time.Duration(cfg.TimeoutSeconds) * time.Second,
	}
}

// rerankModelDir is the directory of the managed cross-encoder, unless the
// host gave an explicit path.
func rerankModelDir(cfg *config.Config) string {
	if strings.TrimSpace(cfg.RerankModelPath) != "" {
		return cfg.RerankModelPath
	}
	if dir := bundledRerankerModelDir(cfg.RerankModel); dir != "" {
		return dir
	}
	return config.ModelDir(cfg.RerankModel)
}

// ModelRoot's state file is shared by the download command and status.
func downloadStatePath() string {
	return filepath.Join(ModelRoot(), "download-state.json")
}

// ModelProgress is one download checkpoint the host shows to the user. It
// mirrors the TUI's shape without coupling the model commands to a renderer.
type ModelProgress = tui.ModelProgress

// ModelStatus is one model the current profile needs, as `kbcli status`
// reports it. State is installed, missing, downloading or incomplete.
type ModelStatus struct {
	Kind       string `json:"kind"` // "embedder" | "reranker"
	Model      string `json:"model"`
	Dir        string `json:"dir"`
	State      string `json:"state"`
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	File       string `json:"file"`
	Percent    int    `json:"percent"`
}

// managedRerankModelFor is the managed cross-encoder of cfg, or two empty
// strings when the profile uses a different reranker or an explicit path.
func managedRerankModelFor(cfg *config.Config) (string, string) {
	if cfg == nil || !cfg.RerankEnabled || cfg.RerankType != config.RerankAikit || strings.TrimSpace(cfg.RerankModelPath) != "" {
		return "", ""
	}
	return cfg.RerankModel, rerankModelDir(cfg)
}

// ModelStatus reports every model the profile needs. A state file written by
// another process turns a missing model into downloading or incomplete.
func (a *App) ModelStatus(cfg *config.Config) ([]ModelStatus, error) {
	var state model.State
	if s, err := model.ReadState(downloadStatePath()); err == nil {
		state = s
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("app: read download state: %w", err)
	}
	applyState := func(s *ModelStatus) {
		if state.Model != s.Model || (state.State != "downloading" && state.State != "incomplete") {
			return
		}
		s.State = state.State
		s.Downloaded, s.Total, s.File = state.Downloaded, state.Total, state.File
		if state.Total > 0 {
			s.Percent = int(100 * state.Downloaded / state.Total)
		}
		if s.Percent < 0 {
			s.Percent = 0
		}
		if s.Percent > 100 {
			s.Percent = 100
		}
	}
	var out []ModelStatus
	if needsEmbedder(cfg) {
		ref := embedModelRef(cfg)
		dir := embedModelDir(cfg)
		s := ModelStatus{Kind: "embedder", Model: ref, Dir: dir, State: "missing"}
		if dir != "" && model.Complete(model.Spec{Kind: model.Embedder, Ref: ref, Dir: dir}) {
			s.State = "installed"
		}
		applyState(&s)
		out = append(out, s)
	}
	if name, dir := managedRerankModelFor(cfg); name != "" {
		s := ModelStatus{Kind: "reranker", Model: name, Dir: dir, State: "missing"}
		if model.Complete(model.Spec{Kind: model.Reranker, Ref: name, Dir: dir}) {
			s.State = "installed"
		}
		applyState(&s)
		out = append(out, s)
	}
	return out, nil
}

// ModelDownloadBytes reports the known size of the missing model a settings
// field selects. It returns false when the field needs no download or when the
// reference is custom and kbcli has no published size.
func ModelDownloadBytes(cfg *config.Config, field string) (int64, bool) {
	if cfg == nil {
		return 0, false
	}
	switch field {
	case "embed_model":
		if !NeedsEmbedModel(cfg) {
			return 0, false
		}
		return model.KnownDownloadBytes(model.Embedder, embedModelRef(cfg))
	case "rerank_model":
		name, dir := managedRerankModelFor(cfg)
		if name == "" || model.Complete(model.Spec{Kind: model.Reranker, Ref: name, Dir: dir}) {
			return 0, false
		}
		return model.KnownDownloadBytes(model.Reranker, name)
	}
	return 0, false
}

// downloadStateWriter throttles state writes to one every 200 ms, so a
// byte-level progress stream does not turn into a byte-level disk write.
type downloadStateWriter struct {
	model string
	last  time.Time
}

func (w *downloadStateWriter) progress(p ModelProgress) error {
	now := time.Now()
	if !w.last.IsZero() && now.Sub(w.last) < 200*time.Millisecond {
		return nil
	}
	w.last = now
	return model.WriteState(downloadStatePath(), model.State{
		Model: w.model, State: "downloading",
		Downloaded: p.Downloaded, Total: p.Total, File: p.File,
		UpdatedAt: now.UTC(),
	})
}

func (w *downloadStateWriter) failed(p ModelProgress) error {
	return model.WriteState(downloadStatePath(), model.State{
		Model: w.model, State: "incomplete",
		Downloaded: p.Downloaded, Total: p.Total, File: p.File,
		UpdatedAt: time.Now().UTC(),
	})
}

func (w *downloadStateWriter) clear() { _ = os.Remove(downloadStatePath()) }

// DownloadModel provisions one model by kind. An empty ref uses the model the
// configuration selects. It writes the shared state file while it runs,
// removes it on success and marks it incomplete on failure.
func (a *App) DownloadModel(ctx context.Context, cfg *config.Config, kind, ref string, onProgress func(ModelProgress)) error {
	var spec model.Spec
	switch kind {
	case "embedder":
		modelRef := strings.TrimSpace(ref)
		if modelRef == "" {
			modelRef = embedModelRef(cfg)
		}
		leaf := bundledModelLeaf(modelRef)
		if leaf == "" {
			return fmt.Errorf("app: unsafe model reference %q", modelRef)
		}
		spec = model.Spec{
			Kind: model.Embedder, Ref: modelRef,
			Dir: filepath.Join(EmbedCacheDir(), leaf),
		}
	case "reranker":
		name := strings.TrimSpace(ref)
		dir := ""
		if name == "" {
			name, dir = managedRerankModelFor(cfg)
		} else {
			dir = config.ModelDir(name)
		}
		if name == "" {
			return fmt.Errorf("app: no managed reranker for this profile")
		}
		if bundle := bundledRerankerModelDir(name); bundle != "" {
			dir = bundle
		}
		spec = model.Spec{Kind: model.Reranker, Ref: name, Dir: dir}
	default:
		return fmt.Errorf("app: unknown model kind %q", kind)
	}
	return a.provisionModel(ctx, spec, onProgress)
}

// provisionModel is the single download path for explicit CLI requests. It
// routes through the engine so both kinds use the same fetch seam and the
// same completeness check.
func (a *App) provisionModel(ctx context.Context, spec model.Spec, onProgress func(ModelProgress)) error {
	state := &downloadStateWriter{model: spec.Ref}
	_, err := engine.EnsureModels(ctx, a.engineOptions(), []model.Spec{spec}, func(p model.Progress) {
		progress := ModelProgress{
			Phase: p.Phase, File: p.File,
			Downloaded: p.Downloaded, Total: p.Total,
			FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
		}
		if writeErr := state.progress(progress); writeErr != nil {
			// A status-file write must not fail a successful download;
			// the caller sees the download error instead.
			_, _ = fmt.Fprintf(os.Stderr, "kbcli: write download state: %v\n", writeErr)
		}
		if onProgress != nil {
			onProgress(progress)
		}
	})
	if err != nil {
		_ = state.failed(ModelProgress{})
		return err
	}
	state.clear()
	return nil
}
