package embed

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadOptions names everything Load needs to find and open a model. Every
// value is passed in: Load reads the environment only to find out where rembed
// itself would look, and never writes it.
type LoadOptions struct {
	CacheDir      string // model cache root; "" = rembed's own lookup
	Workers       int    // passed to rembed; 0 = rembed's default
	AllowDownload bool
}

var (
	// ErrModelMissing reports a model that is not in the cache and that Load
	// will not download: either opts.AllowDownload is false, or the model
	// would have to be fetched into an explicit CacheDir, which only kbcli's
	// own downloader can do and kbcli does not have one yet.
	ErrModelMissing = errors.New("embed: model is not in the cache and downloading is not allowed")
	// ErrModelUnsupported reports a provider Load does not know, or a model
	// it cannot use at all.
	ErrModelUnsupported = errors.New("embed: unsupported embedder or model")
)

// Load builds an embedder for the named provider. modelRef is ignored by the
// local provider. A neural model is read from a directory on disk; see
// rembedLoadRef for where Load looks and when it lets rembed download one.
// Unlike New, Load takes its options as arguments and never changes the
// process environment.
func Load(provider, modelRef string, opts LoadOptions) (Embedder, error) {
	switch provider {
	case ProviderLocal:
		return newLocal(), nil
	case ProviderRembed:
		ref := resolveRembedRef(modelRef)
		loadRef, err := rembedLoadRef(ref, opts)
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
//   - Otherwise nothing is opened when opts.AllowDownload is false, or when
//     opts.CacheDir is set: ErrModelMissing. kbcli has no downloader of its
//     own yet, and rembed would fetch into the cache it picks itself, not
//     into opts.CacheDir.
//   - Otherwise ref itself, unchanged: rembed downloads it into the cache it
//     picks itself, exactly as it always did for New.
func rembedLoadRef(ref string, opts LoadOptions) (string, error) {
	if !strings.HasPrefix(ref, "hf:") {
		if fi, err := os.Stat(ref); err == nil && fi.IsDir() {
			return ref, nil
		}
	}
	checked := ""
	if leaf := rembedCacheLeaf(ref); leaf != "" {
		root := opts.CacheDir
		if root == "" {
			var err error
			if root, err = rembedCacheRoot(ref); err != nil {
				return "", err
			}
		}
		checked = filepath.Join(root, leaf)
		if rembedModelPresent(checked) {
			return checked, nil
		}
	}
	if !opts.AllowDownload || opts.CacheDir != "" {
		if checked == "" {
			return "", fmt.Errorf("%w: %s is neither a model directory nor a Hub model id", ErrModelMissing, ref)
		}
		return "", fmt.Errorf("%w: %s is not in %s", ErrModelMissing, ref, checked)
	}
	return ref, nil
}

// rembedCacheRoot returns the root of the cache a model is looked up in when
// LoadOptions.CacheDir is empty. An explicitly configured REMBED_CACHE comes
// first, as it always has for New, then a bundled offline archive beside the
// executable, then the user cache directory, which is where rembed itself
// downloads.
func rembedCacheRoot(ref string) (string, error) {
	if env := os.Getenv("REMBED_CACHE"); env != "" {
		return env, nil
	}
	if bundled := bundledRembedCache(ref); bundled != "" {
		return bundled, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("embed: resolve user cache dir for rembed: %w", err)
	}
	return filepath.Join(cache, "rembed"), nil
}
