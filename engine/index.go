package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/ingest"
)

// The ingest defaults: the values of kbcli's own default configuration. The
// engine cannot import the package that holds them, because it imports the
// engine; task 1.10 pins these against it.
const (
	defaultChunkSize    = 4000
	defaultChunkOverlap = 200
	defaultSectionSize  = 1000
)

// rembedDomainPrefix and rembedDomainSuffix frame the model ref in the
// retrieval domain a neural embedder reports, rembed:<ref>#v2.
const (
	rembedDomainPrefix = "rembed:"
	rembedDomainSuffix = "#" + embed.RembedDomainVersion
)

// resolvedIndex is IndexOptions validated and with every default filled in:
// what an Index builds with.
type resolvedIndex struct {
	Ingest     IngestOptions
	Embedder   string // the provider the embedder is loaded from
	EmbedModel string // the model ref the embedder is loaded with; "" for the local provider
	SourceTag  string
}

// indexOptionsFor validates in and resolves it three ways: what the engine
// builds with, what the file records, and what the profile forced.
//
// An unknown Profile, Embedder or Ingest.ChunkStrategy is INVALID_ARGUMENT. An
// unknown embedder is refused whatever the profile would make of it, so it
// never reaches the loader (ruling P44). A nil Ingest is the defaults.
//
// The signature records the settings as the host gave them, never a resolved
// value: v0.4.1 writes embed_model= for a pro index built without a configured
// model, and that index must not turn stale (decision A6). The model is
// resolved for the loader alone.
func indexOptionsFor(in IndexOptions) (resolvedIndex, index.SignatureInput, []PolicyNote, error) {
	choice, err := embedChoiceFor(in.Profile, in.Embedder)
	if err != nil {
		return resolvedIndex{}, index.SignatureInput{}, nil, err
	}
	ing, err := resolveIngest(in.Ingest)
	if err != nil {
		return resolvedIndex{}, index.SignatureInput{}, nil, err
	}
	// The choice is already what the profile makes of the embedder; the notes
	// say what that cost. A build has no query-time settings, so it reports
	// none of their forced changes.
	_, notes := forceIndexProfile(in)
	if choice.Provider == embed.ProviderRembed {
		if model := strings.TrimSpace(in.EmbedModel); model != "" {
			choice.Model = model
		}
	}
	res := resolvedIndex{Ingest: ing, Embedder: choice.Provider, EmbedModel: choice.Model, SourceTag: in.SourceTag}
	sig := index.SignatureInput{
		ChunkSize:     ing.ChunkSize,
		ChunkOverlap:  *ing.ChunkOverlap,
		SectionSize:   ing.SectionSize,
		ChunkStrategy: ing.ChunkStrategy,
		ExcludeHidden: ing.ExcludeHidden,
		Embedder:      choice.Provider,
		EmbedModel:    in.EmbedModel,
	}
	return res, sig, notes, nil
}

// resolveIngest validates in when the host passed one, then fills its defaults.
func resolveIngest(in *IngestOptions) (IngestOptions, error) {
	if in == nil {
		return withIngestDefaults(IngestOptions{}), nil
	}
	switch in.ChunkStrategy {
	case "", ingest.StrategyAuto, ingest.StrategyFixed:
	default:
		return IngestOptions{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("Ingest.ChunkStrategy %q is not one of %q or %q", in.ChunkStrategy, ingest.StrategyAuto, ingest.StrategyFixed),
		}
	}
	return withIngestDefaults(*in), nil
}

// withIngestDefaults reads every zero of in as the default of its field, as
// IngestOptions documents. ChunkOverlap reads a nil pointer as the default and
// keeps what a pointer holds, and comes back as a pointer, so that what a
// build chunks with is never a nil dereference.
func withIngestDefaults(in IngestOptions) IngestOptions {
	if in.ChunkSize <= 0 {
		in.ChunkSize = defaultChunkSize
	}
	// A nil overlap is the default, and so is a negative one; a pointer to 0 is
	// an overlap of none (spec §19 ruling 14).
	if in.ChunkOverlap == nil || *in.ChunkOverlap < 0 {
		in.ChunkOverlap = Int(defaultChunkOverlap)
	}
	if in.SectionSize <= 0 {
		in.SectionSize = defaultSectionSize
	}
	if in.ChunkStrategy == "" {
		in.ChunkStrategy = ingest.StrategyAuto
	}
	return in
}

// ingestOptions turns ing into what ingest chunks with. It starts from
// ingest.DefaultOptions(), as the app's build does, and adds the token counter
// of the embedder that will embed, so that chunks are capped by the model's
// real limit. A nil emb adds none: a walk needs no counter.
func ingestOptions(ing IngestOptions, emb embed.Embedder, indexPath string) ingest.Options {
	opts := ingest.DefaultOptions()
	opts.ChunkSize, opts.ChunkOverlap, opts.SectionSize = ing.ChunkSize, *ing.ChunkOverlap, ing.SectionSize
	opts.ChunkStrategy, opts.ExcludeHidden = ing.ChunkStrategy, ing.ExcludeHidden
	if counter, ok := embed.TokenCounterOf(emb); ok {
		opts.TokenCounter = counter
	}
	// Never index our own output file.
	opts.ExcludeDir = append(opts.ExcludeDir, filepath.Base(indexPath))
	return opts
}

// fileStateFor reads the state of one file, its hash included: what an Update
// and a Status check compare the index with. It is a package variable so that
// tests can stand in for it, as for loadEmbedder: a file that is gone between
// the walk and this read is otherwise a race to arrange.
var fileStateFor = ingest.FileStateFor

// recordedEmbedder reads the embedder a vector file was built with out of its
// header.
func recordedEmbedder(h index.Header) (embedChoice, error) {
	return recordedEmbedderIn(h.EmbedderVersion)
}

// recordedEmbedderIn is recordedEmbedder over a retrieval domain, as a file's
// header records it or a loaded index reports it: local-v1 for the hash
// embedder, and rembed:<model ref>#v2 for a neural model, which is the ref
// already resolved.
//
// A domain of any other shape is one this kbcli cannot read, and is
// INDEX_INCOMPATIBLE with no choice: another domain version, a provider this
// kbcli does not have, or a ref that is not there. The error names no
// knowledge base; the caller knows which file it read.
func recordedEmbedderIn(domain string) (embedChoice, error) {
	unreadable := func() (embedChoice, error) {
		return embedChoice{}, &Error{
			Code: CodeIndexIncompatible,
			Cause: fmt.Errorf("the index was built with embedder domain %q, which this kbcli cannot read; Index rebuilds it",
				domain),
		}
	}
	var choice embedChoice
	switch {
	case domain == embed.LocalVersion:
		choice.Provider = embed.ProviderLocal
	case strings.HasPrefix(domain, rembedDomainPrefix) && strings.HasSuffix(domain, rembedDomainSuffix):
		choice.Provider = embed.ProviderRembed
		choice.Model = strings.TrimSuffix(strings.TrimPrefix(domain, rembedDomainPrefix), rembedDomainSuffix)
	default:
		return unreadable()
	}
	// The provider is known by now, so the domain can be derived. Where it
	// does not read back to the recorded one, the header was not written the
	// way this kbcli writes it.
	if derived := embed.DomainVersion(choice.Provider, choice.Model); derived != domain {
		return unreadable()
	}
	return choice, nil
}

// Index builds the whole index of one knowledge base. It loads the embedder
// the options select, walks KB.Root, chunks and embeds every supported file,
// stamps the settings and the source tag into the file, saves it to
// KB.IndexPath, and makes the result the knowledge base's live index. An
// index file that is already there is replaced.
//
// Zero chunks, for any reason, is a success that writes no file and leaves one
// that is there untouched (spec §19 ruling 6); the returned Files and Chunks
// say why nothing was built. A file that cannot be parsed fails the call.
//
// progress may be nil. It receives loading_model, scanning, one indexing per
// file and saving, on the caller's goroutine.
//
// The errors are a KB_ROOT_INVALID root; INVALID_ARGUMENT options; the code of
// a model that cannot be loaded, which is PROFILE_UNSUPPORTED when the model
// is absent and nothing may be downloaded; INDEX_FAILED when the folder cannot
// be walked, a file cannot be embedded or the file cannot be written; and
// CANCELED when ctx is cancelled, with nothing written. Every one after the
// options names the knowledge base.
func (e *Engine) Index(ctx context.Context, kb KB, opts IndexOptions, progress func(Progress)) (IndexInfo, error) {
	res, err := e.resolveKB(kb)
	if err != nil {
		return IndexInfo{}, err
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	resolved, signature, notes, err := indexOptionsFor(opts)
	if err != nil {
		return IndexInfo{}, err
	}
	return e.build(ctx, res, resolved, signature, notes, progress)
}

// build is Index under the knowledge base's writer lock.
func (e *Engine) build(ctx context.Context, res resolvedKB, opts resolvedIndex, signature index.SignatureInput, notes []PolicyNote, progress func(Progress)) (IndexInfo, error) {
	kb := e.kbs.get(res)
	kb.mu.Lock()
	defer kb.mu.Unlock()
	// Close may have run while this call waited for another writer.
	if err := e.checkOpen(); err != nil {
		return IndexInfo{}, err
	}
	report := func(p Progress) {
		if progress != nil {
			progress(p)
		}
	}

	report(Progress{Phase: PhaseLoadingModel})
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	emb, _, err := e.embedder(opts.Embedder, opts.EmbedModel)
	if err != nil {
		return IndexInfo{}, forKB(res.ID, err)
	}
	ingestOpts := ingestOptions(opts.Ingest, emb, res.IndexPath)

	paths, err := ingest.Walk(res.Root, ingestOpts)
	if err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("walk %s: %w", res.Root, err))
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseScanning, FilesTotal: len(paths)})

	store := index.New(emb, res.Root)
	for i, p := range paths {
		if err := canceled(ctx, res.ID); err != nil {
			return IndexInfo{}, err
		}
		chunks, err := ingest.ChunkFile(res.Root, p, ingestOpts)
		if err != nil {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("index %s: %w", p, err))
		}
		if err := store.Add(chunks.Chunks); err != nil {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("embed %s: %w", p, err))
		}
		store.SetSource(chunks.State)
		report(Progress{
			Phase:      PhaseIndexing,
			FilesDone:  i + 1,
			FilesTotal: len(paths),
			Chunks:     store.Len(),
			Current:    filepath.Base(p),
		})
	}
	// Record the index-affecting settings and the host's tag in the file
	// header, so a later call can tell what the index was built from.
	store.SetBuildSignature(index.Signature(signature))
	store.SetSourceTag(opts.SourceTag)

	info := IndexInfo{
		KB:        res.ID,
		Files:     len(paths),
		Chunks:    store.Len(),
		Revision:  store.Revision(),
		Signature: index.Signature(signature),
		SourceTag: opts.SourceTag,
		Forced:    notes,
	}
	// Nothing to index is not an error, and nothing is saved: saving the empty
	// store would leave an empty file behind, or replace an index with one.
	if store.Len() == 0 {
		return info, nil
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseSaving, FilesDone: len(paths), FilesTotal: len(paths), Chunks: store.Len()})
	// The report above may be the very place the host cancels from. Nothing is
	// written once it has.
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	if err := store.Save(res.IndexPath); err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("save index: %w", err))
	}
	e.kbs.setLive(kb, store, emb)
	info.BuiltAt = time.Now()
	return info, nil
}

// Update brings the index of one knowledge base up to date with its folder:
// it re-indexes the supported files whose content changed, drops the ones that
// are gone, and stamps sourceTag into the file.
//
// target is "" for the whole folder; otherwise one file or a sub-directory,
// relative to KB.Root or absolute. A target outside KB.Root, or one that does
// not exist, is INVALID_ARGUMENT. The index file itself is never a source: as
// the target it leaves nothing to apply. Whichever target is given, every file
// the index holds and that is no longer on disk is dropped.
//
// The file is the authority on how the update chunks and embeds (spec §19
// ruling 3): it chunks with the ingest options its signature records, and
// embeds with the embedder its header records, whatever the host's profile.
// So the errors are INDEX_NOT_FOUND when the file is missing; INDEX_INCOMPATIBLE
// when it cannot be searched, because it stores another vector width or names
// an embedder domain this kbcli does not know; and MODEL_UNAVAILABLE when the
// recorded embedder cannot be loaded. That load follows the engine's
// Options.AllowDownload, as an Index does; a search's never downloads.
// INDEX_FAILED covers a file that cannot be read, walked, embedded or
// written, and CANCELED a cancelled ctx, with nothing written. A file that is
// gone between the walk and its read is no error: nothing is applied for it
// (ruling P68).
//
// progress may be nil and receives the same phases as Index's. IndexInfo
// counts in Changed the files re-indexed and in Removed the ones dropped;
// sourceTag is returned as given, and it is written even when both are 0.
func (e *Engine) Update(ctx context.Context, kb KB, target, sourceTag string, progress func(Progress)) (IndexInfo, error) {
	res, err := e.resolveKB(kb)
	if err != nil {
		return IndexInfo{}, err
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	entry := e.kbs.get(res)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := e.checkOpen(); err != nil {
		return IndexInfo{}, err
	}
	report := func(p Progress) {
		if progress != nil {
			progress(p)
		}
	}

	// The header says how this update must chunk and embed, and whether the
	// file can be searched at all. It is read before any model is loaded.
	h, err := index.PeekHeader(res.IndexPath)
	if errors.Is(err, os.ErrNotExist) {
		return IndexInfo{}, &Error{Code: CodeIndexNotFound, KB: res.ID, Cause: err}
	}
	if err != nil {
		return IndexInfo{}, failed(res.ID, err)
	}
	// The width is judged here: the readers below fail on it as a read error.
	if h.Dim != embed.Dim {
		return IndexInfo{}, &Error{
			Code:  CodeIndexIncompatible,
			KB:    res.ID,
			Cause: fmt.Errorf("the index stores %d-dimensional vectors, and this kbcli searches %d", h.Dim, embed.Dim),
		}
	}
	recorded, err := recordedEmbedder(h)
	if err != nil {
		return IndexInfo{}, forKB(res.ID, err)
	}

	dir, isDir, err := resolveUpdateTarget(res.Root, target)
	if err != nil {
		return IndexInfo{}, forKB(res.ID, err)
	}

	report(Progress{Phase: PhaseLoadingModel})
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	emb, _, err := e.embedder(recorded.Provider, recorded.Model)
	if err != nil {
		return IndexInfo{}, unavailable(res.ID, err)
	}
	if emb.Version() != h.EmbedderVersion {
		return IndexInfo{}, &Error{
			Code:  CodeModelUnavailable,
			KB:    res.ID,
			Cause: fmt.Errorf("the embedder loaded for the recorded domain %q reports the domain %q", h.EmbedderVersion, emb.Version()),
		}
	}
	// The chunking the index was built with. A file that records none, as a
	// version-1 file does not, is chunked with the defaults (ruling P60).
	// What a file does record is used exactly as recorded, a zero overlap
	// included: one index is never mixed across two chunkings.
	ing := withIngestDefaults(IngestOptions{})
	if built, ok := index.ParseSignature(h.BuildSignature); ok {
		ing = IngestOptions{
			ChunkSize:     built.ChunkSize,
			ChunkOverlap:  Int(built.ChunkOverlap),
			SectionSize:   built.SectionSize,
			ChunkStrategy: built.ChunkStrategy,
			ExcludeHidden: built.ExcludeHidden,
		}
	}
	ingestOpts := ingestOptions(ing, emb, res.IndexPath)

	var paths []string
	if isDir {
		if paths, err = ingest.Walk(dir, ingestOpts); err != nil {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("walk %s: %w", dir, err))
		}
	} else if dir != res.IndexPath {
		// The index file lies in the folder, so it can be named as the target.
		// It is never a source: there is nothing to apply for it, so it is left
		// out here, before anything reads or chunks it.
		paths = []string{dir}
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseScanning, FilesTotal: len(paths)})

	// The next index is loaded from the file and edited there. It becomes the
	// live index only once it is saved, so a call that fails or is cancelled
	// leaves the live index and the file as they were.
	next, err := index.Load(res.IndexPath, emb)
	if err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("read index %s: %w", res.IndexPath, err))
	}

	known := next.Sources()
	changed := 0
	for i, p := range paths {
		if err := canceled(ctx, res.ID); err != nil {
			return IndexInfo{}, err
		}
		state, err := fileStateFor(res.Root, p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("stat source %s: %w", p, err))
		}
		// A file that is gone since the walk listed it has nothing to apply
		// (ruling P68). It is left in known, so the pass below drops what the
		// index holds of it. Any other failure to read a file is the call's.
		if err == nil {
			prev, held := known[state.Path]
			delete(known, state.Path)
			// A file whose full hash and size are those the index recorded needs
			// no embedding.
			if unchanged := held && prev.SHA256 == state.SHA256 && prev.Size == state.Size; !unchanged {
				chunks, err := ingest.ChunkFile(res.Root, p, ingestOpts)
				if err != nil {
					return IndexInfo{}, failed(res.ID, fmt.Errorf("index %s: %w", p, err))
				}
				// Chunking answers with no state for a file that is an index
				// file of its own, as sub/.kbvec of a knowledge base nested in
				// the folder is. Such a file is no source, so nothing is
				// applied for it. A source stored under an empty path would
				// never be dropped again: no walk lists such a file.
				if chunks.State.Path != "" {
					next.DropSource(state.Path)
					if err := next.Add(chunks.Chunks); err != nil {
						return IndexInfo{}, failed(res.ID, fmt.Errorf("embed %s: %w", p, err))
					}
					next.SetSource(chunks.State)
					changed++
				}
			}
		}
		report(Progress{Phase: PhaseIndexing, FilesDone: i + 1, FilesTotal: len(paths), Chunks: next.Len(), Current: filepath.Base(p)})
	}
	// What is left of the index's files was not on the walk. One that is gone
	// from disk is dropped; one that is still there stays.
	removed, err := removedSources(res.Root, known)
	if err != nil {
		return IndexInfo{}, failed(res.ID, err)
	}
	for _, rel := range removed {
		next.DropSource(rel)
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}

	next.SetSourceTag(sourceTag)
	report(Progress{Phase: PhaseSaving, FilesDone: len(paths), FilesTotal: len(paths), Chunks: next.Len()})
	// Checked again after the report: a cancel made from it, or one that arrived
	// since the last check, writes nothing.
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	if err := next.Save(res.IndexPath); err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("save index: %w", err))
	}
	e.kbs.setLive(entry, next, emb)

	return IndexInfo{
		KB:        res.ID,
		Files:     len(next.Sources()),
		Chunks:    next.Len(),
		Revision:  next.Revision(),
		Changed:   changed,
		Removed:   len(removed),
		BuiltAt:   time.Now(),
		Signature: next.BuildSignature(),
		SourceTag: sourceTag,
	}, nil
}

// resolveUpdateTarget turns an Update target into the path the update works
// on, and whether that path is a directory. The errors are INVALID_ARGUMENT,
// for the caller to name the knowledge base on.
//
// A relative target is relative to root, the folder the index's paths are
// relative to, never to the working directory. A path that is not inside root
// by its letters may still be one: a host may name the root through a symlink,
// as /var is of /private/var on macOS. What the target points at decides then.
func resolveUpdateTarget(root, target string) (string, bool, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return root, true, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", false, &Error{Code: CodeInvalidArgument, Cause: fmt.Errorf("resolve target %q: %w", target, err)}
	}
	if !rootContains(root, abs) {
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", false, &Error{Code: CodeInvalidArgument, Cause: fmt.Errorf("target %q: %w", target, err)}
		}
		if !rootContains(root, real) {
			return "", false, &Error{
				Code:  CodeInvalidArgument,
				Cause: fmt.Errorf("target %q is outside the knowledge base %s", target, root),
			}
		}
		abs = real
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", false, &Error{Code: CodeInvalidArgument, Cause: fmt.Errorf("target %q: %w", target, err)}
	}
	return abs, info.IsDir(), nil
}

// removedSources names, sorted, the files of known that are no longer on
// disk. A file that is still there, although the walk did not list it, is not
// one of them: it may be a file the recorded options leave out. known is left
// as it was. The error is one a stat returned that says neither.
func removedSources(root string, known map[string]index.FileState) ([]string, error) {
	var removed []string
	for rel := range known {
		full := filepath.Join(root, filepath.FromSlash(rel))
		_, err := os.Stat(full)
		switch {
		case err == nil:
		case errors.Is(err, os.ErrNotExist):
			removed = append(removed, rel)
		default:
			return nil, fmt.Errorf("stat %s: %w", full, err)
		}
	}
	slices.Sort(removed)
	return removed, nil
}

// canceled answers the CANCELED error for a ctx that was cancelled, with kb
// named on it, and nil for one that was not.
func canceled(ctx context.Context, kb string) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	return &Error{Code: CodeCanceled, KB: kb, Cause: err}
}

// forKB returns err with kb named on it when it is an *Error that names no
// knowledge base. Any other error is returned as it is.
func forKB(kb string, err error) error {
	var got *Error
	if errors.As(err, &got) && got.KB == "" {
		named := *got
		named.KB = kb
		return &named
	}
	return err
}

// failed is the INDEX_FAILED error of an index of kb that could not be built,
// updated or read, with cause saying what went wrong.
func failed(kb string, cause error) error {
	return &Error{Code: CodeIndexFailed, KB: kb, Cause: cause}
}

// unavailable is the MODEL_UNAVAILABLE error of kb: the embedder recorded in
// its file could not be loaded. The loader's own error is kept as the cause,
// whatever code the engine gives a build that lacks its model. An error that
// is not about the model, a closed engine, is returned with kb named and
// nothing else changed.
func unavailable(kb string, err error) error {
	var got *Error
	if !errors.As(err, &got) {
		return &Error{Code: CodeModelUnavailable, KB: kb, Cause: err}
	}
	if got.Code == CodeEngineClosed {
		return forKB(kb, err)
	}
	return &Error{Code: CodeModelUnavailable, KB: kb, Cause: got.Cause}
}
