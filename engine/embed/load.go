package embed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Progress is one checkpoint from the host-injected downloader. It mirrors
// the host's model-store progress without depending on that package.
type Progress struct {
	File                  string
	Downloaded, Total     int64
	FilesDone, FilesTotal int
}

// FetchFunc downloads modelID into dir. The host supplies it: this module is
// self-contained and never imports the root product's downloader.
type FetchFunc func(ctx context.Context, modelID, dir string, progress func(Progress)) error

// LoadOptions names everything Load needs to find and open a model. Every
// value is passed in: Load reads the environment only to find out where rembed
// itself would look, and never writes it.
type LoadOptions struct {
	CacheDir      string // model cache root; "" = rembed's own lookup
	Workers       int    // passed to rembed; 0 = rembed's default
	AllowDownload bool
	Fetch         FetchFunc // nil means no downloader was supplied by the host
}

var (
	// ErrModelMissing reports a model that is not in the cache and that Load
	// will not download: either opts.AllowDownload is false, or no downloader
	// was injected into opts.
	ErrModelMissing = errors.New("embed: model is not in the cache and downloading is not allowed")
	// ErrModelUnsupported reports a provider Load does not know, or a model
	// it cannot use at all.
	ErrModelUnsupported = errors.New("embed: unsupported embedder or model")
)

// Load builds an embedder for the named provider. modelRef is ignored by the
// local provider. A neural model is always read from a directory on disk:
// when it is missing, the host's Fetch provisions it under opts.CacheDir, and
// rembed is never handed a Hub model id that could start its own download.
// Unlike New, Load takes its options as arguments and never changes the
// process environment.
func Load(ctx context.Context, provider, modelRef string, opts LoadOptions, progress func(Progress)) (Embedder, error) {
	if progress == nil {
		progress = func(Progress) {}
	}
	switch provider {
	case ProviderLocal:
		return newLocal(), nil
	case ProviderRembed:
		ref := resolveRembedRef(modelRef)
		loadRef, err := rembedLoadRef(ctx, ref, opts, progress)
		if err != nil {
			return nil, err
		}
		return newRembed(ref, loadRef, opts.Workers)
	default:
		return nil, fmt.Errorf("embed: unknown provider %q (valid providers: %q, %q): %w",
			provider, ProviderLocal, ProviderRembed, ErrModelUnsupported)
	}
}

// DomainVersion returns the retrieval-domain key an embedder built by Load for
// these arguments reports from Version, which is the key an index header
// stores. It is derived from the arguments alone and never loads a model. A
// provider Load does not know has no domain, and gets an empty string.
func DomainVersion(provider, modelRef string) string {
	switch provider {
	case ProviderLocal:
		return LocalVersion
	case ProviderRembed:
		return rembedVersion(resolveRembedRef(modelRef))
	}
	return ""
}

// rembedLoadRef returns what Load hands to rembed.Load for the model named by
// ref, which must already be resolved. In order:
//
//   - ref names a directory: that directory. rembed reads it from disk and
//     never touches the network.
//   - A cache holds the model: its directory, for the same reason. The cache
//     root is opts.CacheDir when it is set, else rembedCacheRoot.
//   - Otherwise, with downloads allowed and a host Fetch, the model is
//     downloaded into that cache directory and loaded from there.
//   - Otherwise nothing is opened: ErrModelMissing. No Hub model id ever
//     reaches rembed.Load.
func rembedLoadRef(ctx context.Context, ref string, opts LoadOptions, progress func(Progress)) (string, error) {
	if !strings.HasPrefix(ref, "hf:") {
		if fi, err := os.Stat(ref); err == nil && fi.IsDir() {
			return ref, nil
		}
	}
	leaf := rembedCacheLeaf(ref)
	if leaf == "" {
		return "", fmt.Errorf("%w: %s is neither a model directory nor a Hub model id", ErrModelMissing, ref)
	}
	root := opts.CacheDir
	if root == "" {
		var err error
		if root, err = rembedCacheRoot(ref); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(root, leaf)
	if rembedModelPresent(dir) {
		return dir, nil
	}
	if !opts.AllowDownload {
		return "", fmt.Errorf("%w: %s is not in %s", ErrModelMissing, ref, dir)
	}
	if opts.Fetch == nil {
		return "", fmt.Errorf("%w: no downloader was supplied for %s", ErrModelMissing, ref)
	}
	if err := opts.Fetch(ctx, ref, dir, progress); err != nil {
		return "", fmt.Errorf("embed: download %s: %w", ref, err)
	}
	if !rembedModelPresent(dir) {
		return "", fmt.Errorf("%w: %s is not in %s after the download", ErrModelMissing, ref, dir)
	}
	return dir, nil
}

// rembedCacheRoot returns the root of the cache a model is looked up in when
// LoadOptions.CacheDir is empty. An explicitly configured REMBED_CACHE comes
// first, then the user cache directory, which is where rembed itself would
// download. A host that ships a model beside its binary passes that
// directory as LoadOptions.CacheDir; this package never looks for it.
func rembedCacheRoot(ref string) (string, error) {
	if env := os.Getenv("REMBED_CACHE"); env != "" {
		return env, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("embed: resolve user cache dir for rembed: %w", err)
	}
	return filepath.Join(cache, "rembed"), nil
}
