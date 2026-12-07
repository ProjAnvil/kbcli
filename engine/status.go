package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/ingest"
)

// loadedRevision is the revision an index starts at when it is loaded from its
// file (internal/index starts a loaded store at 1). It is what Status names
// for a knowledge base this engine holds no live index for.
const loadedRevision = 1

// readPayload is a seam for the file source states a cold Status reads. It is
// index.ReadPayload in production.
var readPayload = index.ReadPayload

// Status reports on the index of every knowledge base, one KBStatus for each
// and in request order: whether it is there, whether it can be searched, what
// it was built with, and what changed on disk since. It embeds nothing and
// writes nothing. KBStatus documents the states.
//
// Every KB.Root is resolved as for Index. The list is checked as a search
// checks it: an ID that names two knowledge bases is KB_DUPLICATE_ID, and a
// root inside another is KB_OVERLAP.
//
// req says what the host would index with, and each file is judged against
// that. An unknown profile, embedder or chunk strategy is INVALID_ARGUMENT. A
// recorded setting or embedder that differs makes the index stale, and
// StaleFields names the setting, embedder or embed_model.
//
// For a ready or updating index, Changed and Removed come from the cheap
// check: one stat per supported file, and a hash only when its size or time
// moved. req.Deep hashes every file whatever its size or time. What goes
// wrong in one folder is that
// knowledge base's, not the call's (ruling P68): a folder that cannot be
// walked, or a file that cannot be read, makes that knowledge base failed and
// the others are still reported, with a nil error. A file that is gone between
// the walk and its hash is skipped, as one no longer on disk. A cancelled ctx
// is CANCELED, with no status, like every request-level error.
func (e *Engine) Status(ctx context.Context, kbs []KB, req StatusRequest) ([]KBStatus, error) {
	if err := e.checkOpen(); err != nil {
		return nil, err
	}
	if err := canceled(ctx, ""); err != nil {
		return nil, err
	}
	resolved := make([]resolvedKB, 0, len(kbs))
	for _, kb := range kbs {
		res, err := e.resolveKB(kb)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, res)
	}
	if err := validateKBs(resolved); err != nil {
		return nil, err
	}
	want, signature, notes, err := indexOptionsFor(IndexOptions{
		Profile:    req.Profile,
		Embedder:   req.Embedder,
		EmbedModel: req.EmbedModel,
		Ingest:     req.Ingest,
	})
	if err != nil {
		return nil, err
	}
	out := make([]KBStatus, 0, len(resolved))
	for _, res := range resolved {
		st, err := e.statusOf(ctx, res, want, signature, notes, req.Deep)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// statusOf is Status for one resolved knowledge base. want and signature are
// what the request would index with, and notes what its profile forced. It
// fails only on a cancelled ctx: an error of the check itself is reported as
// the knowledge base being failed (ruling P68).
func (e *Engine) statusOf(ctx context.Context, res resolvedKB, want resolvedIndex, signature index.SignatureInput, notes []PolicyNote, reqDeep bool) (KBStatus, error) {
	st := KBStatus{KB: res.ID, Index: IndexInfo{KB: res.ID, Forced: notes}}

	// A writer owns the write lock only for catch-up and the swap; a build
	// marks building while it works without it. Neither state waits for a
	// check: both are one read of this knowledge base's in-memory state.
	if kb := e.kbs.lookup(res); kb != nil {
		if !kb.mu.TryLock() {
			st.State = KBUpdating
			return st, nil
		}
		building := kb.building
		kb.mu.Unlock()
		if building {
			st.State = KBBuilding
			return st, nil
		}
	}

	h, err := index.PeekHeader(res.IndexPath)
	if errors.Is(err, os.ErrNotExist) {
		st.State = KBMissing
		return st, nil
	}
	if err != nil {
		st.State = KBFailed
		return st, nil
	}
	// As far as the file can be read, what it records is reported. It records
	// no time, so BuiltAt is when the file was last written.
	st.Index.Signature, st.Index.SourceTag = h.BuildSignature, h.SourceTag
	if info, err := os.Stat(res.IndexPath); err == nil {
		st.Index.BuiltAt = info.ModTime()
	}
	if err := canceled(ctx, ""); err != nil {
		return KBStatus{}, err
	}

	// Unsearchable is a header whose width disagrees with the descriptor its
	// own domain names, or a domain this kbcli cannot read (§19 ruling 3).
	// Status is a header-and-payload read: it loads no model and opens no
	// connection.
	if _, err := headerDescriptor(h); err != nil {
		st.State = KBIncompatible
		return st, nil
	}
	recorded, err := recordedEmbedder(h)
	if err != nil {
		st.State = KBIncompatible
		return st, nil
	}
	// The file is the authority for what is recorded. A cold Status reads it
	// once and keeps the sources until the file's size or time moves; an
	// opened knowledge base reuses that snapshot, so a second Status does no
	// file read at all.
	_, chunkCount, sources, err := e.coldSources(res)
	if err != nil {
		st.State = KBFailed
		return st, nil
	}
	st.Index.Files, st.Index.Chunks = len(sources), chunkCount
	if kb := e.kbs.lookup(res); kb != nil && kb.store != nil && describes(h, kb.store) {
		st.Index.Revision = kb.store.Published().Num()
	} else {
		st.Index.Revision = loadedRevision
	}

	st.Index.StaleFields = staleFields(h.BuildSignature, h.EmbedderVersion, recorded, signature, want, e.currentDescriptor(want))
	if len(st.Index.StaleFields) > 0 {
		st.State = KBStale
		return st, nil
	}
	// Only an index that can be used as it is gets its folder checked: for
	// any other the host rebuilds first.
	st.State = KBReady
	changed, removed, err := e.changesOnDisk(ctx, res, want, sources, reqDeep)
	if err != nil {
		// A cancelled ctx is the request's failure. Anything else is this
		// knowledge base's own: its folder could not be walked, or a file of it
		// could not be read (ruling P68). It is reported failed, and the call
		// goes on to the next knowledge base.
		var got *Error
		if errors.As(err, &got) && got != nil && got.Code == CodeCanceled {
			return KBStatus{}, err
		}
		st.State = KBFailed
		return st, nil
	}
	st.Changed, st.Removed = changed, removed
	return st, nil
}

// staleDescriptorFields names a remote model's own drift: a dimension or a
// domain tag that changed since the index was built. The recorded domain is
// parsed, so only a remote header can report these. A built-in provider has
// no drift to report, and a zero current descriptor means the host supplied
// no remote comparison target at all.
func staleDescriptorFields(recordedDomain string, current embed.Descriptor) []string {
	if current.Provider != embed.ProviderRemote || current.Version() == "" {
		return nil
	}
	recorded, err := embed.ParseDomain(recordedDomain)
	if err != nil || recorded.Provider != embed.ProviderRemote {
		return nil
	}
	var fields []string
	if recorded.Dim != current.Dim {
		fields = append(fields, "embed_dim")
	}
	if recorded.Domain != current.Domain || recorded.Ref != current.Ref {
		fields = append(fields, "embed_domain")
	}
	return fields
}

// staleFields names what differs between an index and what the request would
// index with: every key of the stored signature, which is "" for a file that
// records none, that changed, and embedder, or embed_model, when the recorded
// embedder is another one. The names are sorted and each appears once; the
// result is nil when nothing differs.
//
// A signature that records nothing, as a version-1 file's does, reports no
// change. The recorded domain is always there, so an embedder that differs is
// still reported.
func staleFields(stored, recordedDomain string, recorded embedChoice, signature index.SignatureInput, want resolvedIndex, current embed.Descriptor) []string {
	fields := index.SignatureChanges(stored, signature)
	switch {
	case recorded.Provider != want.Embedder:
		fields = append(fields, "embedder")
	case recorded.Model != want.EmbedModel:
		fields = append(fields, "embed_model")
	}
	fields = append(fields, staleDescriptorFields(recordedDomain, current)...)
	slices.Sort(fields)
	return slices.Compact(fields)
}

// changesOnDisk lists the supported files under res.Root that differ from what
// the index holds, and the files the index holds that are no longer on disk.
// The cheap check stats every file and opens only one whose size or time
// moved; deep opens them all. Paths are relative to the root, slash-separated,
// sorted, and nil when there are none. An error of the check is INDEX_FAILED
// for statusOf to report as this knowledge base's; it names the file it could
// not read.
func (e *Engine) changesOnDisk(ctx context.Context, res resolvedKB, want resolvedIndex, sources []index.FileState, deep bool) ([]string, []string, error) {
	known := make(map[string]index.FileState, len(sources))
	for _, state := range sources {
		known[state.Path] = state
	}
	paths, changed, removed, err := ingest.CheckWithPaths(res.Root, "", known, deep, fileStateFor, ingestOptions(want.Ingest, nil, ""))
	if err != nil {
		return nil, nil, failed(res.ID, err)
	}
	if err := canceled(ctx, ""); err != nil {
		return nil, nil, err
	}
	// Check reports absolute changed paths; KBStatus reports them relative
	// to the root, slash-separated, as the contract says.
	relative := make([]string, 0, len(changed))
	absolute := make(map[string]bool, len(changed))
	for _, p := range changed {
		absolute[p] = true
	}
	for _, p := range paths {
		if !absolute[p] {
			continue
		}
		rel, err := filepath.Rel(res.Root, p)
		if err != nil {
			return nil, nil, failed(res.ID, err)
		}
		relative = append(relative, filepath.ToSlash(rel))
	}
	slices.Sort(relative)
	if len(relative) == 0 {
		relative = nil
	}
	if len(removed) == 0 {
		removed = nil
	}
	return relative, removed, nil
}

// coldSources returns the payload snapshot recorded in an index file. The
// file is read only when it was not read before, or when its size or
// modification time has moved since the read.
func (e *Engine) coldSources(res resolvedKB) (index.Header, int, []index.FileState, error) {
	info, err := os.Stat(res.IndexPath)
	if err != nil {
		return index.Header{}, 0, nil, err
	}
	size, modTime := info.Size(), info.ModTime().UnixNano()
	e.statusMu.Lock()
	defer e.statusMu.Unlock()
	if cached, ok := e.statusFiles[res.IndexPath]; ok && cached.size == size && cached.modTime == modTime {
		return index.Header{}, cached.chunks, cached.sources, nil
	}
	h, chunks, sources, err := readPayload(res.IndexPath)
	if err != nil {
		return index.Header{}, 0, nil, err
	}
	e.statusFiles[res.IndexPath] = coldSources{size: size, modTime: modTime, chunks: len(chunks), sources: sources}
	return h, len(chunks), sources, nil
}
