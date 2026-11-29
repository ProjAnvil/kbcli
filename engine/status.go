package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/ingest"
)

// loadedRevision is the revision an index starts at when it is loaded from its
// file (internal/index starts a loaded store at 1). It is what Status names
// for a knowledge base this engine holds no live index for.
const loadedRevision = 1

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
// For a ready index, Changed and Removed come from a walk of the root and a
// full hash of every supported file, as today's Update reads them; req.Deep
// makes no difference until task 3.3. What goes wrong in one folder is that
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
		st, err := e.statusOf(ctx, res, want, signature, notes)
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
func (e *Engine) statusOf(ctx context.Context, res resolvedKB, want resolvedIndex, signature index.SignatureInput, notes []PolicyNote) (KBStatus, error) {
	st := KBStatus{KB: res.ID, Index: IndexInfo{KB: res.ID, Forced: notes}}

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

	// Unsearchable is only a file of another vector width, or of an embedder
	// domain this kbcli does not know (spec §19 ruling 3). The width is judged
	// from the header, because ReadPayload fails on it as a read error.
	if h.Dim != embed.Dim {
		st.State = KBIncompatible
		return st, nil
	}
	recorded, err := recordedEmbedder(h)
	if err != nil {
		st.State = KBIncompatible
		return st, nil
	}
	_, chunks, sources, err := index.ReadPayload(res.IndexPath)
	if err != nil {
		st.State = KBFailed
		return st, nil
	}
	st.Index.Files, st.Index.Chunks = len(sources), len(chunks)
	if store := e.kbs.live(e.kbs.lookup(res)); store != nil {
		st.Index.Revision = store.Revision()
	} else {
		st.Index.Revision = loadedRevision
	}

	st.Index.StaleFields = staleFields(h.BuildSignature, recorded, signature, want)
	if len(st.Index.StaleFields) > 0 {
		st.State = KBStale
		return st, nil
	}
	// Only an index that can be used as it is gets its folder checked: for
	// any other the host rebuilds first.
	st.State = KBReady
	changed, removed, err := e.changesOnDisk(ctx, res, want, sources)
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

// staleFields names what differs between an index and what the request would
// index with: every key of the stored signature, which is "" for a file that
// records none, that changed, and embedder, or embed_model, when the recorded
// embedder is another one. The names are sorted and each appears once; the
// result is nil when nothing differs.
//
// A signature that records nothing, as a version-1 file's does, reports no
// change. The recorded domain is always there, so an embedder that differs is
// still reported.
func staleFields(stored string, recorded embedChoice, signature index.SignatureInput, want resolvedIndex) []string {
	fields := index.SignatureChanges(stored, signature)
	switch {
	case recorded.Provider != want.Embedder:
		fields = append(fields, "embedder")
	case recorded.Model != want.EmbedModel:
		fields = append(fields, "embed_model")
	}
	slices.Sort(fields)
	return slices.Compact(fields)
}

// changesOnDisk lists the supported files under res.Root that differ from what
// the index holds, and the files the index holds that are no longer on disk.
// Every walked file is read and hashed: the cheap size-and-time check arrives
// with task 3.3. A file that is gone between the walk and its hash is skipped
// like one no longer on disk (ruling P68). The paths are relative to the root,
// slash-separated, sorted, and nil when there are none. Any other error of the
// check is INDEX_FAILED, for statusOf to report as this knowledge base's.
func (e *Engine) changesOnDisk(ctx context.Context, res resolvedKB, want resolvedIndex, sources []index.FileState) ([]string, []string, error) {
	paths, err := ingest.Walk(res.Root, ingestOptions(want.Ingest, nil, res.IndexPath))
	if err != nil {
		return nil, nil, failed(res.ID, fmt.Errorf("walk %s: %w", res.Root, err))
	}
	known := make(map[string]index.FileState, len(sources))
	for _, state := range sources {
		known[state.Path] = state
	}
	var changed []string
	for _, p := range paths {
		if err := canceled(ctx, ""); err != nil {
			return nil, nil, err
		}
		state, err := fileStateFor(res.Root, p)
		if errors.Is(err, os.ErrNotExist) {
			// Gone since the walk listed it: skipped, as a file no longer on
			// disk. It stays in known, so the pass below names it removed if
			// the index holds it.
			continue
		}
		if err != nil {
			return nil, nil, failed(res.ID, fmt.Errorf("stat source %s: %w", p, err))
		}
		prev, held := known[state.Path]
		delete(known, state.Path)
		if unchanged := held && prev.SHA256 == state.SHA256 && prev.Size == state.Size; !unchanged {
			changed = append(changed, state.Path)
		}
	}
	removed, err := removedSources(res.Root, known)
	if err != nil {
		return nil, nil, failed(res.ID, err)
	}
	slices.Sort(changed)
	return changed, removed, nil
}
