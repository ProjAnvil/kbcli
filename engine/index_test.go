package engine

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/ingest"
)

// The signatures v0.4.1 wrote for config.Default() under the two profiles
// (captured in internal/index/signature_test.go). An index the engine builds
// for the same settings must carry the same one, or every user's index turns
// stale on upgrade (decision A6).
const (
	liteSignature = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model="
	proSignature  = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=rembed|embed_model=|embed_domain=v2"
)

// kbID is the ID every knowledge base of this file is given.
const kbID = "docs"

// oneSection is a Markdown file with one heading and a short body: one chunk
// under the default options, and under any chunk size of 100 runes or more.
const oneSection = "# Title\n\nA short body.\n"

// longBody is one heading and a body of about 700 runes: still one chunk
// under the default options (a section may hold 1000), and many under a chunk
// size of 100.
var longBody = "# Title\n\n" + strings.Repeat("lorem ipsum dolor ", 40)

// longText is about 12,600 runes of plain text under one heading: several
// chunks at a chunk size of 4000.
var longText = "# Title\n\n" + strings.Repeat("lorem ipsum dolor ", 700)

func TestIndexReportsCountsAndWritesFile(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), map[string]string{
		"a.md":      "# A\n\nalpha\n",
		"notes.md":  "# Notes\n\nbeta\n",
		"sub/b.md":  "# B\n\ngamma\n",
		"image.png": "not a supported format\n",
	}))
	const tag = "fingerprint-1"

	before := time.Now()
	info, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{SourceTag: tag}, nil)
	after := time.Now()
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	// One heading and a short body is one chunk for each of the three Markdown
	// files. The image is no supported format, so it is neither a file nor a chunk.
	if info.KB != kbID || info.Files != 3 || info.Chunks != 3 {
		t.Errorf("Index returned KB %q, Files %d and Chunks %d, want %q, 3 and 3", info.KB, info.Files, info.Chunks, kbID)
	}
	if info.Changed != 0 || info.Removed != 0 {
		t.Errorf("Index returned Changed %d and Removed %d, want 0 and 0: a build replaces everything", info.Changed, info.Removed)
	}
	if info.Revision == 0 {
		t.Errorf("Index returned revision 0 for an index with chunks, want the revision of the live index")
	}
	if info.BuiltAt.Before(before) || info.BuiltAt.After(after) {
		t.Errorf("Index returned BuiltAt %s, want the time of the build, between %s and %s",
			info.BuiltAt.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano), after.Format(time.RFC3339Nano))
	}
	if info.Signature != liteSignature {
		t.Errorf("Index returned the signature\n %s\n want the one v0.4.1 writes for the default settings\n %s", info.Signature, liteSignature)
	}
	if info.SourceTag != tag {
		t.Errorf("Index returned SourceTag %q, want %q", info.SourceTag, tag)
	}
	if info.Forced != nil || info.StaleFields != nil {
		t.Errorf("Index returned Forced %+v and StaleFields %v, want none", info.Forced, info.StaleFields)
	}
	if !reflect.DeepEqual(info.Effective, QueryOptions{}) {
		t.Errorf("Index returned Effective %+v, want the zero QueryOptions: no default is filled in this release", info.Effective)
	}

	path := indexPath(root)
	want := index.Header{
		Version:         index.FileVersion,
		Dim:             embed.Dim,
		EmbedderVersion: embed.LocalVersion,
		Root:            root,
		BuildSignature:  liteSignature,
		SourceTag:       tag,
	}
	if got := peek(t, path); got != want {
		t.Errorf("the file header is %+v, want %+v", got, want)
	}

	_, chunks, sources, err := index.ReadPayload(path)
	if err != nil {
		t.Fatalf("ReadPayload(%s): %v", path, err)
	}
	var names []string
	for _, s := range sources {
		names = append(names, s.Path)
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.Path)))
		if err != nil {
			t.Fatalf("read %s: %v", s.Path, err)
		}
		// A file's hash is the SHA-256 of its bytes.
		sum := sha256.Sum256(data)
		if s.SHA256 != hex.EncodeToString(sum[:]) || s.Size != int64(len(data)) {
			t.Errorf("the index records %s as size %d with hash %s, want %d and %s", s.Path, s.Size, s.SHA256, len(data), hex.EncodeToString(sum[:]))
		}
	}
	if want := []string{"a.md", "notes.md", "sub/b.md"}; !slices.Equal(names, want) {
		t.Errorf("the index holds the sources %v, want %v", names, want)
	}
	if len(chunks) != 3 {
		t.Errorf("the file holds %d chunks, want 3", len(chunks))
	}
}

func TestIndexZeroChunksWritesNoFile(t *testing.T) {
	ctx := context.Background()

	t.Run("a supported file with no content", func(t *testing.T) {
		loader := stubLoader(t, nil)
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": ""})
		var log progressLog
		info, err := e.Index(ctx, KB{ID: kbID, Root: root}, IndexOptions{SourceTag: "v1"}, log.report)
		if err != nil {
			t.Fatalf("Index of a folder whose one file is empty: %v, want success (ruling 6)", err)
		}
		if info.Files != 1 || info.Chunks != 0 {
			t.Errorf("Index returned Files %d and Chunks %d, want 1 and 0: the counts say why nothing was built", info.Files, info.Chunks)
		}
		if info.SourceTag != "v1" || info.Signature != liteSignature {
			t.Errorf("Index returned SourceTag %q and signature %q, want the tag and the settings of the call", info.SourceTag, info.Signature)
		}
		// Nothing was built, so there is no revision and no time it was built.
		if info.Revision != 0 || !info.BuiltAt.IsZero() {
			t.Errorf("Index returned Revision %d and BuiltAt %s for an index that was not built, want 0 and the zero time", info.Revision, info.BuiltAt.Format(time.RFC3339Nano))
		}
		if _, err := os.Stat(indexPath(root)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Index of zero chunks left %s (error %v), want no file", indexPath(root), err)
		}
		// Nothing was saved, so nothing reports a save.
		if got, want := log.phases(), []string{PhaseLoadingModel, PhaseScanning, PhaseIndexing}; !slices.Equal(got, want) {
			t.Errorf("progress reported the phases %v, want %v", got, want)
		}
		if got := loader.count(); got != 1 {
			t.Errorf("the loader was called %d times, want 1: the model is loaded before the walk says the folder is empty", got)
		}
	})

	t.Run("an index that is already there is left untouched", func(t *testing.T) {
		stubLoader(t, nil)
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
		indexed(t, e, root, "v1")
		before := stampFile(t, indexPath(root))

		// The folder now indexes to zero chunks, for any reason: here its one
		// file was emptied.
		writeFile(t, filepath.Join(root, "a.md"), "")
		info, err := e.Index(ctx, KB{ID: kbID, Root: root}, IndexOptions{SourceTag: "v2"}, nil)
		if err != nil {
			t.Fatalf("Index of zero chunks over an existing index: %v, want success", err)
		}
		if info.Chunks != 0 {
			t.Errorf("Index returned Chunks %d, want 0", info.Chunks)
		}
		if after := stampFile(t, indexPath(root)); after != before {
			t.Errorf("the index file changed (size %d, modified %s) although nothing was built, want the file of before (size %d, modified %s)",
				after.size, after.mtime.Format(time.RFC3339Nano), before.size, before.mtime.Format(time.RFC3339Nano))
		}
	})
}

func TestIndexFolderWithoutSupportedFilesSucceeds(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"image.png": "png", "run.sh": "echo hi\n"})

	info, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{}, nil)
	if err != nil {
		t.Fatalf("Index of a folder without supported files: %v, want success", err)
	}
	if info.Files != 0 || info.Chunks != 0 {
		t.Errorf("Index returned Files %d and Chunks %d, want 0 and 0", info.Files, info.Chunks)
	}
	if _, err := os.Stat(indexPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Index left %s (error %v), want no file", indexPath(root), err)
	}
}

func TestIndexSourceTagRoundTrip(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	ctx := context.Background()

	if _, err := e.Index(ctx, kb, IndexOptions{SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index: %v", err)
	}
	assertStatusTag(t, e, kb, "v1")
	if got := peek(t, indexPath(root)).SourceTag; got != "v1" {
		t.Errorf("the file records the source tag %q after Index, want %q", got, "v1")
	}

	// A tag is written with an applied change; on its own there is no write.
	writeFile(t, filepath.Join(root, "a.md"), "# A\n\nchanged before the tagged Update\n")
	info, err := e.Update(ctx, kb, "", "v2", nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if info.SourceTag != "v2" || info.Changed != 1 {
		t.Errorf("Update returned SourceTag %q and Changed %d, want %q and 1", info.SourceTag, info.Changed, "v2")
	}
	assertStatusTag(t, e, kb, "v2")
	if got := peek(t, indexPath(root)).SourceTag; got != "v2" {
		t.Errorf("the file records the source tag %q after Update, want %q", got, "v2")
	}
}

func TestExcludeHiddenIndexesSameAsWithout(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	// Folder A holds what a folder picks up in use: a Finder file, a repository
	// and two hidden entries. .draft.md (ruling P65) is what tells "hidden
	// entries skipped" from "the option ignored": the walk always skips a
	// dot-directory, and .DS_Store is no supported format, so without a
	// hidden supported file this case would pass with the option ignored.
	a := docsDir(t, mkdir(t, filepath.Join(base, "a")), map[string]string{
		"a.md":         "# A\n\nalpha\n",
		".DS_Store":    "finder",
		"notes.md":     "# Notes\n\nbeta\n",
		".git/x.md":    "# X\n\nx\n",
		".hidden/b.md": "# B\n\nbeta\n",
		".draft.md":    "# Draft\n\nnot yet\n",
	})
	b := docsDir(t, mkdir(t, filepath.Join(base, "b")), map[string]string{
		"a.md":     "# A\n\nalpha\n",
		"notes.md": "# Notes\n\nbeta\n",
	})
	ctx := context.Background()

	with, err := e.Index(ctx, KB{ID: "a", Root: a}, IndexOptions{Ingest: &IngestOptions{ExcludeHidden: true}}, nil)
	if err != nil {
		t.Fatalf("Index of A with hidden files excluded: %v", err)
	}
	without, err := e.Index(ctx, KB{ID: "b", Root: b}, IndexOptions{}, nil)
	if err != nil {
		t.Fatalf("Index of B: %v", err)
	}
	if with.Files != 2 || with.Chunks != 2 {
		t.Errorf("A with hidden files excluded indexed %d files into %d chunks, want 2 and 2", with.Files, with.Chunks)
	}
	if with.Files != without.Files || with.Chunks != without.Chunks {
		t.Errorf("A with hidden files excluded gives Files %d and Chunks %d, B gives %d and %d, want the same", with.Files, with.Chunks, without.Files, without.Chunks)
	}

	aSources, aChunks := readIndex(t, indexPath(a))
	bSources, bChunks := readIndex(t, indexPath(b))
	for _, name := range []string{"a.md", "notes.md"} {
		if aSources[name].SHA256 != bSources[name].SHA256 {
			t.Errorf("%s is recorded with hash %s in A and %s in B, want the same", name, aSources[name].SHA256, bSources[name].SHA256)
		}
		if got, want := chunkIDs(aChunks[name]), chunkIDs(bChunks[name]); !slices.Equal(got, want) {
			t.Errorf("%s has the chunk IDs %v in A and %v in B, want the same", name, got, want)
		}
	}
	var hidden []string
	for name := range aSources {
		if strings.HasPrefix(name, ".") {
			hidden = append(hidden, name)
		}
	}
	if hidden != nil {
		t.Errorf("A with hidden files excluded still holds the hidden sources %v, want none", hidden)
	}
}

func TestExcludeHiddenOffByDefault(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, ".draft.md": oneSection})
	ctx := context.Background()

	for _, tt := range []struct {
		name string
		opts IndexOptions
	}{
		{"no ingest options", IndexOptions{}},
		{"the option off", IndexOptions{Ingest: &IngestOptions{}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info, err := e.Index(ctx, KB{ID: kbID, Root: root}, tt.opts, nil)
			if err != nil {
				t.Fatalf("Index: %v", err)
			}
			if info.Files != 2 {
				t.Errorf("Index returned Files %d, want 2: a hidden .md file is indexed, as it always was", info.Files)
			}
			sources, _ := readIndex(t, indexPath(root))
			var names []string
			for name := range sources {
				names = append(names, name)
			}
			slices.Sort(names)
			if want := []string{".draft.md", "a.md"}; !slices.Equal(names, want) {
				t.Errorf("the index holds the sources %v, want %v", names, want)
			}
			// A signature without the exclude_hidden key is what every index
			// before the option carries.
			if got := peek(t, indexPath(root)).BuildSignature; got != liteSignature {
				t.Errorf("the file carries the signature %s, want %s", got, liteSignature)
			}
		})
	}
}

func TestIndexResolvesSymlinkedRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symbolic link needs a privilege or Developer Mode on Windows")
	}
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	docs := docsDir(t, mkdir(t, filepath.Join(base, "docs")), map[string]string{"a.md": oneSection, "notes.md": oneSection})
	link := filepath.Join(base, "link")
	symlink(t, docs, link)
	ctx := context.Background()

	throughLink, err := e.Index(ctx, KB{ID: kbID, Root: link}, IndexOptions{}, nil)
	if err != nil {
		t.Fatalf("Index through the symlink: %v", err)
	}
	direct, err := e.Index(ctx, KB{ID: kbID, Root: docs}, IndexOptions{}, nil)
	if err != nil {
		t.Fatalf("Index of the real path: %v", err)
	}
	if throughLink.Files != 2 || throughLink.Files != direct.Files || throughLink.Chunks != direct.Chunks {
		t.Errorf("Index through the symlink gives Files %d and Chunks %d, the real path gives %d and %d, want 2, 2 for both",
			throughLink.Files, throughLink.Chunks, direct.Files, direct.Chunks)
	}

	// One file, under the real path, and a header that names the real root.
	real := realPath(t, docs)
	path := filepath.Join(real, index.DefaultFileName)
	if got := peek(t, path).Root; got != real {
		t.Errorf("the header records the root %s, want the real path %s", got, real)
	}
	var indexes []string
	for name := range stampTree(t, base) {
		if strings.HasSuffix(name, index.DefaultFileName) {
			indexes = append(indexes, name)
		}
	}
	if want := []string{"docs/" + index.DefaultFileName}; !slices.Equal(indexes, want) {
		t.Errorf("the index files under %s are %v, want %v: one, beside the files it indexes", base, indexes, want)
	}
}

func TestIndexCanceledWritesNothing(t *testing.T) {
	rows := []struct {
		name   string
		cancel func(p Progress) bool // whether this report is the one to cancel in
		loaded int                   // how many loads the loader has seen by then
	}{
		{"while the model loads", func(p Progress) bool { return p.Phase == PhaseLoadingModel }, 0},
		{"while the folder is scanned", func(p Progress) bool { return p.Phase == PhaseScanning }, 1},
		{"while the first file is indexed", func(p Progress) bool { return p.Phase == PhaseIndexing && p.FilesDone == 1 }, 1},
		{"while the last file is indexed", func(p Progress) bool { return p.Phase == PhaseIndexing && p.FilesDone == p.FilesTotal }, 1},
		{"while the index is saved", func(p Progress) bool { return p.Phase == PhaseSaving }, 1},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			loader := stubLoader(t, nil)
			e := mustOpen(t, Options{})
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection, "c.md": oneSection})
			// A build that goes all the way writes the index file into the folder,
			// so a folder that is unchanged afterwards says nothing was written.
			before := stampTree(t, root)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			info, err := e.Index(ctx, KB{ID: kbID, Root: root}, IndexOptions{SourceTag: "v1"}, func(p Progress) {
				if tt.cancel(p) {
					cancel()
				}
			})
			assertError(t, err, CodeCanceled, kbID)
			if !errors.Is(err, ErrCanceled) {
				t.Errorf("errors.Is(error, ErrCanceled) = false, want true (error: %v)", err)
			}
			assertZeroInfo(t, info)
			if got := loader.count(); got != tt.loaded {
				t.Errorf("the loader was called %d times, want %d: a cancelled call stops where it is", got, tt.loaded)
			}
			if after := stampTree(t, root); !reflect.DeepEqual(before, after) {
				t.Errorf("a cancelled Index changed the folder: before %v, after %v", before, after)
			}
		})
	}
}

func TestIndexProgressPhases(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "sub/b.md": oneSection, "c.md": oneSection})
	var log progressLog

	if _, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{SourceTag: "v1"}, log.report); err != nil {
		t.Fatalf("Index: %v", err)
	}
	// One report before the model loads and one after the walk, one per file,
	// and one before the file is written. Files come in the walk's order, by
	// path: sub/b.md sorts after c.md.
	want := []Progress{
		{Phase: PhaseLoadingModel},
		{Phase: PhaseScanning, FilesTotal: 3},
		{Phase: PhaseIndexing, FilesDone: 1, FilesTotal: 3, Chunks: 1, Current: "a.md"},
		{Phase: PhaseIndexing, FilesDone: 2, FilesTotal: 3, Chunks: 2, Current: "c.md"},
		{Phase: PhaseIndexing, FilesDone: 3, FilesTotal: 3, Chunks: 3, Current: "b.md"},
		{Phase: PhaseSaving, FilesDone: 3, FilesTotal: 3, Chunks: 3},
	}
	if got := log.reports; !reflect.DeepEqual(got, want) {
		t.Errorf("Index reported\n %+v\n want\n %+v", got, want)
	}
}

func TestIndexRejectsUnknownOptions(t *testing.T) {
	rows := []struct {
		name string
		opts IndexOptions
	}{
		{"an unknown profile", IndexOptions{Profile: "turbo"}},
		{"an unknown embedder under lite, which would otherwise force it back", IndexOptions{Embedder: "no-such-provider"}},
		{"an unknown embedder under pro, which would otherwise force it away", IndexOptions{Profile: ProfilePro, Embedder: "no-such-provider"}},
		{"an unknown chunk strategy", IndexOptions{Ingest: &IngestOptions{ChunkStrategy: "semantic"}}},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			loader := stubLoader(t, nil)
			e := mustOpen(t, Options{})
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})

			info, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, tt.opts, nil)
			assertZeroInfo(t, info)
			got := assertError(t, err, CodeInvalidArgument, "")
			if got.KB != "" {
				t.Errorf("the error names the knowledge base %q, want none: the options are the host's, not one folder's (error: %v)", got.KB, err)
			}
			// An unknown provider never reaches the loader (ruling P44).
			if got := loader.count(); got != 0 {
				t.Errorf("the loader was called %d times for options that are not valid, want 0", got)
			}
			if _, err := os.Stat(indexPath(root)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Index left %s (error %v), want no file", indexPath(root), err)
			}
		})
	}
}

func TestIndexMissingModelIsProfileUnsupported(t *testing.T) {
	missing := true
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.provider != embed.ProviderRembed || missing {
			return nil, fmt.Errorf("%w: %s is not in the model cache", embed.ErrModelMissing, call.model)
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	e := mustOpen(t, Options{}) // AllowDownload is false
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	ctx := context.Background()

	_, err := e.Index(ctx, kb, IndexOptions{Profile: ProfilePro}, nil)
	got := assertError(t, err, CodeProfileUnsupported, kbID)
	if got.Stage != "" {
		t.Errorf("the error names the stage %q, want none (error: %v)", got.Stage, err)
	}
	if !errors.Is(err, embed.ErrModelMissing) {
		t.Errorf("errors.Is(error, embed.ErrModelMissing) = false, want true: the loader's reason is kept (error: %v)", err)
	}
	if _, err := os.Stat(indexPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a build without its model left %s (error %v), want no file", indexPath(root), err)
	}
	// The loader was asked for the profile's default model, and for nothing
	// from the network.
	call := loader.call(t, 0)
	if call.provider != embed.ProviderRembed || call.model != embed.DefaultRembedRef {
		t.Errorf("the loader was asked for %q and %q, want %q and %q", call.provider, call.model, embed.ProviderRembed, embed.DefaultRembedRef)
	}
	if call.opts.AllowDownload {
		t.Errorf("the loader was told it may download (LoadOptions %+v), want AllowDownload false", call.opts)
	}

	// With the model in place the same call goes through.
	missing = false
	if info, err := e.Index(ctx, kb, IndexOptions{Profile: ProfilePro}, nil); err != nil || info.Chunks != 1 {
		t.Errorf("Index with the model in place returned %+v and %v, want 1 chunk and no error", info, err)
	}
}

func TestProSignatureKeepsAnEmptyEmbedModel(t *testing.T) {
	// v0.4.1 writes embed_model= (empty) for a pro index built without a
	// configured model. The engine resolves the model it loads, but the
	// signature must record what the host gave, or that index turns stale.
	ctx := context.Background()

	t.Run("an index the engine builds", func(t *testing.T) {
		stubNeuralLoader(t)
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
		kb := KB{ID: kbID, Root: root}
		if _, err := e.Index(ctx, kb, IndexOptions{Profile: ProfilePro}, nil); err != nil {
			t.Fatalf("Index under pro: %v", err)
		}
		path := indexPath(root)
		if got := peek(t, path).BuildSignature; got != proSignature {
			t.Errorf("the file carries the signature\n %s\n want the one v0.4.1 writes for pro\n %s", got, proSignature)
		}
		if want := embed.DomainVersion(embed.ProviderRembed, ""); peek(t, path).EmbedderVersion != want {
			t.Errorf("the file records the domain %q, want %q: the model that was loaded", peek(t, path).EmbedderVersion, want)
		}
		st := statusOf(t, e, kb, StatusRequest{Profile: ProfilePro})
		if st.State != KBReady || st.Index.StaleFields != nil {
			t.Errorf("Status under pro reports %s with StaleFields %v, want ready and none", st.State, st.Index.StaleFields)
		}
	})

	t.Run("an index v0.4.1 left", func(t *testing.T) {
		stubNeuralLoader(t)
		e := mustOpen(t, Options{})
		root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}))
		path := indexPath(root)
		store := index.New(newTestEmbedder(embed.DomainVersion(embed.ProviderRembed, "")), root)
		res, err := ingest.ChunkFile(root, filepath.Join(root, "a.md"), ingest.DefaultOptions())
		if err != nil {
			t.Fatalf("ChunkFile: %v", err)
		}
		if err := store.Add(res.Chunks); err != nil {
			t.Fatalf("Add: %v", err)
		}
		store.SetSource(res.State)
		store.SetBuildSignature(proSignature)
		if err := store.Save(path); err != nil {
			t.Fatalf("Save: %v", err)
		}

		st := statusOf(t, e, KB{ID: kbID, Root: root}, StatusRequest{Profile: ProfilePro})
		if st.State != KBReady || st.Index.StaleFields != nil {
			t.Errorf("Status under pro reports %s with StaleFields %v for an index v0.4.1 built, want ready and none", st.State, st.Index.StaleFields)
		}
	})
}

func TestProfileEmbedderRules(t *testing.T) {
	withProfile := func(p Profile, in IndexOptions) IndexOptions {
		in.Profile = p
		return in
	}
	liteNote := PolicyNote{Field: "embedder", Old: "rembed", New: "local", Reason: ForcedLiteEmbedder}
	proNote := PolicyNote{Field: "embedder", Old: "local", New: "rembed", Reason: ForcedProEmbedder}

	t.Run("what each profile indexes with", func(t *testing.T) {
		rows := []struct {
			name     string
			in       IndexOptions
			embedder string       // what the engine loads
			model    string       // the model ref the loader is asked for
			sig      [2]string    // embedder and embed_model as the signature records them
			notes    []PolicyNote // what was forced
		}{
			{"the defaults", IndexOptions{}, "local", "", [2]string{"local", ""}, nil},
			{"a neural embedder under lite", IndexOptions{Embedder: "rembed"}, "local", "", [2]string{"local", ""}, []PolicyNote{liteNote}},
			{"a neural model under lite", IndexOptions{Embedder: "rembed", EmbedModel: "org/x"}, "local", "", [2]string{"local", "org/x"}, []PolicyNote{liteNote}},
			{"pro without a model", withProfile(ProfilePro, IndexOptions{}), "rembed", embed.DefaultRembedRef, [2]string{"rembed", ""}, nil},
			{"pro over the hash embedder", withProfile(ProfilePro, IndexOptions{Embedder: "local"}), "rembed", embed.DefaultRembedRef, [2]string{"rembed", ""}, []PolicyNote{proNote}},
			{"pro with a model", withProfile(ProfilePro, IndexOptions{EmbedModel: "org/x"}), "rembed", "org/x", [2]string{"rembed", "org/x"}, nil},
			{"the profile spelled out", withProfile(ProfileLite, IndexOptions{}), "local", "", [2]string{"local", ""}, nil},
			{"custom without an embedder", withProfile(ProfileCustom, IndexOptions{}), "local", "", [2]string{"local", ""}, nil},
			{"custom with the neural embedder", withProfile(ProfileCustom, IndexOptions{Embedder: "rembed"}), "rembed", embed.DefaultRembedRef, [2]string{"rembed", ""}, nil},
			{"custom with the neural embedder and a model", withProfile(ProfileCustom, IndexOptions{Embedder: "rembed", EmbedModel: "org/y"}), "rembed", "org/y", [2]string{"rembed", "org/y"}, nil},
		}
		for _, tt := range rows {
			t.Run(tt.name, func(t *testing.T) {
				res, sig, notes, err := indexOptionsFor(tt.in)
				if err != nil {
					t.Fatalf("indexOptionsFor(%+v): %v", tt.in, err)
				}
				if res.Embedder != tt.embedder || res.EmbedModel != tt.model {
					t.Errorf("the engine would load %q and %q, want %q and %q", res.Embedder, res.EmbedModel, tt.embedder, tt.model)
				}
				if sig.Embedder != tt.sig[0] || sig.EmbedModel != tt.sig[1] {
					t.Errorf("the signature records embedder %q and embed_model %q, want %q and %q: what the host gave",
						sig.Embedder, sig.EmbedModel, tt.sig[0], tt.sig[1])
				}
				if !slices.Equal(notes, tt.notes) {
					t.Errorf("the forced notes are %+v, want %+v", notes, tt.notes)
				}
			})
		}
	})

	t.Run("the signatures v0.4.1 wrote", func(t *testing.T) {
		_, sig, _, err := indexOptionsFor(IndexOptions{})
		if err != nil {
			t.Fatalf("indexOptionsFor(defaults): %v", err)
		}
		if got := index.Signature(sig); got != liteSignature {
			t.Errorf("the default settings sign as\n %s\n want\n %s", got, liteSignature)
		}
		_, sig, _, err = indexOptionsFor(IndexOptions{Profile: ProfilePro})
		if err != nil {
			t.Fatalf("indexOptionsFor(pro): %v", err)
		}
		if got := index.Signature(sig); got != proSignature {
			t.Errorf("pro without a model signs as\n %s\n want\n %s", got, proSignature)
		}
	})

	t.Run("the forced notes of a build", func(t *testing.T) {
		stubNeuralLoader(t)
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})

		info, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{Embedder: "rembed"}, nil)
		if err != nil {
			t.Fatalf("Index under lite with a neural embedder: %v", err)
		}
		if !slices.Equal(info.Forced, []PolicyNote{liteNote}) {
			t.Errorf("Index reported Forced %+v, want %+v", info.Forced, []PolicyNote{liteNote})
		}
		// The hash embedder built the file, as the profile requires.
		if got := peek(t, indexPath(root)).EmbedderVersion; got != embed.LocalVersion {
			t.Errorf("the file records the domain %q, want %q", got, embed.LocalVersion)
		}
	})

	t.Run("ingest defaults", func(t *testing.T) {
		rows := []struct {
			name string
			in   *IngestOptions
			want IngestOptions
		}{
			{"no options", nil, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(200), SectionSize: 1000, ChunkStrategy: "auto"}},
			{"an empty struct", &IngestOptions{}, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(200), SectionSize: 1000, ChunkStrategy: "auto"}},
			{"only hidden files excluded", &IngestOptions{ExcludeHidden: true}, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(200), SectionSize: 1000, ChunkStrategy: "auto", ExcludeHidden: true}},
			{"a chunk size", &IngestOptions{ChunkSize: 1200}, IngestOptions{ChunkSize: 1200, ChunkOverlap: Int(200), SectionSize: 1000, ChunkStrategy: "auto"}},
			{"an overlap of 0 is a real zero", &IngestOptions{ChunkOverlap: Int(0)}, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(0), SectionSize: 1000, ChunkStrategy: "auto"}},
			{"negative sizes", &IngestOptions{ChunkSize: -5, ChunkOverlap: Int(-1)}, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(200), SectionSize: 1000, ChunkStrategy: "auto"}},
			{"the fixed strategy", &IngestOptions{ChunkStrategy: "fixed", SectionSize: 700}, IngestOptions{ChunkSize: 4000, ChunkOverlap: Int(200), SectionSize: 700, ChunkStrategy: "fixed"}},
		}
		for _, tt := range rows {
			t.Run(tt.name, func(t *testing.T) {
				res, sig, _, err := indexOptionsFor(IndexOptions{Ingest: tt.in})
				if err != nil {
					t.Fatalf("indexOptionsFor(Ingest %+v): %v", tt.in, err)
				}
				if !reflect.DeepEqual(res.Ingest, tt.want) {
					t.Errorf("the ingest options are %+v, want %+v", res.Ingest, tt.want)
				}
				// The signature carries the same four numbers and names.
				if sig.ChunkSize != tt.want.ChunkSize || sig.ChunkOverlap != *tt.want.ChunkOverlap ||
					sig.SectionSize != tt.want.SectionSize || sig.ChunkStrategy != tt.want.ChunkStrategy ||
					sig.ExcludeHidden != tt.want.ExcludeHidden {
					t.Errorf("the signature records %+v, want the ingest options %+v", sig, tt.want)
				}
			})
		}
	})

	t.Run("ApplyProfileOptions forces a build's embedder and, under lite, nothing the query keeps", func(t *testing.T) {
		// The query-time rules themselves are pinned in query_test.go; this is
		// the two halves in one call.
		in := IndexOptions{Embedder: "rembed"}
		got, gotQuery, notes := ApplyProfileOptions(in, QueryOptions{TopK: 10})
		if got.Embedder != "local" {
			t.Errorf("ApplyProfileOptions gave %+v, want the embedder forced to local", got)
		}
		// The query comes back with its defaults filled; a lite user's top_k stays.
		if gotQuery.TopK != 10 || gotQuery.CandidateK != 40 || gotQuery.RerankEnabled || gotQuery.QueryTranslation != "auto" {
			t.Errorf("ApplyProfileOptions gave the query %+v, want its defaults with TopK 10", gotQuery)
		}
		if !slices.Equal(notes, []PolicyNote{liteNote}) {
			t.Errorf("ApplyProfileOptions gave the notes %+v, want %+v: only the embedder was forced", notes, []PolicyNote{liteNote})
		}
	})
}

func TestEmbedChoiceFor(t *testing.T) {
	rows := []struct {
		name     string
		profile  Profile
		explicit string
		want     embedChoice
	}{
		{"lite", ProfileLite, "", embedChoice{Provider: "local"}},
		{"an empty profile reads as lite", "", "", embedChoice{Provider: "local"}},
		{"lite over a neural embedder", ProfileLite, "rembed", embedChoice{Provider: "local"}},
		{"pro", ProfilePro, "", embedChoice{Provider: "rembed", Model: embed.DefaultRembedRef}},
		{"pro over the hash embedder", ProfilePro, "local", embedChoice{Provider: "rembed", Model: embed.DefaultRembedRef}},
		{"custom without an embedder", ProfileCustom, "", embedChoice{Provider: "local"}},
		{"custom with the neural embedder", ProfileCustom, "rembed", embedChoice{Provider: "rembed", Model: embed.DefaultRembedRef}},
		{"custom with the hash embedder", ProfileCustom, "local", embedChoice{Provider: "local"}},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			got, err := embedChoiceFor(tt.profile, tt.explicit)
			if err != nil {
				t.Fatalf("embedChoiceFor(%q, %q): %v", tt.profile, tt.explicit, err)
			}
			if got != tt.want {
				t.Errorf("embedChoiceFor(%q, %q) = %+v, want %+v", tt.profile, tt.explicit, got, tt.want)
			}
			// A choice is always one this kbcli can name a domain for.
			if domain := embed.DomainVersion(got.Provider, got.Model); domain == "" {
				t.Errorf("embedChoiceFor(%q, %q) returned a provider with no domain: %+v", tt.profile, tt.explicit, got)
			}
		})
	}

	t.Run("a provider that is not known", func(t *testing.T) {
		// Ruling P44: an unknown provider is refused here, whatever the
		// profile would make of it, and never reaches embed.DomainVersion.
		for _, tt := range []struct {
			profile  Profile
			explicit string
		}{
			{ProfileCustom, "no-such-provider"},
			{ProfileLite, "no-such-provider"},
			{ProfilePro, "no-such-provider"},
		} {
			got, err := embedChoiceFor(tt.profile, tt.explicit)
			if got != (embedChoice{}) {
				t.Errorf("embedChoiceFor(%q, %q) returned %+v, want none", tt.profile, tt.explicit, got)
			}
			assertError(t, err, CodeInvalidArgument, "")
		}
	})

	t.Run("a profile that is not known", func(t *testing.T) {
		for _, profile := range []Profile{"turbo", "pro ", "Lite"} {
			got, err := embedChoiceFor(profile, "")
			if got != (embedChoice{}) {
				t.Errorf("embedChoiceFor(%q) returned %+v, want none", profile, got)
			}
			assertError(t, err, CodeInvalidArgument, "")
		}
	})
}

func TestRecordedEmbedder(t *testing.T) {
	rows := []struct {
		version string
		want    embedChoice
	}{
		{embed.LocalVersion, embedChoice{Provider: "local"}},
		{"rembed:acme/x#v2", embedChoice{Provider: "rembed", Model: "acme/x"}},
		{"rembed:" + embed.DefaultRembedRef + "#v2", embedChoice{Provider: "rembed", Model: embed.DefaultRembedRef}},
	}
	for _, tt := range rows {
		t.Run(tt.version, func(t *testing.T) {
			got, err := recordedEmbedder(index.Header{EmbedderVersion: tt.version})
			if err != nil {
				t.Fatalf("recordedEmbedder(%q): %v", tt.version, err)
			}
			if got != tt.want {
				t.Errorf("recordedEmbedder(%q) = %+v, want %+v", tt.version, got, tt.want)
			}
			// The choice reads back to the very domain it came from.
			if back := embed.DomainVersion(got.Provider, got.Model); back != tt.version {
				t.Errorf("the choice %+v names the domain %q, want the recorded %q", got, back, tt.version)
			}
		})
	}

	t.Run("a domain this kbcli does not know", func(t *testing.T) {
		unreadable := []string{
			"",
			"rembed:acme/x#v3", // another neural domain
			"rembed:#v2",       // no model: nothing writes this
			"local-v2",
			"acme:v9", // a provider this kbcli does not have
		}
		for _, version := range unreadable {
			got, err := recordedEmbedder(index.Header{EmbedderVersion: version})
			if got != (embedChoice{}) {
				t.Errorf("recordedEmbedder(%q) returned %+v, want none", version, got)
			}
			errErr := assertError(t, err, CodeIndexIncompatible, "")
			if errErr.Cause == nil || !strings.Contains(errErr.Cause.Error(), version) {
				t.Errorf("the error of domain %q carries the cause %v, want one that names it", version, errErr.Cause)
			}
		}
	})
}

func TestIndexCallsOnOneKBDoNotInterleave(t *testing.T) {
	stubLoader(t, nil)
	ctx := context.Background()

	t.Run("the second call waits for the first", func(t *testing.T) {
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
		kb := KB{ID: kbID, Root: root}
		inside := make(chan struct{}, 1)
		release := make(chan struct{})
		var releaseOnce sync.Once
		defer releaseOnce.Do(func() { close(release) })

		first := make(chan error, 1)
		go func() {
			_, err := e.Index(ctx, kb, IndexOptions{SourceTag: "first"}, func(p Progress) {
				if p.Phase == PhaseIndexing && p.FilesDone == 1 {
					select {
					case inside <- struct{}{}:
					default:
					}
					<-release
				}
			})
			first <- err
		}()
		select {
		case <-inside:
		case <-time.After(5 * time.Second):
			t.Fatal("the first Index did not reach its first file in 5 seconds")
		}

		second := make(chan error, 1)
		go func() {
			_, err := e.Index(ctx, kb, IndexOptions{SourceTag: "second"}, nil)
			second <- err
		}()
		// The first call holds the knowledge base. A second build of two tiny
		// files takes a few milliseconds, so one that does not wait is done
		// long before this runs out.
		select {
		case err := <-second:
			t.Fatalf("the second Index returned %v while the first still held the knowledge base, want it to wait", err)
		case <-time.After(200 * time.Millisecond):
		}

		releaseOnce.Do(func() { close(release) })
		if err := <-first; err != nil {
			t.Errorf("the first Index: %v, want no error", err)
		}
		if err := <-second; err != nil {
			t.Errorf("the second Index: %v, want no error", err)
		}
		// They ran one after the other, so the file is the second build whole,
		// and the live index is the one the file describes.
		assertLiveIndex(t, e, kb, "second")
	})

	t.Run("two calls at once", func(t *testing.T) {
		e := mustOpen(t, Options{})
		root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
		kb := KB{ID: kbID, Root: root}
		tags := []string{"first", "second"}
		start := make(chan struct{})
		errs := make(chan error, len(tags))
		for _, tag := range tags {
			go func() {
				<-start
				_, err := e.Index(ctx, kb, IndexOptions{SourceTag: tag}, nil)
				errs <- err
			}()
		}
		close(start)
		for range tags {
			select {
			case err := <-errs:
				if err != nil {
					t.Errorf("an Index of the two returned %v, want no error: the second waits for the first", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("an Index of the two did not return in 5 seconds")
			}
		}
		h := peek(t, indexPath(root))
		if !slices.Contains(tags, h.SourceTag) {
			t.Errorf("the file records the source tag %q, want one of %v: a whole build, not a mix of the two", h.SourceTag, tags)
		}
		// Whichever build wrote the file is also the live index, and it is whole.
		assertLiveIndex(t, e, kb, h.SourceTag)
		sources, chunks := readIndex(t, indexPath(root))
		if len(sources) != 2 || len(chunks) != 2 {
			t.Errorf("the file holds %d sources and %d chunks, want 2 and 2", len(sources), len(chunks))
		}
	})
}

func TestUpdateMissingIndex(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})

	info, err := e.Update(context.Background(), KB{ID: kbID, Root: root}, "", "v1", nil)
	assertZeroInfo(t, info)
	got := assertError(t, err, CodeIndexNotFound, kbID)
	if got.Cause == nil {
		t.Errorf("the error has no cause; a person needs to know which file is missing (error: %v)", err)
	}
	if got := loader.count(); got != 0 {
		t.Errorf("the loader was called %d times, want 0: there is no recorded embedder to load", got)
	}
}

func TestUpdateAppliesChanges(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{
		"a.md":     oneSection,
		"b.md":     oneSection,
		"sub/c.md": oneSection,
	})
	kb := KB{ID: kbID, Root: root}
	ctx := context.Background()
	indexed(t, e, root, "v1")

	// The folder moves on: one file is edited, one is deleted and one is added.
	writeFile(t, filepath.Join(root, "b.md"), "# B\n\nbeta, edited\n")
	if err := os.Remove(filepath.Join(root, "sub", "c.md")); err != nil {
		t.Fatalf("remove sub/c.md: %v", err)
	}
	writeFile(t, filepath.Join(root, "d.md"), "# D\n\ndelta\n")
	var log progressLog

	before := time.Now()
	info, err := e.Update(ctx, kb, "", "v2", log.report)
	after := time.Now()
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if info.KB != kbID || info.Changed != 2 || info.Removed != 1 {
		t.Errorf("Update returned KB %q, Changed %d and Removed %d, want %q, 2 (b.md edited, d.md added) and 1 (sub/c.md)", info.KB, info.Changed, info.Removed, kbID)
	}
	if info.Files != 3 || info.Chunks != 3 {
		t.Errorf("Update returned Files %d and Chunks %d, want 3 and 3: what the index holds afterwards", info.Files, info.Chunks)
	}
	if info.SourceTag != "v2" || info.Signature != liteSignature {
		t.Errorf("Update returned SourceTag %q and signature %q, want %q and the signature the index was built with", info.SourceTag, info.Signature, "v2")
	}
	if info.BuiltAt.Before(before) || info.BuiltAt.After(after) {
		t.Errorf("Update returned BuiltAt %s, want the time of the write", info.BuiltAt.Format(time.RFC3339Nano))
	}
	if info.Forced != nil || info.StaleFields != nil {
		t.Errorf("Update returned Forced %+v and StaleFields %v, want none: an update takes no options", info.Forced, info.StaleFields)
	}

	path := indexPath(root)
	if got := peek(t, path).SourceTag; got != "v2" {
		t.Errorf("the file records the source tag %q, want %q", got, "v2")
	}
	sources, _ := readIndex(t, path)
	var names []string
	for name := range sources {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"a.md", "b.md", "d.md"}; !slices.Equal(names, want) {
		t.Errorf("the index holds the sources %v afterwards, want %v", names, want)
	}
	// One report before the model loads and one after the walk, one per file
	// the walk found, and one before the file is written. sub/c.md was deleted:
	// its chunk counts until the pass that drops deleted files, after the walk.
	want := []Progress{
		{Phase: PhaseLoadingModel},
		{Phase: PhaseScanning, FilesTotal: 3},
		{Phase: PhaseIndexing, FilesDone: 1, FilesTotal: 3, Chunks: 3, Current: "a.md"},
		{Phase: PhaseIndexing, FilesDone: 2, FilesTotal: 3, Chunks: 3, Current: "b.md"},
		{Phase: PhaseIndexing, FilesDone: 3, FilesTotal: 3, Chunks: 4, Current: "d.md"},
		{Phase: PhaseSaving, FilesDone: 3, FilesTotal: 3, Chunks: 3},
	}
	if got := log.reports; !reflect.DeepEqual(got, want) {
		t.Errorf("Update reported\n %+v\n want\n %+v", got, want)
	}

	t.Run("a second call with nothing changed writes nothing", func(t *testing.T) {
		// "No change, no write" (task 3.3): the cheap check stops before the
		// embedder, the lock and the file.
		settleFileTime()
		before := stampFile(t, indexPath(root))
		var log progressLog
		info, err := e.Update(ctx, kb, "", "v2", log.report)
		if err != nil {
			t.Fatalf("Update with nothing changed: %v", err)
		}
		if info.Changed != 0 || info.Removed != 0 {
			t.Errorf("Update returned Changed %d and Removed %d, want 0 and 0", info.Changed, info.Removed)
		}
		after := stampFile(t, indexPath(root))
		if len(log.phases()) != 0 || after != before {
			t.Errorf("Update with nothing changed reported %v and rewrote the file: before %+v, after %+v",
				log.phases(), before, after)
		}
	})
}

func TestUpdateStampsANewSourceTagWithNoFileChange(t *testing.T) {
	// A tag on its own is not something to apply: "no change, no write" says
	// the file stays as it was until a source actually changes (ruling P91).
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	settleFileTime()
	before := stampFile(t, indexPath(root))

	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	if err != nil {
		t.Fatalf("Update with a new tag: %v", err)
	}
	if info.Changed != 0 || info.Removed != 0 || info.SourceTag != "v2" {
		t.Errorf("Update returned Changed %d, Removed %d and SourceTag %q, want 0, 0 and %q: Changed and Removed count files", info.Changed, info.Removed, info.SourceTag, "v2")
	}
	if got := peek(t, indexPath(root)).SourceTag; got != "v1" {
		t.Errorf("the file records the source tag %q after Update, want %q: nothing was applied, so nothing was written", got, "v1")
	}
	after := stampFile(t, indexPath(root))
	if after != before {
		t.Errorf("Update with a new tag rewrote the file: before %+v, after %+v", before, after)
	}
	assertStatusTag(t, e, kb, "v1")
}

func TestUpdateTargetLimitsTheUpdate(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "sub/b.md": oneSection, "sub/c.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	ctx := context.Background()
	indexed(t, e, root, "v1")

	files := []string{"a.md", "sub/b.md", "sub/c.md"}
	rows := []struct {
		name   string
		target string
		want   []string // the sources re-indexed
	}{
		{"one file, relative", "a.md", []string{"a.md"}},
		{"one file in a sub-directory, relative", "sub/b.md", []string{"sub/b.md"}},
		// The host names the root by the path it was given, through the
		// system's symlink to the temporary directory.
		{"one file, absolute", filepath.Join(root, "a.md"), []string{"a.md"}},
		{"a sub-directory", "sub", []string{"sub/b.md", "sub/c.md"}},
	}
	// diskHash is the SHA-256 of a file's bytes.
	diskHash := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	for round, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			// Every file changes on disk before each update: an earlier row
			// has put the ones it re-indexed back in step with the index.
			for _, name := range files {
				writeFile(t, filepath.Join(root, filepath.FromSlash(name)), fmt.Sprintf("# Edited\n\n%s, round %d.\n", name, round))
			}
			before, _ := readIndex(t, indexPath(root))
			for _, name := range files {
				if before[name].SHA256 == diskHash(name) {
					t.Fatalf("%s is in step with the index before the update, so this row could not tell a skipped file from an unchanged one", name)
				}
			}

			info, err := e.Update(ctx, kb, tt.target, "v1", nil)
			if err != nil {
				t.Fatalf("Update(%q): %v", tt.target, err)
			}
			if info.Changed != len(tt.want) || info.Removed != 0 {
				t.Errorf("Update(%q) returned Changed %d and Removed %d, want %d and 0", tt.target, info.Changed, info.Removed, len(tt.want))
			}
			// A file the target names is in step with the disk afterwards. A
			// file outside the target keeps the hash the index recorded, old as
			// it is.
			after, _ := readIndex(t, indexPath(root))
			for _, name := range files {
				inStep := after[name].SHA256 == diskHash(name)
				if slices.Contains(tt.want, name) && !inStep {
					t.Errorf("Update(%q) left %s as it was, want it re-indexed", tt.target, name)
				}
				if !slices.Contains(tt.want, name) && (inStep || after[name].SHA256 != before[name].SHA256) {
					t.Errorf("Update(%q) re-indexed %s, which is outside the target", tt.target, name)
				}
			}
		})
	}
}

func TestUpdateChunksWithTheRecordedIngestOptions(t *testing.T) {
	// Ruling 3 and spec §7: an update chunks with the options the index was
	// built with, so one index is never mixed across two chunkings.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": longBody})
	kb := KB{ID: kbID, Root: root}
	// An overlap of its own, so that the default would be another chunking.
	recorded := IngestOptions{ChunkSize: 100, ChunkOverlap: Int(50), ChunkStrategy: "fixed"}
	_, err := e.Index(context.Background(), kb, IndexOptions{Ingest: &recorded, SourceTag: "v1"}, nil)
	if err != nil {
		t.Fatalf("Index with chunk_size 100: %v", err)
	}
	_, bySource := readIndex(t, indexPath(root))
	aBodies := chunkBodies(bySource["a.md"])
	if len(aBodies) < 5 {
		t.Fatalf("the fixture has %d chunks under chunk_size 100, so it cannot tell the recorded options from the defaults; want 5 or more", len(aBodies))
	}

	// A new file with the same text: chunk for chunk the same passages as the
	// first under the recorded options, and one chunk under the defaults.
	writeFile(t, filepath.Join(root, "b.md"), longBody)
	if _, err := e.Update(context.Background(), kb, "", "v2", nil); err != nil {
		t.Fatalf("Update: %v", err)
	}
	_, bySource = readIndex(t, indexPath(root))
	if got := chunkBodies(bySource["b.md"]); !slices.Equal(got, aBodies) {
		t.Errorf("b.md is chunked into %d chunks after the update, a.md into %d, and the passages differ: want the same passages, from the chunking the index was built with", len(got), len(aBodies))
	}
	if want := "chunk_size=100|chunk_overlap=50|section_size=1000|chunk_strategy=fixed|chunker=per-ext-v1|embedder=local|embed_model="; peek(t, indexPath(root)).BuildSignature != want {
		t.Errorf("the file carries the signature %s, want the one it was built with\n %s", peek(t, indexPath(root)).BuildSignature, want)
	}

	// A file that records a zero overlap is chunked with none: kbcli's own
	// index command writes one for a user who set chunk_overlap to 0, and an
	// update that read the 0 as the default would mix two chunkings. It is
	// written by hand here, so that the test goes by the file's record alone;
	// TestIndexKeepsAnExplicitZeroOverlap builds one through IndexOptions.
	t.Run("a recorded overlap of 0 is used as recorded", func(t *testing.T) {
		stubLoader(t, nil)
		e := mustOpen(t, Options{})
		root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": longText}))
		kb := KB{ID: kbID, Root: root}
		// A chunk size above the default overlap, so that reading the recorded
		// 0 as 200 would be another chunking; a splitter ignores an overlap
		// that is not below its size.
		recorded := ingest.DefaultOptions()
		recorded.ChunkSize, recorded.ChunkOverlap, recorded.ChunkStrategy = 4000, 0, "fixed"
		res, err := ingest.ChunkFile(root, filepath.Join(root, "a.md"), recorded)
		if err != nil {
			t.Fatalf("ChunkFile: %v", err)
		}
		aBodies := chunkBodies(res.Chunks)
		// The two chunkings cut the text into the same number of passages;
		// where they differ is the overlap in each passage after the first.
		// The passages must differ, or this test proves nothing.
		defaulted := recorded
		defaulted.ChunkOverlap = 200
		other, err := ingest.ChunkFile(root, filepath.Join(root, "a.md"), defaulted)
		if err != nil {
			t.Fatalf("ChunkFile with the default overlap: %v", err)
		}
		if len(aBodies) < 2 || slices.Equal(chunkBodies(other.Chunks), aBodies) {
			t.Fatalf("the fixture gives %d passages, alike with an overlap of 0 and of 200; want several that differ, or it cannot tell the recorded options from the defaults", len(aBodies))
		}

		store := index.New(newTrackedEmbedder().Embedder, root)
		if err := store.Add(res.Chunks); err != nil {
			t.Fatalf("Add: %v", err)
		}
		store.SetSource(res.State)
		store.SetBuildSignature("chunk_size=4000|chunk_overlap=0|section_size=1000|chunk_strategy=fixed|chunker=per-ext-v1|embedder=local|embed_model=")
		if err := store.Save(indexPath(root)); err != nil {
			t.Fatalf("Save: %v", err)
		}

		writeFile(t, filepath.Join(root, "b.md"), longText)
		if _, err := e.Update(context.Background(), kb, "", "v2", nil); err != nil {
			t.Fatalf("Update: %v", err)
		}
		_, bySource := readIndex(t, indexPath(root))
		if got := chunkBodies(bySource["b.md"]); !slices.Equal(got, aBodies) {
			t.Errorf("b.md is chunked into %d passages after the update that differ from a.md's %d, want the same passages: chunked with the recorded overlap of 0, not the default", len(got), len(aBodies))
		}
	})
}

// TestIndexKeepsAnExplicitZeroOverlap pins ruling 14 for the one ingest setting
// whose legal range includes 0: an Index with engine.Int(0) chunks with no
// overlap and records chunk_overlap=0, and a Status that passes the same option
// finds nothing stale; a nil one chunks with 200 and records that. Before the
// ruling a 0 read as the default, so a user who set chunk_overlap to 0 could
// not get an index built that way.
func TestIndexKeepsAnExplicitZeroOverlap(t *testing.T) {
	rows := []struct {
		name    string
		overlap *int
		builds  int    // the overlap the build chunks with
		want    string // what the signature records for it
	}{
		{"engine.Int(0) builds with no overlap", Int(0), 0, "chunk_overlap=0"},
		{"nil builds with the default overlap", nil, defaultChunkOverlap, "chunk_overlap=200"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			stubLoader(t, nil)
			e := mustOpen(t, Options{})
			// The fixed splitter, where the overlap alone decides the cut: the
			// per-extension chunkers cap a section by section_size.
			root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": longText}))
			kb := KB{ID: kbID, Root: root}
			opts := &IngestOptions{ChunkStrategy: "fixed", ChunkOverlap: row.overlap}
			info, err := e.Index(context.Background(), kb, IndexOptions{Ingest: opts, SourceTag: "v1"}, nil)
			if err != nil {
				t.Fatalf("Index with chunk_overlap %v: %v", row.overlap, err)
			}
			for _, where := range []struct{ name, signature string }{
				{"IndexInfo.Signature", info.Signature},
				{"the file's header", peek(t, indexPath(root)).BuildSignature},
			} {
				if !strings.Contains(where.signature, "|"+row.want+"|") {
					t.Errorf("%s is %s, want it to hold %s", where.name, where.signature, row.want)
				}
			}

			// The build chunked with that overlap and no other: its passages are
			// those the splitter cuts with it, and not those of the other one.
			// Everything else is the engine's ingest default, so that the
			// overlap alone differs between the two cuts.
			cut := ingest.DefaultOptions()
			cut.ChunkSize, cut.SectionSize, cut.ChunkStrategy, cut.ChunkOverlap = defaultChunkSize, defaultSectionSize, "fixed", row.builds
			res, err := ingest.ChunkFile(root, filepath.Join(root, "a.md"), cut)
			if err != nil {
				t.Fatalf("ChunkFile with an overlap of %d: %v", row.builds, err)
			}
			_, bySource := readIndex(t, indexPath(root))
			if got, want := chunkBodies(bySource["a.md"]), chunkBodies(res.Chunks); !slices.Equal(got, want) {
				t.Errorf("a.md was chunked into %d passages that differ from the %d cut with an overlap of %d", len(got), len(want), row.builds)
			}
			other := cut
			other.ChunkOverlap = defaultChunkOverlap - row.builds
			otherRes, err := ingest.ChunkFile(root, filepath.Join(root, "a.md"), other)
			if err != nil {
				t.Fatalf("ChunkFile with an overlap of %d: %v", other.ChunkOverlap, err)
			}
			if slices.Equal(chunkBodies(otherRes.Chunks), chunkBodies(res.Chunks)) {
				t.Fatalf("the fixture cuts alike with an overlap of %d and of %d, so it cannot tell the two apart", row.builds, other.ChunkOverlap)
			}

			// Status reads the same option as what the index was built with.
			st, err := e.Status(context.Background(), []KB{kb}, StatusRequest{Ingest: opts})
			if err != nil {
				t.Fatalf("Status with the same chunk_overlap: %v", err)
			}
			if st[0].State != KBReady || len(st[0].Index.StaleFields) != 0 {
				t.Errorf("Status with chunk_overlap %v reports %s with the stale fields %v, want ready with none", row.overlap, st[0].State, st[0].Index.StaleFields)
			}
			// And it reads the 0, it does not skip it: the other overlap is stale.
			otherOpts := &IngestOptions{ChunkStrategy: "fixed", ChunkOverlap: Int(other.ChunkOverlap)}
			st, err = e.Status(context.Background(), []KB{kb}, StatusRequest{Ingest: otherOpts})
			if err != nil {
				t.Fatalf("Status with chunk_overlap %d: %v", other.ChunkOverlap, err)
			}
			if st[0].State != KBStale || !slices.Equal(st[0].Index.StaleFields, []string{"chunk_overlap"}) {
				t.Errorf("Status with chunk_overlap %d reports %s with the stale fields %v, want stale with chunk_overlap alone", other.ChunkOverlap, st[0].State, st[0].Index.StaleFields)
			}
		})
	}
}

func TestUpdateUsesTheRecordedEmbedder(t *testing.T) {
	// Ruling 3: Update embeds with the embedder recorded in the file, whatever
	// the host's profile is. The recorded one here is a neural model: a fake
	// whose vectors are the local embedder's, negated.
	loader := stubNeuralLoader(t)
	ctx := context.Background()
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(ctx, kb, IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "acme/x", SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with the neural fake: %v", err)
	}
	writeFile(t, filepath.Join(root, "a.md"), "# Title\n\nEdited under the same heading.\n")
	loads := loader.count()

	// A host on lite, in a fresh engine: the hash embedder is what its profile
	// loads, and nothing remembers the neural model.
	e := mustOpen(t, Options{})
	if _, err := e.Index(ctx, KB{ID: "other", Root: docsDir(t, t.TempDir(), map[string]string{"o.md": oneSection})}, IndexOptions{}, nil); err != nil {
		t.Fatalf("Index under lite: %v", err)
	}
	rembedCalls := func(from, to int) []loadCall {
		var calls []loadCall
		for i := from; i < to; i++ {
			if call := loader.call(t, i); call.provider == embed.ProviderRembed {
				calls = append(calls, call)
			}
		}
		return calls
	}
	liteLoads := loader.count()

	info, err := e.Update(ctx, kb, "", "v2", nil)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if info.Changed != 1 || info.Removed != 0 {
		t.Errorf("Update returned Changed %d and Removed %d, want 1 and 0", info.Changed, info.Removed)
	}
	// The lite build loaded no neural model. The update asked the loader for
	// the recorded model, and for nothing else.
	if got := rembedCalls(loads, liteLoads); len(got) != 0 {
		t.Errorf("the lite build loaded the neural models %v, want none", got)
	}
	if got := loader.count() - liteLoads; got != 1 {
		t.Errorf("the loader was called %d times during the update, want 1", got)
	}
	if got := rembedCalls(liteLoads, loader.count()); len(got) != 1 || got[0].model != "acme/x" {
		t.Errorf("the update loaded the neural models %v, want one call for acme/x: the model the file records", got)
	}

	path := indexPath(root)
	if got, want := peek(t, path).EmbedderVersion, "rembed:acme/x#v2"; got != want {
		t.Errorf("the file records the domain %q after the update, want the recorded %q", got, want)
	}
	// Every chunk was embedded by the neural fake: the edited one afresh, the
	// other one as it was.
	_, bySource := readIndex(t, path)
	for name, chunks := range bySource {
		for _, c := range chunks {
			if got := embeddedBy(t, c.Vector, c.Text); got != neuralFake {
				t.Errorf("%s holds a chunk embedded by the %s embedder, want the neural fake the file records", name, got)
			}
		}
	}
}

func TestUpdateUnsearchableFileIsIncompatible(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	setWidth(t, indexPath(root), 256)
	before := stampFile(t, indexPath(root))
	loads := loader.count()

	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	assertZeroInfo(t, info)
	got := assertError(t, err, CodeIndexIncompatible, kbID)
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "256") {
		t.Errorf("the error carries the cause %v, want one that names the width the file stores", got.Cause)
	}
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times in all, want %d: the width is read from the header, before any model is loaded", got, loads)
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Errorf("Update rewrote a file it cannot search")
	}
}

func TestUpdateMissingRecordedModelIsUnavailable(t *testing.T) {
	gone := false
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.provider == embed.ProviderRembed && gone {
			return nil, fmt.Errorf("%w: %s is not in the model cache", embed.ErrModelMissing, call.model)
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	ctx := context.Background()
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(ctx, kb, IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "org/gone", SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with a model that is there: %v", err)
	}
	writeFile(t, filepath.Join(root, "a.md"), "# Title\n\nEdited.\n")

	// The model is gone. The load follows the engine's AllowDownload, as every
	// load does: this engine allows a download, and the loader is told so. It
	// is the loader that answers the model is missing.
	gone = true
	e := mustOpen(t, Options{AllowDownload: true})
	loads := loader.count()
	before := stampFile(t, indexPath(root))
	info, err := e.Update(ctx, kb, "", "v2", nil)
	assertZeroInfo(t, info)
	assertError(t, err, CodeModelUnavailable, kbID)
	if !errors.Is(err, embed.ErrModelMissing) {
		t.Errorf("errors.Is(error, embed.ErrModelMissing) = false, want true: the loader's reason is kept (error: %v)", err)
	}
	if call := loader.call(t, loads); call.provider != embed.ProviderRembed || call.model != "org/gone" || !call.opts.AllowDownload {
		t.Errorf("the loader was asked for %+v, want rembed org/gone with AllowDownload true: the engine's own option, as for every load", call)
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Errorf("Update without its recorded model rewrote the index file")
	}
}

func TestUpdateTargetOutsideRoot(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	base := t.TempDir()
	root := docsDir(t, mkdir(t, filepath.Join(base, "docs")), map[string]string{"a.md": oneSection})
	writeFile(t, filepath.Join(base, "b.md"), oneSection)
	kb := KB{ID: kbID, Root: root}
	ctx := context.Background()
	indexed(t, e, root, "v1")
	before := stampFile(t, indexPath(root))

	for _, tt := range []struct {
		name   string
		target string
	}{
		{"a relative path that climbs out", "../b.md"},
		{"an absolute path outside", filepath.Join(base, "b.md")},
		{"the parent", ".."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info, err := e.Update(ctx, kb, tt.target, "v2", nil)
			assertZeroInfo(t, info)
			got := assertError(t, err, CodeInvalidArgument, kbID)
			if got.Cause == nil {
				t.Errorf("the error has no cause; a person needs to know which path is outside (error: %v)", err)
			}
		})
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Errorf("Update with a target outside the root changed the index file")
	}
}

func TestUpdateTargetMissing(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	before := stampFile(t, indexPath(root))

	for _, target := range []string{"nope.md", "sub", "a.md/x.md"} {
		info, err := e.Update(context.Background(), kb, target, "v2", nil)
		assertZeroInfo(t, info)
		got := assertError(t, err, CodeInvalidArgument, kbID)
		if got.Cause == nil {
			t.Errorf("Update(%q): the error has no cause, want the stat error of the target (error: %v)", target, err)
		}
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Errorf("Update with a target that does not exist changed the index file")
	}
}

func TestUpdateWithTheIndexFileAsTarget(t *testing.T) {
	// The index file lies in the folder, so a host may name it as the target.
	// It is never a source: nothing is applied for it and nothing of it is
	// stored. A source stored under an empty path, as chunking the file gave,
	// would never leave the index again: no walk lists the file, so no later
	// update drops it.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	path := indexPath(root)
	before, beforeChunks := readIndex(t, path)
	real := realPath(t, root)
	rows := []struct {
		name   string
		target string
	}{
		{"the file's name, relative", index.DefaultFileName},
		{"the file, absolute", filepath.Join(real, index.DefaultFileName)},
	}
	if root != real {
		// On macOS the temporary directory is reached through a symbolic link,
		// so the same file has a second absolute name, one that is not inside
		// the root by its letters.
		rows = append(rows, struct{ name, target string }{"the file, absolute through a symlinked root", path})
	}
	for round, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			tag := fmt.Sprintf("v%d", round+2)
			var log progressLog
			info, err := e.Update(context.Background(), kb, tt.target, tag, log.report)
			if err != nil {
				t.Fatalf("Update(%q): %v, want no error: there is nothing to apply for the index file", tt.target, err)
			}
			if info.Changed != 0 || info.Removed != 0 || info.SourceTag != tag {
				t.Errorf("Update(%q) returned Changed %d, Removed %d and SourceTag %q, want 0, 0 and %q", tt.target, info.Changed, info.Removed, info.SourceTag, tag)
			}
			if info.Files != len(before) {
				t.Errorf("Update(%q) returned Files %d, want %d: the index file is no file of the index", tt.target, info.Files, len(before))
			}
			// Naming the index file applies nothing, so the cheap check stops
			// the call before the embedder, the lock and the file.
			if got := log.phases(); len(got) != 0 {
				t.Errorf("Update(%q) reported the phases %v, want none", tt.target, got)
			}

			// The sources and the chunks are what they were, and none of them
			// has an empty path. The tag is only returned, not written.
			if got := peek(t, path).SourceTag; got != "v1" {
				t.Errorf("the file records the source tag %q after Update(%q), want %q: nothing was applied", got, tt.target, "v1")
			}
			after, afterChunks := readIndex(t, path)
			var names []string
			for name := range after {
				names = append(names, name)
			}
			slices.Sort(names)
			if _, stored := after[""]; stored {
				t.Errorf("Update(%q) stored a source with an empty path; the sources are %q", tt.target, names)
			}
			if !reflect.DeepEqual(after, before) {
				t.Errorf("Update(%q) changed the sources the index holds; they are %q, want the %d of before, with the same hashes", tt.target, names, len(before))
			}
			for name, chunks := range beforeChunks {
				if got := chunkIDs(afterChunks[name]); !slices.Equal(got, chunkIDs(chunks)) {
					t.Errorf("Update(%q) changed the chunks of %s to %v, want the %d of before", tt.target, name, got, len(chunks))
				}
			}
		})
	}

	// With the tag the file already carries, the call has nothing to write. The
	// file is rewritten, as an Update always is until task 3.3, but the bytes
	// stay as they were.
	tag := peek(t, path).SourceTag
	stamp := stampFile(t, path)
	if _, err := e.Update(context.Background(), kb, index.DefaultFileName, tag, nil); err != nil {
		t.Fatalf("Update of the index file with the tag it carries: %v, want no error", err)
	}
	if after := stampFile(t, path); after.sum != stamp.sum || after.size != stamp.size {
		t.Errorf("Update of the index file with nothing to apply wrote other bytes (size %d, sum %s), want the bytes as they were (size %d, sum %s)",
			after.size, after.sum, stamp.size, stamp.sum)
	}
}

func TestUpdateWithANestedIndexFileAsTarget(t *testing.T) {
	// A knowledge base nested in the folder keeps its own index file there,
	// say sub/.kbvec. It is not this knowledge base's index file, and the walk
	// never lists a file of that name, but a host can name it as the target.
	// Chunking answers for such a file with no state, so no source may be
	// stored for it: one under an empty path would never be dropped again.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := docsDir(t, t.TempDir(), map[string]string{
		"a.md":       oneSection,
		"sub/b.md":   oneSection,
		"sub/.kbvec": "the index of a knowledge base nested in the folder\n",
	})
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	before, _ := readIndex(t, indexPath(root))

	info, err := e.Update(context.Background(), kb, filepath.Join("sub", index.DefaultFileName), "v2", nil)
	if err != nil {
		t.Fatalf("Update of a nested index file: %v, want no error: there is nothing to apply for it", err)
	}
	if info.Changed != 0 || info.Files != len(before) {
		t.Errorf("Update of a nested index file returned Changed %d and Files %d, want 0 and %d: nothing was re-indexed and nothing was added", info.Changed, info.Files, len(before))
	}
	after, _ := readIndex(t, indexPath(root))
	if _, stored := after[""]; stored {
		t.Errorf("Update of a nested index file stored a source with an empty path, want none")
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("Update of a nested index file changed the sources the index holds, want the %d of before", len(before))
	}
}

func TestUpdateCanceledWritesNothing(t *testing.T) {
	// a.md is the first file the walk lists. By the report of its indexing the
	// update has applied the change; by the report of saving it has applied
	// everything and is about to write. A cancel from either report must stop
	// the write.
	rows := []struct {
		name   string
		cancel func(p Progress) bool // whether this report is the one to cancel in
	}{
		{"while the first file is indexed", func(p Progress) bool { return p.Phase == PhaseIndexing }},
		{"while the index is saved", func(p Progress) bool { return p.Phase == PhaseSaving }},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			stubLoader(t, nil)
			e := mustOpen(t, Options{})
			root := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection})
			kb := KB{ID: kbID, Root: root}
			indexed(t, e, root, "v1")
			writeFile(t, filepath.Join(root, "a.md"), "# Title\n\nEdited.\n")
			before := stampFile(t, indexPath(root))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			info, err := e.Update(ctx, kb, "", "v2", func(p Progress) {
				if tt.cancel(p) {
					cancel()
				}
			})
			assertZeroInfo(t, info)
			assertError(t, err, CodeCanceled, kbID)
			if !errors.Is(err, ErrCanceled) {
				t.Errorf("errors.Is(error, ErrCanceled) = false, want true (error: %v)", err)
			}
			if after := stampFile(t, indexPath(root)); after != before {
				t.Errorf("a cancelled Update rewrote the index file")
			}
			// The engine's live index was not edited either: the change is still to
			// be applied, once.
			if st := statusOf(t, e, kb, StatusRequest{}); st.State != KBReady || !slices.Equal(st.Changed, []string{"a.md"}) {
				t.Errorf("Status after a cancelled Update reports %s with Changed %v, want ready with [a.md]: the change is still pending", st.State, st.Changed)
			}
			cancel()
			info, err = e.Update(context.Background(), kb, "", "v2", nil)
			if err != nil || info.Changed != 1 {
				t.Errorf("Update after a cancelled one returned Changed %d and %v, want 1 and no error", info.Changed, err)
			}
		})
	}
}

func TestUpdateSkipsAFileThatVanishesDuringTheUpdate(t *testing.T) {
	// A live folder changes under an update. A file that is on the walk and is
	// gone by the time it is read has nothing to apply, so it is skipped, as a
	// file no longer on disk: the pass over the recorded files drops what the
	// index holds of it (ruling P68).
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection, "c.md": oneSection}))
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	// Something to apply beside the files that vanish.
	writeFile(t, filepath.Join(root, "a.md"), "# Title\n\nEdited.\n")
	// b.md is touched so the cheap check hashes it and the seam can make it
	// vanish. The untouched files are only stat'ed. A new file, which the
	// index does not hold, is neither indexed nor counted as removed once it
	// is gone.
	touchFile(t, filepath.Join(root, "b.md"))
	writeFile(t, filepath.Join(root, "d.md"), oneSection)
	vanish := map[string]bool{filepath.Join(root, "b.md"): true, filepath.Join(root, "d.md"): true}
	stubFileState(t, func(root, p string) (index.FileState, error) {
		if vanish[p] {
			if err := os.Remove(p); err != nil {
				return index.FileState{}, err
			}
		}
		return ingest.FileStateFor(root, p)
	})
	var log progressLog

	info, err := e.Update(context.Background(), kb, "", "v2", log.report)
	if err != nil {
		t.Fatalf("Update over files that vanish between the walk and their read: %v, want no error: there is nothing to apply for them", err)
	}
	if info.Changed != 1 || info.Removed != 1 {
		t.Errorf("Update returned Changed %d and Removed %d, want 1 (a.md) and 1 (b.md): d.md was never indexed", info.Changed, info.Removed)
	}
	// Every file of the walk is still reported, so FilesDone reaches FilesTotal
	// for a host that follows the pass.
	if want := []string{PhaseLoadingModel, PhaseScanning, PhaseIndexing, PhaseIndexing, PhaseIndexing, PhaseIndexing, PhaseSaving}; !slices.Equal(log.phases(), want) {
		t.Errorf("Update reported the phases %v, want %v: one indexing report per file of the walk", log.phases(), want)
	}
	if last := log.reports[len(log.reports)-2]; last.FilesDone != 4 || last.FilesTotal != 4 {
		t.Errorf("the last indexing report says %d of %d files, want 4 of 4", last.FilesDone, last.FilesTotal)
	}
	// The index holds a.md as edited and c.md, and nothing of b.md.
	sources, _ := readIndex(t, indexPath(root))
	var names []string
	for name := range sources {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"a.md", "c.md"}; !slices.Equal(names, want) {
		t.Errorf("the index holds the sources %v afterwards, want %v", names, want)
	}
	if info.Files != 2 || info.Chunks != 2 {
		t.Errorf("Update returned Files %d and Chunks %d, want 2 and 2: what the index holds afterwards", info.Files, info.Chunks)
	}
	// What is left is in step with the folder.
	if st := statusOf(t, e, kb, StatusRequest{}); st.State != KBReady || st.Changed != nil || st.Removed != nil {
		t.Errorf("Status after the Update reports %s with Changed %v and Removed %v, want ready with none", st.State, st.Changed, st.Removed)
	}
}

func TestUpdateWithAFileItCannotReadFails(t *testing.T) {
	// Only a file that is gone is skipped. Any other error on one file fails
	// the call with INDEX_FAILED, as it always did, and nothing is written.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection, "b.md": oneSection, "c.md": oneSection}))
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")
	// A change applied by the time the unreadable file is reached: c.md is
	// the last file of the walk.
	writeFile(t, filepath.Join(root, "a.md"), "# Title\n\nEdited.\n")
	before := stampFile(t, indexPath(root))
	unreadable := filepath.Join(root, "c.md")
	// The cheap check only reads a file whose size or time moved. Touch c.md
	// so the seam is reached for it.
	touchFile(t, unreadable)
	restore := stubFileState(t, func(root, p string) (index.FileState, error) {
		if p == unreadable {
			return index.FileState{}, &fs.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
		}
		return ingest.FileStateFor(root, p)
	})

	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	assertZeroInfo(t, info)
	got := assertError(t, err, CodeIndexFailed, kbID)
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "c.md") {
		t.Errorf("the error carries the cause %v, want one that names the file that could not be read", got.Cause)
	}
	if after := stampFile(t, indexPath(root)); after != before {
		t.Errorf("an Update that failed on a file it could not read changed the index file, want it as it was")
	}
	// The change is still to be applied. The folder is readable again for the
	// check: it is the update that must be judged on the unreadable file.
	restore()
	if st := statusOf(t, e, kb, StatusRequest{}); st.State != KBReady || !slices.Equal(st.Changed, []string{"a.md"}) {
		t.Errorf("Status after the failed Update reports %s with Changed %v, want ready with [a.md]", st.State, st.Changed)
	}
}

// stubNeuralLoader stands in for loadEmbedder with the local embedder for the
// local provider and, for rembed, a testEmbedder whose domain version is the
// one the real loader's model of that ref would report.
func stubNeuralLoader(t *testing.T) *fakeLoader {
	t.Helper()
	return stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		switch call.provider {
		case embed.ProviderLocal:
			return newTrackedEmbedder(), nil
		case embed.ProviderRembed:
			return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
		}
		return nil, fmt.Errorf("%w: unknown provider %q", embed.ErrModelUnsupported, call.provider)
	})
}

// stubFileState stands in for fileStateFor with read for the test, and puts
// the real call back when the test ends. A test uses it to do to a file, after
// the walk has listed it, what a live folder may do: remove it, or make it
// unreadable. It then calls ingest.FileStateFor itself for the answer the
// engine would have had. The returned function puts the real call back sooner,
// for a check the test wants made without the stand-in.
func stubFileState(t *testing.T, read func(root, p string) (index.FileState, error)) (restore func()) {
	t.Helper()
	fileStateFor = read
	restore = func() { fileStateFor = ingest.FileStateFor }
	t.Cleanup(restore)
	return restore
}

// indexed builds root with the default options and sourceTag tag, and fails
// the test when that does not work.
func indexed(t *testing.T, e *Engine, root, tag string) IndexInfo {
	t.Helper()
	info, err := e.Index(context.Background(), KB{ID: kbID, Root: root}, IndexOptions{SourceTag: tag}, nil)
	if err != nil {
		t.Fatalf("Index(%s): %v", root, err)
	}
	return info
}

// indexPath is where a knowledge base rooted at root keeps its index unless
// the host names another place.
func indexPath(root string) string {
	return filepath.Join(root, index.DefaultFileName)
}

// docsDir writes each text to its name under dir, making the directories a
// name needs, and returns dir.
func docsDir(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the directory of %s: %v", path, err)
		}
		writeFile(t, path, text)
	}
	return dir
}

// peek reads the header of a vector file, and fails the test when it cannot.
func peek(t *testing.T, path string) index.Header {
	t.Helper()
	h, err := index.PeekHeader(path)
	if err != nil {
		t.Fatalf("PeekHeader(%s): %v", path, err)
	}
	return h
}

// readIndex reads the sources and the chunks of a vector file, each by source
// path.
func readIndex(t *testing.T, path string) (map[string]index.FileState, map[string][]index.Chunk) {
	t.Helper()
	_, chunks, sources, err := index.ReadPayload(path)
	if err != nil {
		t.Fatalf("ReadPayload(%s): %v", path, err)
	}
	bySource := make(map[string][]index.Chunk, len(sources))
	for _, c := range chunks {
		bySource[c.Source] = append(bySource[c.Source], c)
	}
	states := make(map[string]index.FileState, len(sources))
	for _, s := range sources {
		states[s.Path] = s
	}
	return states, bySource
}

// chunkIDs returns the IDs of chunks in stored order.
func chunkIDs(chunks []index.Chunk) []string {
	ids := make([]string, len(chunks))
	for i, c := range chunks {
		ids[i] = c.ID
	}
	return ids
}

// chunkBodies returns the bodies of chunks in stored order: where a chunking
// cut the text. Two chunkings of one text that differ only in their overlap
// give the same number of chunks and different bodies.
func chunkBodies(chunks []index.Chunk) []string {
	bodies := make([]string, len(chunks))
	for i, c := range chunks {
		bodies[i] = c.Body
	}
	return bodies
}

// fileStamp is what tells a file's content and its modification time apart
// from an earlier reading.
type fileStamp struct {
	sum   string
	size  int64
	mtime time.Time
}

// stampFile reads the stamp of path.
func stampFile(t *testing.T, path string) fileStamp {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return fileStamp{sum: hex.EncodeToString(sum[:]), size: info.Size(), mtime: info.ModTime()}
}

// stampTree names every entry under root, slash-separated and relative to it,
// with a file's stamp: what a call that writes nothing must leave as it was.
func stampTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			out[name+"/"] = "dir"
		// A symbolic link is named, never read: it may point at a directory.
		case d.Type()&fs.ModeSymlink != 0:
			out[name] = "symlink"
		default:
			s := stampFile(t, p)
			out[name] = fmt.Sprintf("%s@%d", s.sum, s.mtime.UnixNano())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

// settleFileTime waits long enough for a file written after it to carry a
// later modification time than one written before it. File times come from a
// coarse clock that ticks every few milliseconds, so two writes a moment
// apart can share one.
func settleFileTime() {
	time.Sleep(20 * time.Millisecond)
}

// setWidth rewrites the vector width in the header of a vector file, so it
// reads as a file a kbcli of another width built.
func setWidth(t *testing.T, path string, width uint32) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(data) < 14 || string(data[:6]) != index.FileMagic {
		t.Fatalf("%s is too short to hold a header, or is no vector file", path)
	}
	// The header opens with the 6-byte magic, then the file version and the
	// width, each a little-endian uint32. The width is the second of the two,
	// at [10:14] (internal/index/format.go).
	binary.LittleEndian.PutUint32(data[10:14], width)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// progressLog records what a call reports, in order. It is read on the
// caller's goroutine only: the contract says progress is never called from
// another goroutine, and the race detector fails a test where it is.
type progressLog struct {
	reports []Progress
}

func (l *progressLog) report(p Progress) {
	l.reports = append(l.reports, p)
}

// phases lists the phases reported, in order and with repeats.
func (l *progressLog) phases() []string {
	out := make([]string, len(l.reports))
	for i, p := range l.reports {
		out[i] = p.Phase
	}
	return out
}

// testEmbedder stands in for a neural model. It hashes like the local embedder
// but reports the given domain version and negates every vector, so a file
// built with it names that domain in its header, and a chunk it embedded can
// be told from one the local embedder embedded.
type testEmbedder struct {
	*trackedEmbedder
	version string
}

func newTestEmbedder(version string) *testEmbedder {
	return &testEmbedder{trackedEmbedder: newTrackedEmbedder(), version: version}
}

func (e *testEmbedder) Version() string { return e.version }

func (e *testEmbedder) Embed(text string) ([]float32, error) {
	v, err := e.trackedEmbedder.Embed(text)
	return flip(v), err
}

func (e *testEmbedder) EmbedBatch(texts []string) ([][]float32, error) {
	vectors, err := e.trackedEmbedder.EmbedBatch(texts)
	if err != nil {
		return nil, err
	}
	for i := range vectors {
		vectors[i] = flip(vectors[i])
	}
	return vectors, nil
}

// flip negates every element of v.
func flip(v []float32) []float32 {
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = -x
	}
	return out
}

// The embedders a vector in a file may have come from, as embeddedBy names them.
const (
	localEmbedder = "local hash"
	neuralFake    = "neural fake"
)

// embeddedBy says which embedder produced vector for text: the local hash
// embedder, or the neural fake that negates it. The local embedder is
// deterministic, so the vector it gives text now is the one it gave then.
func embeddedBy(t *testing.T, vector []float32, text string) string {
	t.Helper()
	want, err := newTrackedEmbedder().Embedder.Embed(text)
	if err != nil {
		t.Fatalf("embed with the local embedder: %v", err)
	}
	var dot float64
	for i := range vector {
		dot += float64(vector[i]) * float64(want[i])
	}
	switch {
	case dot > 0.99:
		return localEmbedder
	case dot < -0.99:
		return neuralFake
	}
	t.Fatalf("the vector agrees with neither embedder (product %g with the local one)", dot)
	return ""
}

// assertZeroInfo fails unless info is the zero IndexInfo, which a failed call
// returns along with its error.
func assertZeroInfo(t *testing.T, info IndexInfo) {
	t.Helper()
	if !reflect.DeepEqual(info, IndexInfo{}) {
		t.Errorf("the call returned %+v with its error, want the zero IndexInfo", info)
	}
}

// assertStatusTag fails unless Status reports tag as the source tag of kb.
func assertStatusTag(t *testing.T, e *Engine, kb KB, tag string) {
	t.Helper()
	if got := statusOf(t, e, kb, StatusRequest{}).Index.SourceTag; got != tag {
		t.Errorf("Status reports the source tag %q, want %q", got, tag)
	}
}

// statusOf returns the one status Status reports for kb, and fails the test
// when it does not.
func statusOf(t *testing.T, e *Engine, kb KB, req StatusRequest) KBStatus {
	t.Helper()
	got, err := e.Status(context.Background(), []KB{kb}, req)
	if err != nil {
		t.Fatalf("Status(%+v, %+v): %v", kb, req, err)
	}
	if len(got) != 1 {
		t.Fatalf("Status of one knowledge base returned %d statuses, want 1", len(got))
	}
	return got[0]
}

// assertLiveIndex fails unless the engine's live index of kb is the file on
// disk: a whole file with the tag, and a live index of the same size and tag.
func assertLiveIndex(t *testing.T, e *Engine, kb KB, tag string) {
	t.Helper()
	res, err := e.resolveKB(kb)
	if err != nil {
		t.Fatalf("resolveKB(%+v): %v", kb, err)
	}
	h := peek(t, res.IndexPath)
	if h.SourceTag != tag {
		t.Errorf("the file records the source tag %q, want %q", h.SourceTag, tag)
	}
	sources, chunks := readIndex(t, res.IndexPath)
	if len(sources) != 2 || len(chunks) != 2 {
		t.Errorf("the file holds %d sources and %d chunks, want 2 and 2: a whole build of the folder", len(sources), len(chunks))
	}
	live := e.kbs.live(e.kbs.get(res))
	if live == nil {
		t.Fatal("the knowledge base has no live index, want the build that wrote the file")
	}
	if got := live.SourceTag(); got != tag {
		t.Errorf("the live index records the source tag %q, want %q: the tag of the file it was saved from", got, tag)
	}
	if live.Len() != len(chunks) || len(live.Sources()) != len(sources) {
		t.Errorf("the live index holds %d chunks of %d files, the file %d and %d, want the same", live.Len(), len(live.Sources()), len(chunks), len(sources))
	}
}
