package index

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// v041DefaultSignature is the build signature v0.4.1 wrote into every index
// built with config.Default(). It was captured from v0.4.1's own code before
// this package could compute a signature (ruling P48), and v2.kbvec carries
// it: that file is what a user's index looks like on the day they upgrade.
// The signature did not change since, so v3.kbvec carries it too.
const v041DefaultSignature = "chunk_size=4000|chunk_overlap=200|section_size=1000|chunk_strategy=auto|chunker=per-ext-v1|embedder=local|embed_model="

// fixture returns the path of a vector file under testdata. v1.kbvec and
// v2.kbvec were written by v0.4.1's writer (ruling P47), the first by
// writeVectorFile behind a legacy header, the second by Store.Save. v3.kbvec
// was written by the version-3 writer of the release that introduced the tag
// (ruling P51). All three hold two chunks from two sources, 384 wide, embedder
// version "local-v1", root "/kb". Each chunk's vector holds exactly one
// non-zero element: chunk i carries the value i+1 at index i.
func fixture(name string) string {
	return filepath.Join("testdata", name)
}

// fixtureHeader is the header the fixtures share, for the given version,
// build signature and source tag.
func fixtureHeader(version uint32, sig, tag string) Header {
	return Header{
		Version:         version,
		Dim:             embed.Dim,
		EmbedderVersion: "local-v1",
		Root:            "/kb",
		BuildSignature:  sig,
		SourceTag:       tag,
	}
}

func TestV3RoundTrip(t *testing.T) {
	const (
		root = "/tagged/root"
		sig  = "chunk_size=600|chunk_overlap=0|embedder=local|embed_model="
	)
	// A tag is whatever the host fingerprints a folder with. The tagged case
	// uses one whose byte length differs from its rune count, because the
	// length prefix counts bytes.
	for _, tc := range []struct {
		name string
		tag  string
	}{
		{name: "tagged", tag: "指纹-7f3a"},
		{name: "untagged", tag: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "index.kbvec")
			s := New(newFakeEmbedder(3, "test-v1", nil), root)
			if err := s.Add([]Chunk{
				{ID: "a", Text: "alpha", Body: "A", Source: "a.md"},
				{ID: "b", Text: "beta", Body: "B", Source: "b.md"},
			}); err != nil {
				t.Fatal(err)
			}
			s.SetSource(FileState{Path: "a.md", Size: 1})
			s.SetBuildSignature(sig)
			s.SetSourceTag(tc.tag)
			if err := s.Save(path); err != nil {
				t.Fatal(err)
			}

			want := Header{
				Version:         3,
				Dim:             3,
				EmbedderVersion: "test-v1",
				Root:            root,
				BuildSignature:  sig,
				SourceTag:       tc.tag,
			}
			// Save must write version 3 in the documented field order.
			assertHeaderLayout(t, path, want, 2)

			h, err := PeekHeader(path)
			if err != nil {
				t.Fatal(err)
			}
			if h != want {
				t.Errorf("PeekHeader: want %+v, got %+v", want, h)
			}

			loaded, err := Load(path, newFakeEmbedder(3, "test-v1", nil))
			if err != nil {
				t.Fatal(err)
			}
			if got := loaded.SourceTag(); got != tc.tag {
				t.Errorf("SourceTag after Load: want %q, got %q", tc.tag, got)
			}
			if got := loaded.BuildSignature(); got != sig {
				t.Errorf("BuildSignature after Load: want %q, got %q", sig, got)
			}
			if loaded.Len() != 2 {
				t.Errorf("Len after Load: want 2, got %d", loaded.Len())
			}
		})
	}
}

// assertHeaderLayout decodes the raw bytes of path in the documented order,
// without readHeader: magic, version, dim, then the length-prefixed embedder
// version, root, build signature and source tag, then one gob record holding
// wantChunks chunks.
func assertHeaderLayout(t *testing.T, path string, want Header, wantChunks int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte(FileMagic)) {
		t.Fatalf("file does not start with the magic bytes %q: %x", FileMagic, data[:min(len(data), len(FileMagic))])
	}
	rest := data[len(FileMagic):]
	u32 := func() uint32 {
		if len(rest) < 4 {
			t.Fatalf("header ends %d bytes into the file: the documented fields are not all there", len(data)-len(rest))
		}
		v := binary.LittleEndian.Uint32(rest[:4])
		rest = rest[4:]
		return v
	}
	lp := func() string {
		n := u32()
		if uint64(n) > uint64(len(rest)) {
			t.Fatalf("a header string claims %d bytes but only %d remain: the fields are not in the documented order", n, len(rest))
		}
		s := string(rest[:n])
		rest = rest[n:]
		return s
	}
	got := Header{Version: u32(), Dim: u32(), EmbedderVersion: lp(), Root: lp(), BuildSignature: lp(), SourceTag: lp()}
	if got != want {
		t.Fatalf("header bytes: want %+v, got %+v", want, got)
	}
	var p diskPayload
	if err := gob.NewDecoder(bytes.NewReader(rest)).Decode(&p); err != nil {
		t.Fatalf("bytes after the source tag are not the gob payload: %v", err)
	}
	if len(p.Chunks) != wantChunks {
		t.Fatalf("payload holds %d chunks, want %d", len(p.Chunks), wantChunks)
	}
}

func TestV1AndV2FilesLoad(t *testing.T) {
	for _, tc := range []struct {
		file string
		want Header
	}{
		{file: "v1.kbvec", want: fixtureHeader(1, "", "")},
		{file: "v2.kbvec", want: fixtureHeader(2, v041DefaultSignature, "")},
	} {
		t.Run(tc.file, func(t *testing.T) {
			assertFixtureLoads(t, tc.file, tc.want)
		})
	}
}

// TestV3FixtureLoads: v3.kbvec was written by the version-3 writer, and every
// later version must keep reading it as tagged (ruling P51). Whether a file
// has a source tag is a property of its version, not of whatever FileVersion
// is by then, and no file written by the current writer can show that.
func TestV3FixtureLoads(t *testing.T) {
	assertFixtureLoads(t, "v3.kbvec", fixtureHeader(3, v041DefaultSignature, "tag-v3"))
}

// assertFixtureLoads checks that testdata/<name> is still the file its writer
// produced, and that every way of reading it agrees with want: PeekHeader
// returns want, and Load returns it with the 384-wide fake embedder, two
// chunks and two sources, vectors intact.
func assertFixtureLoads(t *testing.T, name string, want Header) {
	t.Helper()
	path := fixture(name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A fixture regenerated by a newer writer would only prove that this code
	// reads its own output, so its version bytes are checked first.
	if got := binary.LittleEndian.Uint32(data[6:10]); got != want.Version {
		t.Fatalf("%s: version bytes = %d, want %d; the fixture is not the file its writer produced", path, got, want.Version)
	}

	h, err := PeekHeader(path)
	if err != nil {
		t.Fatal(err)
	}
	if h != want {
		t.Errorf("PeekHeader: want %+v, got %+v", want, h)
	}

	loaded, err := Load(path, newFakeEmbedder(embed.Dim, "local-v1", nil))
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	if got := loaded.SourceTag(); got != want.SourceTag {
		t.Errorf("SourceTag: want %q, got %q", want.SourceTag, got)
	}
	if got := loaded.BuildSignature(); got != want.BuildSignature {
		t.Errorf("BuildSignature: want %q, got %q", want.BuildSignature, got)
	}
	if loaded.Len() != 2 || len(loaded.Sources()) != 2 {
		t.Errorf("want 2 chunks and 2 sources, got %d and %d", loaded.Len(), len(loaded.Sources()))
	}
	// readHeader must stop exactly where the file's payload starts. Had it
	// read a field the file does not hold, or skipped one it does, the payload
	// would be garbage.
	assertFixtureVectors(t, loaded.Chunks())
}

// assertFixtureVectors checks that the two fixture chunks came back whole:
// 384 wide, and element for element what their writer stored (chunk i holds
// i+1 at index i and zero everywhere else).
func assertFixtureVectors(t *testing.T, chunks []Chunk) {
	t.Helper()
	if len(chunks) != 2 {
		t.Fatalf("want 2 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if len(c.Vector) != embed.Dim {
			t.Errorf("chunk %q: vector width %d, want %d", c.ID, len(c.Vector), embed.Dim)
			continue
		}
		for j, v := range c.Vector {
			var want float32
			if j == i {
				want = float32(i + 1)
			}
			if v != want {
				t.Errorf("chunk %q: vector[%d] = %v, want %v", c.ID, j, v, want)
				break
			}
		}
	}
}

func TestReadPayloadNeedsNoEmbedder(t *testing.T) {
	for _, tc := range []struct {
		file    string
		version uint32
		sig     string
	}{
		{file: "v1.kbvec", version: 1, sig: ""},
		{file: "v2.kbvec", version: 2, sig: v041DefaultSignature},
	} {
		t.Run(tc.file, func(t *testing.T) {
			h, chunks, sources, err := ReadPayload(fixture(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			wantHeader := Header{
				Version:         tc.version,
				Dim:             embed.Dim,
				EmbedderVersion: "local-v1",
				Root:            "/kb",
				BuildSignature:  tc.sig,
			}
			if h != wantHeader {
				t.Errorf("header: want %+v, got %+v", wantHeader, h)
			}

			wantChunks := []Chunk{
				{ID: "c1", Text: "alpha", Body: "body one", Source: "a.md", Title: "A", Heading: "H1", Page: 2, Ordinal: 0, Metadata: map[string]string{"k": "v"}},
				{ID: "c2", Text: "beta", Body: "body two", Source: "b.md", Title: "B", Ordinal: 1},
			}
			if len(chunks) != len(wantChunks) {
				t.Fatalf("want %d chunks, got %d", len(wantChunks), len(chunks))
			}
			for i, want := range wantChunks {
				got := chunks[i]
				got.Vector, want.Vector = nil, nil // compared by assertFixtureVectors
				if !reflect.DeepEqual(got, want) {
					t.Errorf("chunk %d: want %+v, got %+v", i, want, got)
				}
			}
			assertFixtureVectors(t, chunks)

			// Sources come back in stored order, which Save makes path order.
			wantSources := []FileState{
				{Path: "a.md", Size: 10, ModTime: 123, SHA256: "aaa", Chunks: 1},
				{Path: "b.md", Size: 20, ModTime: 456, SHA256: "bbb", Chunks: 1},
			}
			if !reflect.DeepEqual(sources, wantSources) {
				t.Errorf("sources: want %+v, got %+v", wantSources, sources)
			}
		})
	}
}

// brokenHeaderFiles returns vector files whose header cannot be trusted, with
// the text each reader's error must carry.
func brokenHeaderFiles(t *testing.T) []brokenFile {
	t.Helper()
	valid := saveValidIndex(t, newFakeEmbedder(embed.Dim, "v1", nil))
	dir := t.TempDir()
	return []brokenFile{
		{name: "bad magic", path: copyIndex(t, dir, "magic.kbvec", valid, func(d []byte) []byte { d[0] = 'X'; return d }), want: []string{"magic"}},
		{name: "unsupported version", path: copyIndex(t, dir, "version.kbvec", valid, func(d []byte) []byte {
			binary.LittleEndian.PutUint32(d[6:10], 99)
			return d
		}), want: []string{"unsupported file version 99", "1, 2 or 3"}},
		{name: "truncated header", path: copyIndex(t, dir, "truncated.kbvec", valid, func(d []byte) []byte { return d[:20] }), want: []string{"truncated"}},
		{name: "oversized string length", path: copyIndex(t, dir, "length.kbvec", valid, func(d []byte) []byte {
			binary.LittleEndian.PutUint32(d[14:18], 1<<30)
			return d
		}), want: []string{"exceeds limit"}},
	}
}

type brokenFile struct {
	name string
	path string
	want []string
}

// copyIndex writes a mutated copy of src into dir under name.
func copyIndex(t *testing.T, dir, name, src string, mutate func([]byte) []byte) string {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, mutate(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestReadersRejectBrokenHeaders: a header that cannot be parsed is refused by
// every reader before any payload is decoded. ReadPayload has no embedder, so
// these header checks are the whole of what it shares with Load.
func TestReadersRejectBrokenHeaders(t *testing.T) {
	emb := newFakeEmbedder(embed.Dim, "v1", nil)
	readers := []struct {
		name string
		read func(string) error
	}{
		{"Load", func(p string) error { _, err := Load(p, emb); return err }},
		{"PeekHeader", func(p string) error { _, err := PeekHeader(p); return err }},
		{"PeekRoot", func(p string) error { _, err := PeekRoot(p); return err }},
		{"PeekBuildSignature", func(p string) error { _, err := PeekBuildSignature(p); return err }},
		{"ReadPayload", func(p string) error { _, _, _, err := ReadPayload(p); return err }},
	}
	for _, tc := range brokenHeaderFiles(t) {
		for _, r := range readers {
			t.Run(tc.name+"/"+r.name, func(t *testing.T) {
				err := r.read(tc.path)
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				for _, sub := range tc.want {
					if !strings.Contains(err.Error(), sub) {
						t.Errorf("error %q does not contain %q", err.Error(), sub)
					}
				}
			})
		}
	}
}

// TestPeeksStopAtTheHeader: with a wrecked payload the peeks still answer from
// the header, while Load and ReadPayload refuse the file.
func TestPeeksStopAtTheHeader(t *testing.T) {
	var buf bytes.Buffer
	want := Header{
		Version:         FileVersion,
		Dim:             embed.Dim,
		EmbedderVersion: "v1",
		Root:            "/r",
		BuildSignature:  "chunk_size=600|chunk_overlap=0|embedder=local|embed_model=",
		SourceTag:       "tag-1",
	}
	if err := writeHeader(&buf, want); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("this is not a gob record")
	path := filepath.Join(t.TempDir(), "wrecked.kbvec")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if h, err := PeekHeader(path); err != nil {
		t.Errorf("PeekHeader: %v", err)
	} else if h != want {
		t.Errorf("PeekHeader: want %+v, got %+v", want, h)
	}
	if got, err := PeekRoot(path); err != nil || got != want.Root {
		t.Errorf("PeekRoot: want %q, got %q, %v", want.Root, got, err)
	}
	if got, err := PeekBuildSignature(path); err != nil || got != want.BuildSignature {
		t.Errorf("PeekBuildSignature: want %q, got %q, %v", want.BuildSignature, got, err)
	}
	if _, err := Load(path, newFakeEmbedder(embed.Dim, "v1", nil)); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("Load of a wrecked payload: want a decode error, got %v", err)
	}
	if _, _, _, err := ReadPayload(path); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("ReadPayload of a wrecked payload: want a decode error, got %v", err)
	}
}

// TestReadersReportMissingFiles: internal/cli/settings.go tells a missing
// index apart from a corrupt one with errors.Is(err, os.ErrNotExist), so every
// reader must keep that error wrapped.
func TestReadersReportMissingFiles(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.kbvec")
	emb := newFakeEmbedder(embed.Dim, "v1", nil)
	readers := []struct {
		name string
		read func(string) error
	}{
		{"Load", func(p string) error { _, err := Load(p, emb); return err }},
		{"PeekHeader", func(p string) error { _, err := PeekHeader(p); return err }},
		{"PeekRoot", func(p string) error { _, err := PeekRoot(p); return err }},
		{"PeekBuildSignature", func(p string) error { _, err := PeekBuildSignature(p); return err }},
		{"ReadPayload", func(p string) error { _, _, _, err := ReadPayload(p); return err }},
	}
	for _, r := range readers {
		err := r.read(missing)
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s of a missing file: want an error wrapping os.ErrNotExist, got %v", r.name, err)
		}
	}
}

// ReadPayload has no embedder to ask, so it does not judge the width. The
// descriptor reconstructed from Header.EmbedderVersion is the authority, and
// Load checks it. A file of any width must read back intact.
func TestReadPayloadAcceptsAnyVectorWidth(t *testing.T) {
	path := saveValidIndex(t, newFakeEmbedder(1024, "remote:bge-m3#d1024#v1", nil))
	h, chunks, _, err := ReadPayload(path)
	if err != nil {
		t.Fatalf("ReadPayload on a 1024-wide file: %v", err)
	}
	if h.Dim != 1024 {
		t.Fatalf("header Dim = %d, want 1024", h.Dim)
	}
	for _, c := range chunks {
		if len(c.Vector) != 1024 {
			t.Fatalf("chunk has %d values, want 1024", len(c.Vector))
		}
	}
}

// TestPeekRootRefusesEmptyRoot pins the error app.IndexRoot has always
// returned for a header that records no source directory.
func TestPeekRootRefusesEmptyRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty-root.kbvec")
	if err := New(newFakeEmbedder(3, "v1", nil), "").Save(path); err != nil {
		t.Fatal(err)
	}
	if _, err := PeekRoot(path); err == nil || !strings.Contains(err.Error(), "empty root") {
		t.Errorf("PeekRoot of an empty root: want an empty-root error, got %v", err)
	}
}

// TestSetSourceTagDoesNotBumpRevision: the tag is build metadata like the
// signature, not a change to the chunk set, so snapshot consumers that watch
// the revision must not rebuild because of it.
func TestSetSourceTagDoesNotBumpRevision(t *testing.T) {
	s := New(newFakeEmbedder(3, "v1", nil), "/r")
	before := s.Revision()
	s.SetSourceTag("fingerprint-1")
	if got := s.SourceTag(); got != "fingerprint-1" {
		t.Errorf("SourceTag: want %q, got %q", "fingerprint-1", got)
	}
	if got := s.Revision(); got != before {
		t.Errorf("SetSourceTag bumped the revision: %d -> %d", before, got)
	}
}
