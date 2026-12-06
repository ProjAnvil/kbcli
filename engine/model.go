package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

// ModelProgress is one download checkpoint. It is an alias to the model
// package's Progress so hosts see one shape for both model kinds.
type ModelProgress = model.Progress

// loadEmbedderWith is the loader EnsureModel uses: unlike the narrower
// loadEmbedder seam, it passes the caller's context and progress callback.
var defaultLoadEmbedderWith = func(ctx context.Context, provider, modelRef string, opts embed.LoadOptions, progress func(embed.Progress)) (embed.Embedder, error) {
	return embed.Load(ctx, provider, modelRef, opts, progress)
}

var loadEmbedderWith = defaultLoadEmbedderWith

// fetchFor adapts the host's downloader to the embed package. It returns nil
// when no downloader was injected, so a missing model is simply refused.
func (o Options) fetchFor() embed.FetchFunc {
	if o.ModelFetch == nil {
		return nil
	}
	return func(ctx context.Context, modelID, dir string, report func(embed.Progress)) error {
		return o.ModelFetch(ctx, model.Spec{
			Kind: model.Embedder, Ref: modelID, Dir: dir, BundleRoot: o.ModelBundleRoot,
		}, func(p model.Progress) {
			if report == nil {
				return
			}
			report(embed.Progress{
				File: p.File, Downloaded: p.Downloaded, Total: p.Total,
				FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
			})
		})
	}
}

func modelProgressFrom(p embed.Progress) model.Progress {
	return model.Progress{
		Kind: model.Embedder, File: p.File, Downloaded: p.Downloaded, Total: p.Total,
		FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
	}
}

// EnsureModel makes the embedder the profile and options select available
// under opts.CacheDir and loads it. A missing model is downloaded only when
// opts.AllowDownload is true and the host injected a downloader; otherwise it
// is PROFILE_UNSUPPORTED. The embedder is closed again before the call returns:
// this call provisions, the engine loads on use. The explicit profile wins
// over IndexOptions.Profile (spec §19 P59).
func EnsureModel(ctx context.Context, opts Options, profile Profile, index IndexOptions, progress func(ModelProgress)) (ModelInfo, error) {
	index.Profile = profile
	resolved, _, _, err := indexOptionsFor(index)
	if err != nil {
		return ModelInfo{}, err
	}
	loadOpts := embed.LoadOptions{
		CacheDir:      opts.CacheDir,
		Workers:       opts.Workers,
		AllowDownload: opts.AllowDownload,
		Fetch:         opts.fetchFor(),
	}
	report := func(p embed.Progress) {
		if progress != nil {
			progress(modelProgressFrom(p))
		}
	}
	emb, err := loadEmbedderWith(ctx, resolved.Embedder, resolved.EmbedModel, loadOpts, report)
	if err != nil {
		if errors.Is(err, embed.ErrModelMissing) {
			return ModelInfo{}, &Error{Code: CodeProfileUnsupported, Cause: err}
		}
		return ModelInfo{}, loadError(err)
	}
	info := newModelInfo(resolved.Embedder, resolved.EmbedModel, emb, time.Now())
	if closeErr := emb.Close(); closeErr != nil {
		return ModelInfo{}, &Error{
			Code:  CodeModelUnavailable,
			Cause: fmt.Errorf("close provisioned model: %w", closeErr),
		}
	}
	return info, nil
}
