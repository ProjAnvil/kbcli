package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/model"
)

// ModelProgress is one download checkpoint. It is an alias to the model
// package's Progress so hosts see one shape for both model kinds.
type ModelProgress = model.Progress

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

// ModelSpecs resolves every model the given stages need. The embedder comes
// from the profile and the index options; the reranker is present only when
// aikit reranking is selected without an explicit model directory.
func (o Options) ModelSpecs(index IndexOptions, query QueryOptions) []model.Spec {
	resolved, _, _, err := indexOptionsFor(index)
	var specs []model.Spec
	// A remote embedder has no local model tree. It never enters ModelSpecs,
	// EnsureModels or ModelStatus.
	if err == nil && resolved.Embedder == embed.ProviderRembed {
		ref := resolved.EmbedModel
		if ref == "" {
			ref = embed.DefaultRembedRef
		}
		leaf := strings.ReplaceAll(strings.TrimPrefix(ref, "hf:"), "/", "--")
		dir := ""
		if o.CacheDir != "" {
			dir = filepath.Join(o.CacheDir, leaf)
		}
		specs = append(specs, model.Spec{Kind: model.Embedder, Ref: ref, Dir: dir, BundleRoot: o.ModelBundleRoot})
	}
	if query.RerankEnabled && query.RerankType == "aikit" && strings.TrimSpace(query.RerankModelDir) == "" {
		ref := strings.TrimSpace(query.RerankModel)
		if ref == "" {
			ref = model.DefaultRef(model.Reranker)
		}
		specs = append(specs, model.Spec{Kind: model.Reranker, Ref: ref, BundleRoot: o.ModelBundleRoot})
	}
	return specs
}

// EnsureModels provisions the given specs, downloading only when
// AllowDownload is true. A complete model is skipped. It returns the status
// of each spec after provisioning without loading the model into memory.
func EnsureModels(ctx context.Context, opts Options, specs []model.Spec, progress func(model.Progress)) ([]model.Status, error) {
	for _, spec := range specs {
		if strings.TrimSpace(spec.Dir) == "" {
			return nil, &Error{Code: CodeInvalidArgument, Cause: fmt.Errorf("model %q has no directory", spec.Ref)}
		}
		if model.Complete(spec) {
			continue
		}
		if !opts.AllowDownload {
			return nil, &Error{Code: CodeProfileUnsupported, Cause: fmt.Errorf("model %q is missing and downloads are not allowed", spec.Ref)}
		}
		fetch := opts.ModelFetch
		if fetch == nil {
			fetch = func(ctx context.Context, spec model.Spec, report func(model.Progress)) error {
				return model.Fetch(ctx, spec, report)
			}
		}
		if err := fetch(ctx, spec, progress); err != nil {
			return nil, &Error{Code: CodeDownloadFailed, Cause: err}
		}
		if !model.Complete(spec) {
			return nil, &Error{Code: CodeDownloadFailed, Cause: fmt.Errorf("model %q is still incomplete after the download", spec.Ref)}
		}
	}
	return model.Report(specs, opts.ModelStateFile)
}

// ModelStatus reports the state of specs without downloading anything.
func (e *Engine) ModelStatus(specs []model.Spec) []model.Status {
	if err := e.checkOpen(); err != nil {
		return nil
	}
	out, err := model.Report(specs, e.opts.ModelStateFile)
	if err != nil {
		return nil
	}
	return out
}
