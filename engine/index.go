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

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/ingest"
)

// The ingest defaults: the values of kbcli's own default configuration. The
// engine cannot import the package that holds them, because it imports the
// engine; task 1.10 pins these against it.
const (
	defaultChunkSize    = 4000
	defaultChunkOverlap = 200
	defaultSectionSize  = 1000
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
	if choice.Provider == embed.ProviderRembed || choice.Provider == embed.ProviderRemote {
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

// headerDescriptor is the cheap pre-flight every peek uses. It parses the
// domain the header itself records and checks the header width against that
// descriptor. It loads no model and opens no connection, so every knowledge
// base is checked before any embedder is loaded. A mismatch is
// INDEX_INCOMPATIBLE with the KB named by the caller.
func headerDescriptor(h index.Header) (embed.Descriptor, error) {
	d, err := embed.ParseDomain(h.EmbedderVersion)
	if err != nil {
		return embed.Descriptor{}, &Error{Code: CodeIndexIncompatible,
			Cause: fmt.Errorf("the index was built with embedder domain %q, which this kbcli cannot read; Index rebuilds it: %w", h.EmbedderVersion, err)}
	}
	if err := d.ValidateDim(h.Dim); err != nil {
		return embed.Descriptor{}, &Error{Code: CodeIndexIncompatible,
			Cause: fmt.Errorf("the index stores %d-dimensional vectors: %w", h.Dim, err)}
	}
	if d.Provider == embed.ProviderRembed && d.Domain != embed.RembedDomainVersion {
		return embed.Descriptor{}, &Error{Code: CodeIndexIncompatible,
			Cause: fmt.Errorf("the index was built with embedder domain %q, which this kbcli cannot read; Index rebuilds it", h.EmbedderVersion)}
	}
	return d, nil
}

// recordedEmbedderIn is recordedEmbedder over a retrieval domain, as a file's
// header records it or a loaded index reports it. embed.ParseDomain is the
// single parser: local-v1, rembed:<model ref>#v2 and remote:<ref>#d<dim>#<tag>.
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
	d, err := embed.ParseDomain(domain)
	if err != nil {
		return unreadable()
	}
	switch d.Provider {
	case embed.ProviderLocal, embed.ProviderRembed, embed.ProviderRemote:
	default:
		return unreadable()
	}
	// A rembed domain of another version is one this kbcli cannot read, even
	// though the key parses. ParseDomain preserves the exact tag.
	if d.Provider == embed.ProviderRembed && d.Domain != embed.RembedDomainVersion {
		return unreadable()
	}
	// The key must read back byte for byte. ParseDomain sets rawVersion to
	// the header value, so this also catches a domain Version could not
	// regenerate.
	if d.Version() != domain {
		return unreadable()
	}
	return embedChoice{Provider: d.Provider, Model: d.Ref}, nil
}

// Index builds the whole index of one knowledge base. It loads the embedder
// the options select, walks KB.Root, chunks and embeds every supported file,
// stamps the settings and the source tag into the file, saves it to
// KB.IndexPath, and makes the result the knowledge base's live index. An
// index file that is already there is replaced.
//
// The build runs off to the side: searches keep reading the published
// revision and never wait for it. Updates applied while it runs are journaled
// and replayed before the new revision is written; the files are checked once
// more against the sizes and times recorded when the build read them. The
// write happens before the swap, so a failure or a cancellation at any step
// leaves the old revision and the old file in agreement.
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
	entry := e.kbs.get(res)
	e.kbs.pin(entry)
	defer e.kbs.unpin(entry)
	entry.mu.Lock()
	if err := e.checkOpen(); err != nil {
		entry.mu.Unlock()
		return IndexInfo{}, err
	}
	entry.building, entry.journal, entry.readAt = true, nil, nil
	entry.mu.Unlock()
	defer func() {
		entry.mu.Lock()
		entry.building = false
		entry.mu.Unlock()
	}()

	select {
	case e.slots <- struct{}{}:
	case <-ctx.Done():
		return IndexInfo{}, canceled(ctx, res.ID)
	}
	defer func() { <-e.slots }()
	return e.buildBeside(ctx, res, entry, resolved, signature, notes, progress)
}

// indexEmbedder loads the embedder an Index builds with. A remote build uses
// Options.CurrentEmbedder, whose Version is the domain the new header will
// record. Built-in providers keep the existing provider and model ref path.
func (e *Engine) indexEmbedder(opts resolvedIndex) (embed.Embedder, ModelInfo, error) {
	if opts.Embedder != embed.ProviderRemote {
		return e.embedder(opts.Embedder, opts.EmbedModel)
	}
	current := e.opts.CurrentEmbedder
	if current.Provider != embed.ProviderRemote || current.Version() == "" {
		return nil, ModelInfo{}, &Error{
			Code:  CodeModelUnavailable,
			Cause: fmt.Errorf("no current remote descriptor is configured for %q", opts.EmbedModel),
		}
	}
	if opts.EmbedModel != "" && current.Ref != opts.EmbedModel {
		return nil, ModelInfo{}, &Error{
			Code:  CodeInvalidArgument,
			Cause: fmt.Errorf("IndexOptions.EmbedModel %q does not match CurrentEmbedder.Ref %q", opts.EmbedModel, current.Ref),
		}
	}
	return e.embedderFor(current.Version(), e.opts.AllowDownload)
}

// buildBeside does the whole build with no knowledge base lock until the
// catch-up and the swap at the end.
func (e *Engine) buildBeside(ctx context.Context, res resolvedKB, entry *loadedKB, opts resolvedIndex, signature index.SignatureInput, notes []PolicyNote, progress func(Progress)) (IndexInfo, error) {
	report := func(p Progress) {
		if progress != nil {
			progress(p)
		}
	}
	report(Progress{Phase: PhaseLoadingModel})
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	emb, _, err := e.indexEmbedder(opts)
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

	next := index.New(emb, res.Root).(index.Updater)
	st := next.Stage()
	// A rebuild carries the lineage of the revision already published, so
	// its number advances even though it starts from a fresh store.
	if live := e.kbs.live(entry); live != nil {
		st.SetRevisionBase(live.Published().Num())
	}
	readAt := make(map[string]index.FileState, len(paths))
	for i, p := range paths {
		if err := canceled(ctx, res.ID); err != nil {
			return IndexInfo{}, err
		}
		chunks, err := ingest.ChunkFile(res.Root, p, ingestOpts)
		if err != nil {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("index %s: %w", p, err))
		}
		if err := st.Add(chunks.Chunks); err != nil {
			return IndexInfo{}, failed(res.ID, fmt.Errorf("embed %s: %w", p, err))
		}
		st.SetSource(chunks.State)
		if chunks.State.Path != "" {
			readAt[chunks.State.Path] = index.FileState{
				Path: chunks.State.Path, Size: chunks.State.Size, ModTime: chunks.State.ModTime,
			}
		}
		report(Progress{
			Phase:      PhaseIndexing,
			FilesDone:  i + 1,
			FilesTotal: len(paths),
			Chunks:     st.Len(),
			Current:    filepath.Base(p),
		})
	}
	st.SetBuildSignature(index.Signature(signature))
	st.SetSourceTag(opts.SourceTag)

	info := IndexInfo{
		KB:        res.ID,
		Files:     len(paths),
		Chunks:    st.Len(),
		Revision:  next.Published().Num() + 1,
		Signature: index.Signature(signature),
		SourceTag: opts.SourceTag,
		Forced:    notes,
	}
	// Nothing to index is not an error, and nothing is saved: saving the empty
	// store would leave an empty file behind, or replace an index with one.
	if st.Len() == 0 {
		info.Revision = 0 // nothing was built or published
		return info, nil
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseSaving, FilesDone: len(paths), FilesTotal: len(paths), Chunks: st.Len()})
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}

	// Only from here on does the writer hold the lock: catch up, write and
	// swap. Updates that landed during the build are in the journal.
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := e.checkOpen(); err != nil {
		return IndexInfo{}, err
	}
	journal := append([]updateDelta(nil), entry.journal...)
	if err := e.catchUp(ctx, res, st, journal, readAt, ingestOpts); err != nil {
		return IndexInfo{}, err
	}
	info.Chunks = st.Len()
	rev, err := next.Write(st, res.IndexPath)
	if err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("save index: %w", err))
	}
	testHooks.Lock()
	before := testHooks.BeforeSwap
	testHooks.Unlock()
	if before != nil {
		before()
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	next.Publish(rev)
	e.kbs.setLive(entry, next, emb)
	entry.journal = nil
	info.Revision = rev.Num()
	info.BuiltAt = time.Now()
	testHooks.Lock()
	after := testHooks.AfterPublish
	testHooks.Unlock()
	if after != nil {
		after(res, rev)
	}
	return info, nil
}

// catchUp replays the updates the build journaled and then checks each source
// against the size and time it had when the build read it. Both run under the
// knowledge base's write lock, off the search path.
func (e *Engine) catchUp(ctx context.Context, res resolvedKB, st *index.Staged, journal []updateDelta, readAt map[string]index.FileState, ingestOpts ingest.Options) error {
	applyChanged := func(rel string) error {
		p := filepath.Join(res.Root, filepath.FromSlash(rel))
		chunks, err := ingest.ChunkFile(res.Root, p, ingestOpts)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				st.DropSource(rel)
				return nil
			}
			return failed(res.ID, fmt.Errorf("catch up %s: %w", p, err))
		}
		if chunks.State.Path == "" {
			return nil
		}
		st.DropSource(chunks.State.Path)
		if err := st.Add(chunks.Chunks); err != nil {
			return failed(res.ID, fmt.Errorf("catch up embed %s: %w", p, err))
		}
		st.SetSource(chunks.State)
		return nil
	}
	for _, delta := range journal {
		for _, rel := range delta.Changed {
			if err := canceled(ctx, res.ID); err != nil {
				return err
			}
			if err := applyChanged(rel); err != nil {
				return err
			}
		}
		for _, rel := range delta.Removed {
			st.DropSource(rel)
		}
	}
	changed, removed, err := ingest.CheckWith(res.Root, "", readAt, false, fileStateFor, ingestOpts)
	if err != nil {
		return failed(res.ID, err)
	}
	for _, p := range changed {
		if err := canceled(ctx, res.ID); err != nil {
			return err
		}
		if err := applyChanged(filepath.ToSlash(relPathOf(res.Root, p))); err != nil {
			return err
		}
	}
	for _, rel := range removed {
		st.DropSource(rel)
	}
	return nil
}

// relPathOf is filepath.Rel with a single path, used when the check reports
// absolute paths for files that moved during a build.
func relPathOf(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.Base(path)
	}
	return rel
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
// The cheap check runs before any lock and before any model is loaded: with
// nothing to apply this call embeds nothing, writes nothing and leaves the
// file's modification time alone. The next revision is staged off to the
// side, written to a hidden temp file and only then swapped in, so a search
// in flight keeps the revision it took.
//
// So the errors are INDEX_NOT_FOUND when the file is missing;
// INDEX_INCOMPATIBLE when it cannot be searched, because it stores another
// vector width or names an embedder domain this kbcli does not know; and
// MODEL_UNAVAILABLE when the recorded embedder cannot be loaded. That load
// follows the engine's Options.AllowDownload, as an Index does; a search's
// never downloads. INDEX_FAILED covers a file that cannot be read, walked,
// embedded or written, and CANCELED a cancelled ctx, with nothing written. A
// file that is gone between the check and its read is no error: nothing is
// applied for it (ruling P68).
//
// progress may be nil and receives the same phases as Index's. IndexInfo
// counts in Changed the files re-indexed and in Removed the ones dropped;
// sourceTag is returned as given and is written only when something was
// applied, as "no change, no write" requires.
func (e *Engine) Update(ctx context.Context, kb KB, target, sourceTag string, progress func(Progress)) (IndexInfo, error) {
	res, err := e.resolveKB(kb)
	if err != nil {
		return IndexInfo{}, err
	}
	if err := canceled(ctx, res.ID); err != nil {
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
	// The header names its own model. Check its width against that
	// descriptor before any model is loaded, exactly as a search does.
	if _, err := headerDescriptor(h); err != nil {
		return IndexInfo{}, forKB(res.ID, err)
	}
	if _, _, err := resolveUpdateTarget(res.Root, target); err != nil {
		return IndexInfo{}, forKB(res.ID, err)
	}

	// The recorded sources come from the file: resident memory may be ahead
	// of it only after a successful write, and a cold engine has none.
	h2, _, payload, err := index.ReadPayload(res.IndexPath)
	if err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("read index %s: %w", res.IndexPath, err))
	}
	sources := make(map[string]index.FileState, len(payload))
	for _, state := range payload {
		sources[state.Path] = state
	}
	// The recorded chunking decides which files are sources: a check that
	// used the defaults would find files this index would never hold.
	ing := withIngestDefaults(IngestOptions{})
	if built, ok := index.ParseSignature(h2.BuildSignature); ok {
		ing = IngestOptions{
			ChunkSize:     built.ChunkSize,
			ChunkOverlap:  Int(built.ChunkOverlap),
			SectionSize:   built.SectionSize,
			ChunkStrategy: built.ChunkStrategy,
			ExcludeHidden: built.ExcludeHidden,
		}
	}
	checkOpts := ingestOptions(ing, nil, res.IndexPath)
	paths, changedPaths, removed, err := ingest.CheckWithPaths(res.Root, target, sources, false, fileStateFor, checkOpts)
	if err != nil {
		return IndexInfo{}, failed(res.ID, err)
	}
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	if len(changedPaths) == 0 && len(removed) == 0 {
		return IndexInfo{
			KB:        res.ID,
			Files:     len(sources),
			Chunks:    len(payload),
			Signature: h.BuildSignature,
			SourceTag: sourceTag,
		}, nil
	}

	entry := e.kbs.get(res)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := e.checkOpen(); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseLoadingModel})
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	emb, _, err := e.embedderFor(h.EmbedderVersion, e.opts.AllowDownload)
	if err != nil {
		var got *Error
		if errors.As(err, &got) && got != nil && got.Code == CodeIndexIncompatible {
			return IndexInfo{}, forKB(res.ID, err)
		}
		return IndexInfo{}, unavailable(res.ID, err)
	}
	if err := embed.DescriptorOf(emb).ValidateDomain(h.EmbedderVersion); err != nil {
		return IndexInfo{}, &Error{Code: CodeModelUnavailable, KB: res.ID, Cause: err}
	}
	// A file that records none, as a version-1 file does not, is chunked with
	// the defaults (ruling P60). What a file does record is used exactly as
	// recorded, a zero overlap included.
	ingestOpts := ingestOptions(ing, emb, res.IndexPath)

	var next index.Updater
	if live := e.kbs.live(entry); live != nil && describes(h, live) {
		next = live.(index.Updater)
	} else {
		next, err = index.Load(res.IndexPath, emb)
		if err != nil {
			if errors.Is(err, embed.ErrDescriptorMismatch) {
				return IndexInfo{}, &Error{Code: CodeIndexIncompatible, KB: res.ID,
					Cause: fmt.Errorf("read index %s: %w", res.IndexPath, err)}
			}
			return IndexInfo{}, failed(res.ID, fmt.Errorf("read index %s: %w", res.IndexPath, err))
		}
	}
	st := next.Stage()
	changedSet := make(map[string]bool, len(changedPaths))
	for _, p := range changedPaths {
		changedSet[p] = true
	}
	report(Progress{Phase: PhaseScanning, FilesTotal: len(paths)})
	var appliedPaths []string
	for i, p := range paths {
		if err := canceled(ctx, res.ID); err != nil {
			return IndexInfo{}, err
		}
		if changedSet[p] {
			chunks, err := ingest.ChunkFile(res.Root, p, ingestOpts)
			if err != nil {
				return IndexInfo{}, failed(res.ID, fmt.Errorf("index %s: %w", p, err))
			}
			// Chunking answers with no state for a file that is an index
			// file of its own, as sub/.kbvec of a nested knowledge base is.
			if chunks.State.Path != "" {
				st.DropSource(chunks.State.Path)
				if err := st.Add(chunks.Chunks); err != nil {
					return IndexInfo{}, failed(res.ID, fmt.Errorf("embed %s: %w", p, err))
				}
				st.SetSource(chunks.State)
				appliedPaths = append(appliedPaths, chunks.State.Path)
			}
		}
		report(Progress{
			Phase:      PhaseIndexing,
			FilesDone:  i + 1,
			FilesTotal: len(paths),
			Chunks:     st.Len(),
			Current:    filepath.Base(p),
		})
	}
	for _, rel := range removed {
		st.DropSource(rel)
	}
	st.SetSourceTag(sourceTag)
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	report(Progress{Phase: PhaseSaving, FilesDone: len(paths), FilesTotal: len(paths), Chunks: st.Len()})
	// The report is where a host cancels from; nothing is written once it has.
	if err := canceled(ctx, res.ID); err != nil {
		return IndexInfo{}, err
	}
	if err := next.Commit(st, res.IndexPath); err != nil {
		return IndexInfo{}, failed(res.ID, fmt.Errorf("save index: %w", err))
	}
	e.kbs.setLive(entry, next, emb)
	if entry.building {
		entry.journal = append(entry.journal, updateDelta{Changed: append([]string(nil), appliedPaths...), Removed: append([]string(nil), removed...)})
	}
	rev := next.Published()
	return IndexInfo{
		KB:        res.ID,
		Files:     len(rev.Sources()),
		Chunks:    rev.Len(),
		Revision:  rev.Num(),
		Changed:   len(appliedPaths),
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
