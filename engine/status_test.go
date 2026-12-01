package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/ingest"
)

func TestStatusStates(t *testing.T) {
	// Each row leaves a knowledge base as its state needs, with the index
	// built under the tag "v1" unless the row says otherwise.
	built := func(t *testing.T, e *Engine, root string) {
		indexed(t, e, root, "v1")
	}
	neural := func(call loadCall) (embed.Embedder, error) {
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	}
	rows := []struct {
		name       string
		respond    func(call loadCall) (embed.Embedder, error) // nil: the local embedder
		arrange    func(t *testing.T, e *Engine, root string)  // after the folder has a.md
		req        StatusRequest
		want       KBState
		wantStale  []string
		wantTag    string // the source tag reported; "" when nothing was read
		wantChunks int    // the chunks reported; 0 when the payload was not read
	}{
		{
			name:    "missing",
			arrange: func(*testing.T, *Engine, string) {},
			want:    KBMissing,
		},
		{
			name: "failed: a truncated header",
			arrange: func(t *testing.T, e *Engine, root string) {
				built(t, e, root)
				truncate(t, indexPath(root), 12)
			},
			want: KBFailed,
		},
		{
			name: "failed: a truncated payload",
			arrange: func(t *testing.T, e *Engine, root string) {
				built(t, e, root)
				truncate(t, indexPath(root), -20)
			},
			want:    KBFailed,
			wantTag: "v1",
		},
		{
			name: "incompatible: a width other than 384",
			arrange: func(t *testing.T, e *Engine, root string) {
				built(t, e, root)
				setWidth(t, indexPath(root), 256)
			},
			want:    KBIncompatible,
			wantTag: "v1",
		},
		{
			name:    "incompatible: an embedder domain this kbcli does not know",
			respond: func(call loadCall) (embed.Embedder, error) { return newTestEmbedder("acme:v9"), nil },
			arrange: built,
			want:    KBIncompatible,
			wantTag: "v1",
		},
		{
			name:    "stale: a recorded ingest setting changed",
			arrange: built,
			req:     StatusRequest{Ingest: &IngestOptions{ChunkSize: 1200}},
			want:    KBStale,
			// The ingest keys are the signature's.
			wantStale:  []string{"chunk_size"},
			wantTag:    "v1",
			wantChunks: 1,
		},
		{
			name:    "stale: the recorded embedder changed",
			arrange: built,
			req:     StatusRequest{Profile: ProfilePro},
			want:    KBStale,
			// The embedder differs in the signature and in the recorded domain.
			// embed_domain is the key a neural embedder adds to the signature.
			wantStale:  []string{"embed_domain", "embedder"},
			wantTag:    "v1",
			wantChunks: 1,
		},
		{
			name: "stale: the recorded embedder changed where no signature says so",
			// A file without a build signature, as a version-1 file carries
			// none, built with a neural model. The signature reports nothing;
			// the recorded domain alone says the embedder differs.
			arrange: func(t *testing.T, e *Engine, root string) {
				real := realPath(t, root)
				store := index.New(newTestEmbedder("rembed:acme/x#v2"), real)
				res, err := ingest.ChunkFile(real, filepath.Join(real, "a.md"), ingest.DefaultOptions())
				if err != nil {
					t.Fatalf("ChunkFile: %v", err)
				}
				if err := store.Add(res.Chunks); err != nil {
					t.Fatalf("Add: %v", err)
				}
				store.SetSource(res.State)
				store.SetSourceTag("v1")
				if err := store.Save(indexPath(root)); err != nil {
					t.Fatalf("Save: %v", err)
				}
			},
			want:       KBStale,
			wantStale:  []string{"embedder"},
			wantTag:    "v1",
			wantChunks: 1,
		},
		{
			name:    "stale: the recorded model changed",
			respond: neural,
			arrange: func(t *testing.T, e *Engine, root string) {
				_, err := e.Index(context.Background(), KB{ID: kbID, Root: root},
					IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "org/a", SourceTag: "v1"}, nil)
				if err != nil {
					t.Fatalf("Index with the neural fake: %v", err)
				}
			},
			req:        StatusRequest{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "org/b"},
			want:       KBStale,
			wantStale:  []string{"embed_model"},
			wantTag:    "v1",
			wantChunks: 1,
		},
		{
			name:       "ready",
			arrange:    built,
			want:       KBReady,
			wantTag:    "v1",
			wantChunks: 1,
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			loader := stubLoader(t, tt.respond)
			e := mustOpen(t, Options{})
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
			tt.arrange(t, e, root)
			kb := KB{ID: kbID, Root: root}
			loads := loader.count()

			got, err := e.Status(context.Background(), []KB{kb}, tt.req)
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("Status of one knowledge base returned %d statuses, want 1", len(got))
			}
			st := got[0]
			if st.KB != kbID || st.State != tt.want {
				t.Errorf("Status returned KB %q in state %s, want %q in state %s", st.KB, st.State, kbID, tt.want)
			}
			if !slices.Equal(st.Index.StaleFields, tt.wantStale) {
				t.Errorf("Status returned StaleFields %v, want %v", st.Index.StaleFields, tt.wantStale)
			}
			if len(st.Changed) != 0 || len(st.Removed) != 0 {
				t.Errorf("Status returned Changed %v and Removed %v, want none: no row has a change on disk", st.Changed, st.Removed)
			}
			// What the header says is reported as far as the file could be read.
			if st.Index.KB != kbID || st.Index.SourceTag != tt.wantTag || st.Index.Chunks != tt.wantChunks {
				t.Errorf("Status returned the index %+v, want KB %q, SourceTag %q and Chunks %d", st.Index, kbID, tt.wantTag, tt.wantChunks)
			}
			// BuiltAt is the modification time of the file, when there is one.
			if tt.wantTag == "" && !st.Index.BuiltAt.IsZero() {
				t.Errorf("Status returned BuiltAt %s for a knowledge base whose file could not be read, want the zero time", st.Index.BuiltAt.Format(time.RFC3339Nano))
			}
			if tt.wantTag != "" && st.Index.BuiltAt.IsZero() {
				t.Errorf("Status returned no BuiltAt for a file that exists, want its modification time")
			}
			// Status embeds nothing, so it loads nothing.
			if got := loader.count(); got != loads {
				t.Errorf("the loader was called %d times in all, want %d: Status loads no model", got, loads)
			}
		})
	}
}

func TestStatusReadyNamesChangedAndRemovedFiles(t *testing.T) {
	// Deep is accepted; the cheap size-and-time check arrives with task 3.3,
	// so every file is hashed either way in this release.
	for _, deep := range []bool{false, true} {
		t.Run(fmt.Sprintf("deep %v", deep), func(t *testing.T) {
			stubLoader(t, nil)
			e := mustOpen(t, Options{})
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection, "sub/c.md": oneSection})
			kb := KB{ID: kbID, Root: root}
			indexed(t, e, root, "v1")
			req := StatusRequest{Deep: deep}

			if st := statusOf(t, e, kb, req); st.State != KBReady || st.Changed != nil || st.Removed != nil {
				t.Errorf("Status of an unchanged folder returned %s with Changed %v and Removed %v, want ready and none", st.State, st.Changed, st.Removed)
			}

			// One file is edited, one is deleted and one is added. The image
			// is no supported format, so it is no change.
			writeFile(t, filepath.Join(root, "b.md"), "# Title\n\nEdited.\n")
			if err := os.Remove(filepath.Join(root, "sub", "c.md")); err != nil {
				t.Fatalf("remove sub/c.md: %v", err)
			}
			writeFile(t, filepath.Join(root, "d.md"), oneSection)
			writeFile(t, filepath.Join(root, "image.png"), "png")

			st := statusOf(t, e, kb, req)
			if st.State != KBReady {
				t.Fatalf("Status returned %s, want ready: the settings did not change", st.State)
			}
			if want := []string{"b.md", "d.md"}; !slices.Equal(st.Changed, want) {
				t.Errorf("Status returned Changed %v, want %v: relative to the root, slash-separated, sorted", st.Changed, want)
			}
			if want := []string{"sub/c.md"}; !slices.Equal(st.Removed, want) {
				t.Errorf("Status returned Removed %v, want %v", st.Removed, want)
			}
			// The index as it is on disk is still what the file holds.
			if st.Index.Files != 3 || st.Index.Chunks != 3 {
				t.Errorf("Status returned Files %d and Chunks %d, want 3 and 3: what the index holds", st.Index.Files, st.Index.Chunks)
			}
		})
	}
}

func TestStatusIsReadOnly(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	loads := loader.count()
	// A change on disk, so the check has something to find.
	writeFile(t, filepath.Join(root, "b.md"), "# Title\n\nEdited.\n")
	before := stampTree(t, root)

	st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(st) != 1 || st[0].State != KBReady || !slices.Equal(st[0].Changed, []string{"b.md"}) {
		t.Fatalf("Status returned %+v (error %v), want one ready status that names b.md: the check below must have had work to do", st, err)
	}
	if after := stampTree(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("Status changed the folder: before %v, after %v", before, after)
	}
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times in all, want %d: Status embeds nothing", got, loads)
	}
}

func TestStatusOrderMatchesRequest(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	// Three knowledge bases in three states: api was built with other ingest
	// options, notes has no index, and docs is ready.
	api := docsDir(t, mkdir(t, filepath.Join(base, "api")), map[string]string{"a.md": oneSection})
	notes := docsDir(t, mkdir(t, filepath.Join(base, "notes")), map[string]string{"n.md": oneSection})
	docs := docsDir(t, mkdir(t, filepath.Join(base, "docs")), map[string]string{"d.md": oneSection})
	if _, err := e.Index(context.Background(), KB{ID: "api", Root: api}, IndexOptions{Ingest: &IngestOptions{ChunkSize: 1200}}, nil); err != nil {
		t.Fatalf("Index of api: %v", err)
	}
	indexed(t, e, docs, "v1")
	forward := []KB{{ID: "api", Root: api}, {ID: "notes", Root: notes}, {ID: "docs", Root: docs}}

	got, err := e.Status(context.Background(), forward, StatusRequest{})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	var ids []string
	var states []KBState
	for _, st := range got {
		ids = append(ids, st.KB)
		states = append(states, st.State)
	}
	if want := []string{"api", "notes", "docs"}; !slices.Equal(ids, want) {
		t.Errorf("Status returned the knowledge bases %v, want %v: in request order", ids, want)
	}
	if want := []KBState{KBStale, KBMissing, KBReady}; !slices.Equal(states, want) {
		t.Errorf("Status returned the states %v, want %v", states, want)
	}

	backward := []KB{forward[2], forward[1], forward[0]}
	got, err = e.Status(context.Background(), backward, StatusRequest{})
	if err != nil {
		t.Fatalf("Status backwards: %v", err)
	}
	ids, states = nil, nil
	for _, st := range got {
		ids = append(ids, st.KB)
		states = append(states, st.State)
	}
	if want := []string{"docs", "notes", "api"}; !slices.Equal(ids, want) {
		t.Errorf("Status returned the knowledge bases %v, want %v", ids, want)
	}
	if want := []KBState{KBReady, KBMissing, KBStale}; !slices.Equal(states, want) {
		t.Errorf("Status returned the states %v, want %v", states, want)
	}
}

func TestStatusCanceled(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	indexed(t, e, root, "v1")
	loads := loader.count()
	before := stampTree(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got, err := e.Status(ctx, []KB{{ID: kbID, Root: root}}, StatusRequest{})
	if got != nil {
		t.Errorf("a cancelled Status returned %+v, want no statuses", got)
	}
	assertError(t, err, CodeCanceled, "")
	if !errors.Is(err, ErrCanceled) {
		t.Errorf("errors.Is(error, ErrCanceled) = false, want true (error: %v)", err)
	}
	if after := stampTree(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("a cancelled Status changed the folder: before %v, after %v", before, after)
	}
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times in all, want %d", got, loads)
	}
}

func TestStatusNamesTheLiveRevision(t *testing.T) {
	// A host compares the revision a search names with the one it knows. So
	// Status names the revision of the index a search in this engine reads:
	// the one the engine holds, or where a loaded index starts.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	info := indexed(t, e, root, "v1")
	if info.Revision < 1 {
		t.Fatalf("the index was built at revision %d, want 1 or more: one published revision per build", info.Revision)
	}
	if got := statusOf(t, e, kb, StatusRequest{}).Index.Revision; got != info.Revision {
		t.Errorf("Status names revision %d, want %d: the revision Index left the live index at", got, info.Revision)
	}

	other := mustOpen(t, Options{})
	if got := statusOf(t, other, kb, StatusRequest{}).Index.Revision; got != 1 {
		t.Errorf("Status in an engine that holds no live index names revision %d, want 1: where a loaded index starts", got)
	}
}

func TestStatusRejectsDuplicateIDsAndOverlap(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	docs := docsDir(t, mkdir(t, filepath.Join(base, "docs")), map[string]string{"a.md": oneSection})
	other := docsDir(t, mkdir(t, filepath.Join(base, "other")), map[string]string{"a.md": oneSection})

	got, err := e.Status(context.Background(), []KB{{ID: "docs", Root: docs}, {ID: "docs", Root: other}}, StatusRequest{})
	if got != nil {
		t.Errorf("Status returned %+v with its error, want no statuses", got)
	}
	assertError(t, err, CodeKBDuplicateID, "docs")

	got, err = e.Status(context.Background(), []KB{{ID: "all", Root: base}, {ID: "docs", Root: docs}}, StatusRequest{})
	if got != nil {
		t.Errorf("Status returned %+v with its error, want no statuses", got)
	}
	assertError(t, err, CodeKBOverlap, "docs")
}

func TestStatusReportsAKnowledgeBaseItCannotCheckAsFailed(t *testing.T) {
	// Ruling P68: an I/O error while one knowledge base is checked is that
	// knowledge base's failure, not the call's. The others are still reported,
	// and the call returns one status per knowledge base with no error.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	broken := docsDir(t, mkdir(t, filepath.Join(base, "broken")), map[string]string{"a.md": oneSection, "b.md": oneSection})
	healthy := docsDir(t, mkdir(t, filepath.Join(base, "healthy")), map[string]string{"a.md": oneSection})
	indexed(t, e, broken, "v1")
	indexed(t, e, healthy, "v1")
	// b.md of the first can no longer be read once the walk has listed it.
	unreadable := filepath.Join(realPath(t, broken), "b.md")
	// The cheap check only opens a file whose size or time moved.
	touchFile(t, unreadable)
	stubFileState(t, func(root, p string) (index.FileState, error) {
		if p == unreadable {
			return index.FileState{}, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
		}
		return ingest.FileStateFor(root, p)
	})

	got, err := e.Status(context.Background(), []KB{{ID: "broken", Root: broken}, {ID: "healthy", Root: healthy}}, StatusRequest{})
	if err != nil {
		t.Fatalf("Status of a knowledge base with an unreadable file beside a healthy one: %v, want no error", err)
	}
	if len(got) != 2 {
		t.Fatalf("Status of two knowledge bases returned %d statuses, want 2", len(got))
	}
	if got[0].KB != "broken" || got[0].State != KBFailed {
		t.Errorf("Status returned %q as %s, want broken as failed: a file of its folder could not be read during the check", got[0].KB, got[0].State)
	}
	if got[1].KB != "healthy" || got[1].State != KBReady {
		t.Errorf("Status returned %q as %s, want healthy as ready: another knowledge base's failed check is not its", got[1].KB, got[1].State)
	}
	// What the file records was read before the folder was checked, so it is
	// still reported. Changed and Removed are for a ready index only.
	if st := got[0]; st.Index.KB != "broken" || st.Index.SourceTag != "v1" || st.Index.Files != 2 || st.Index.Chunks != 2 {
		t.Errorf("Status reported KB %q, SourceTag %q, Files %d and Chunks %d for broken, want broken, v1, 2 and 2: what the file records",
			st.Index.KB, st.Index.SourceTag, st.Index.Files, st.Index.Chunks)
	}
	if got[0].Changed != nil || got[0].Removed != nil {
		t.Errorf("Status reported Changed %v and Removed %v for a knowledge base whose check failed, want none", got[0].Changed, got[0].Removed)
	}
}

func TestStatusSkipsAFileThatVanishesDuringTheCheck(t *testing.T) {
	// A live folder changes under a check. A file that is on the walk and is
	// gone by the time it is hashed is skipped, as a file no longer on disk:
	// the check neither fails on it nor counts it as changed (ruling P68).
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection, "c.md": oneSection}))
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	// The folder moves on: b.md is edited and d.md is new.
	writeFile(t, filepath.Join(root, "b.md"), "# Title\n\nEdited.\n")
	writeFile(t, filepath.Join(root, "d.md"), oneSection)
	// a.md, which the index holds, and d.md, which it does not, are removed
	// after the walk has listed them and before they are hashed.
	vanish := map[string]bool{filepath.Join(root, "a.md"): true, filepath.Join(root, "d.md"): true}
	// a.md is touched so the cheap check hashes it and the seam can remove it.
	touchFile(t, filepath.Join(root, "a.md"))
	stubFileState(t, func(root, p string) (index.FileState, error) {
		if vanish[p] {
			if err := os.Remove(p); err != nil {
				return index.FileState{}, err
			}
		}
		return ingest.FileStateFor(root, p)
	})

	got, err := e.Status(context.Background(), []KB{kb}, StatusRequest{})
	if err != nil {
		t.Fatalf("Status over files that vanish between the walk and their hash: %v, want no error", err)
	}
	if len(got) != 1 {
		t.Fatalf("Status of one knowledge base returned %d statuses, want 1", len(got))
	}
	st := got[0]
	if st.State != KBReady {
		t.Fatalf("Status returned %s, want ready: the settings did not change", st.State)
	}
	if want := []string{"b.md"}; !slices.Equal(st.Changed, want) {
		t.Errorf("Status returned Changed %v, want %v: a.md and d.md were gone before they could be compared", st.Changed, want)
	}
	if want := []string{"a.md"}; !slices.Equal(st.Removed, want) {
		t.Errorf("Status returned Removed %v, want %v: the index holds a.md, which is no longer on disk, and never held d.md", st.Removed, want)
	}
}

func TestStatusCanceledDuringTheCheckFailsTheCall(t *testing.T) {
	// A cancel is the request's, not one knowledge base's: it fails the call
	// with CANCELED and no status, where an I/O error is reported for the one
	// knowledge base alone (ruling P68).
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection}))
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The cheap check has to hash a.md for the seam to be reached.
	touchFile(t, filepath.Join(root, "a.md"))
	stubFileState(t, func(root, p string) (index.FileState, error) {
		// Cancelled while a.md, the first file of the walk, is hashed.
		cancel()
		return ingest.FileStateFor(root, p)
	})

	got, err := e.Status(ctx, []KB{kb}, StatusRequest{})
	if got != nil {
		t.Errorf("a Status cancelled during its check returned %+v, want no statuses", got)
	}
	assertError(t, err, CodeCanceled, "")
	if !errors.Is(err, ErrCanceled) {
		t.Errorf("errors.Is(error, ErrCanceled) = false, want true (error: %v)", err)
	}
}

// truncate cuts a file to n bytes; a negative n keeps all but -n.
func truncate(t *testing.T, path string, n int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if n < 0 {
		n = len(data) + n
	}
	if n <= 0 || n >= len(data) {
		t.Fatalf("cannot cut %s of %d bytes to %d bytes", path, len(data), n)
	}
	if err := os.WriteFile(path, data[:n], 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
