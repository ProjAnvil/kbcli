package index

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/sparse"
)

// tmpSeq makes each atomic-write temp file unique across concurrent saves.
var tmpSeq atomic.Uint64

// beforeRename is a test seam called with the temp path just before the
// rename. It is nil in production.
var beforeRename func(string)

// addBatchSize is the number of texts passed to EmbedBatch at a time.
const addBatchSize = 32

// store is the in-memory vector index. mu guards the published pointer and
// the mirrors of its state kept for the historical Store contract. The
// embedder is never called while mu is held.
type store struct {
	mu        sync.RWMutex
	published *Revision
	emb       embed.Embedder

	// Mirrors of the published revision, kept for callers inside this package
	// that read the fields directly. All are immutable after a publish.
	chunks          []Chunk
	byID            map[string]int
	sources         map[string]FileState
	root            string
	embedderVersion string
	buildSignature  string
	sourceTag       string
	revision        uint64
}

func newStore(emb embed.Embedder, root string) Updater {
	s := &store{
		emb:             emb,
		byID:            make(map[string]int),
		sources:         make(map[string]FileState),
		root:            root,
		embedderVersion: emb.Version(),
	}
	s.mirror(&Revision{
		num:             0,
		chunks:          []Chunk{},
		byID:            s.byID,
		sources:         s.sources,
		removed:         []bool{},
		sparse:          sparse.New(),
		root:            root,
		embedderVersion: emb.Version(),
	})
	return s
}

func loadStore(path string, emb embed.Embedder) (Updater, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("index: open %s: %w", path, err)
	}
	defer f.Close()

	// A single buffered reader is shared by the header parser and the gob
	// decoder so both observe the exact same byte stream position.
	br := bufio.NewReader(f)
	h, err := readHeader(br)
	if err != nil {
		return nil, fmt.Errorf("index: read header of %s: %w", path, err)
	}

	// A differing build signature is intentionally NOT rejected here: whether
	// a stale index needs rebuilding is decided at the app layer. Width and
	// domain are validated together against the descriptor of the embedder
	// the caller loaded for this header. A mismatch carries the typed
	// sentinel so the engine reports INDEX_INCOMPATIBLE, not INDEX_FAILED.
	if err := embed.DescriptorOf(emb).Validate(h.Dim, h.EmbedderVersion); err != nil {
		return nil, fmt.Errorf("index: %s: %w; run 'kbcli reindex'", path, err)
	}

	payload, err := decodePayload(br)
	if err != nil {
		return nil, fmt.Errorf("index: decode %s: %w", path, err)
	}
	chunks := payload.Chunks
	if chunks == nil {
		chunks = []Chunk{}
	}
	byID := make(map[string]int, len(chunks))
	for i := range chunks {
		byID[chunks[i].ID] = i
	}
	sources := make(map[string]FileState, len(payload.Sources))
	for _, st := range payload.Sources {
		sources[st.Path] = st
	}
	removed := make([]bool, len(chunks))
	texts := make([]string, len(chunks))
	totalLen := 0
	for i, c := range chunks {
		texts[i] = chunkText(c)
		totalLen += len(sparse.Tokenize(texts[i]))
	}
	// A loaded store starts at revision 1 so a consumer whose snapshot starts
	// at 0 rebuilds its initial view from these chunks.
	rev := &Revision{
		num:             1,
		chunks:          chunks,
		byID:            byID,
		sources:         sources,
		removed:         removed,
		live:            len(chunks),
		totalLen:        totalLen,
		sparse:          sparse.New().Add(texts),
		root:            h.Root,
		embedderVersion: h.EmbedderVersion,
		buildSignature:  h.BuildSignature,
		sourceTag:       h.SourceTag,
	}
	s := &store{emb: emb}
	s.mirror(rev)
	return s, nil
}

// errPayloadReadOnly is why a store built from existing vectors refuses to
// embed: it has no model and must never invent new vectors.
var errPayloadReadOnly = errors.New("index: this store holds existing vectors and cannot embed")

// payloadEmbedder carries only the width and the domain of an index that was
// already built. It lets a read-only view hold vectors of any width without
// loading a model or contacting a remote endpoint.
type payloadEmbedder struct {
	dim     int
	version string
}

func (p payloadEmbedder) Dim() int        { return p.dim }
func (p payloadEmbedder) Version() string { return p.version }
func (p payloadEmbedder) Close() error    { return nil }
func (p payloadEmbedder) Embed(string) ([]float32, error) {
	return nil, errPayloadReadOnly
}
func (p payloadEmbedder) EmbedBatch([]string) ([][]float32, error) {
	return nil, errPayloadReadOnly
}

// NewFromPayload builds a read-only in-memory store from chunks whose vectors
// are already present and the header they were read from. It never calls an
// embedder, so a remote index of any width can be viewed without a model or
// an endpoint. Adding chunks or searching through it returns an error.
func NewFromPayload(chunks []Chunk, sources []FileState, h Header, root string) Updater {
	if chunks == nil {
		chunks = []Chunk{}
	}
	byID := make(map[string]int, len(chunks))
	removed := make([]bool, len(chunks))
	texts := make([]string, len(chunks))
	stateMap := make(map[string]FileState, len(sources))
	totalLen := 0
	for i, c := range chunks {
		byID[c.ID] = i
		texts[i] = chunkText(c)
		totalLen += len(sparse.Tokenize(texts[i]))
	}
	for _, st := range sources {
		stateMap[st.Path] = st
	}
	rev := &Revision{
		num:             1,
		chunks:          chunks,
		byID:            byID,
		sources:         stateMap,
		removed:         removed,
		live:            len(chunks),
		totalLen:        totalLen,
		sparse:          sparse.New().Add(texts),
		root:            root,
		embedderVersion: h.EmbedderVersion,
		buildSignature:  h.BuildSignature,
		sourceTag:       h.SourceTag,
	}
	s := &store{emb: payloadEmbedder{dim: int(h.Dim), version: h.EmbedderVersion}}
	s.mirror(rev)
	return s
}

// mirror installs rev as the published revision and refreshes the mirrors.
// The caller must hold no reader that observes a half-updated state: the
// assignment is made under mu by publish.
func (s *store) mirror(rev *Revision) {
	s.published = rev
	// The mirrors point at the revision's own append-only slots, so a
	// replacement keeps earlier slots for readers that still hold them.
	s.chunks, s.byID, s.sources = rev.chunks, rev.byID, rev.sources
	s.root, s.embedderVersion = rev.root, rev.embedderVersion
	s.buildSignature, s.sourceTag = rev.buildSignature, rev.sourceTag
	s.revision = rev.num
}

// Published returns the immutable revision a search must read.
func (s *store) Published() *Revision {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.published
}

// Stage builds the next revision off to the side. The embedder is not called
// while the store lock is held.
func (s *store) Stage() *Staged {
	rev := s.Published()
	return newStaged(rev, s.emb)
}

// publish swaps a staged copy in without writing it to disk.
func (s *store) publish(st *Staged) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mirror(st.freeze())
}

// Write writes the staged revision to path without swapping it in. The
// returned revision is what a writer publishes after the disk is committed.
func (s *store) Write(st *Staged, path string) (*Revision, error) {
	rev := st.freeze()
	if err := writeRevision(path, rev, s.emb); err != nil {
		return nil, err
	}
	return rev, nil
}

// Publish swaps a revision written by Write into the published pointer.
func (s *store) Publish(rev *Revision) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mirror(rev)
}

// Commit writes the staged revision to path and only then swaps it in. A
// failed write leaves the published revision and the file untouched.
func (s *store) Commit(st *Staged, path string) error {
	rev, err := s.Write(st, path)
	if err != nil {
		return err
	}
	s.Publish(rev)
	return nil
}

// Add embeds chunks in batches, without a lock, and publishes the patched
// revision in memory. Duplicate IDs replace the document at that slot.
func (s *store) Add(chunks []Chunk) error {
	if len(chunks) == 0 {
		return nil
	}
	st := s.Stage()
	if err := st.Add(chunks); err != nil {
		return err
	}
	s.publish(st)
	return nil
}

// Save atomically writes the published revision to path.
func (s *store) Save(path string) error {
	return writeRevision(path, s.Published(), s.emb)
}

// writeRevision writes one immutable revision to path through a hidden temp
// file in the same directory, syncing it before the rename.
func writeRevision(path string, rev *Revision, emb embed.Embedder) error {
	dim := emb.Dim()
	sources := make([]FileState, 0, len(rev.sources))
	for _, st := range rev.sources {
		sources = append(sources, st)
	}
	// Map iteration is randomized; sort for byte-stable output across saves.
	sort.Slice(sources, func(i, j int) bool { return sources[i].Path < sources[j].Path })

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("index: create directory %s: %w", dir, err)
	}
	h := Header{
		Version:         FileVersion,
		Dim:             uint32(dim),
		EmbedderVersion: rev.embedderVersion,
		Root:            rev.root,
		BuildSignature:  rev.buildSignature,
		SourceTag:       rev.sourceTag,
	}
	chunks := make([]Chunk, 0, rev.live)
	for i, c := range rev.chunks {
		if !rev.removed[i] {
			chunks = append(chunks, c)
		}
	}
	payload := diskPayload{Chunks: chunks, Sources: sources}

	tmp := fmt.Sprintf("%s.tmp-%d-%d", path, os.Getpid(), tmpSeq.Add(1))
	if err := writeTemp(tmp, h, payload); err != nil {
		os.Remove(tmp)
		return err
	}
	if beforeRename != nil {
		beforeRename(tmp)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("index: rename %s to %s: %w", tmp, path, err)
	}
	return nil
}

// writeTemp creates a fresh 0600 file, writes header + payload, syncs and
// closes it. It fully owns the file lifecycle so the caller only renames.
func writeTemp(tmp string, h Header, p diskPayload) error {
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("index: create temp file %s: %w", tmp, err)
	}
	if err := writeVectorFile(f, h, p); err != nil {
		f.Close()
		return fmt.Errorf("index: write %s: %w", tmp, err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("index: sync %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("index: close %s: %w", tmp, err)
	}
	return nil
}

func (s *store) Sources() map[string]FileState {
	return s.Published().Sources()
}

func (s *store) SetSource(state FileState) {
	st := s.Stage()
	st.SetSource(state)
	s.publish(st)
}

// DropSource removes every chunk belonging to path and its state. A no-op
// drop leaves the revision number unchanged.
func (s *store) DropSource(path string) {
	st := s.Stage()
	st.DropSource(path)
	s.publish(st)
}

func (s *store) Len() int {
	return s.Published().Len()
}

func (s *store) EmbedderVersion() string {
	return s.Published().embedderVersion
}

func (s *store) Root() string {
	return s.Published().root
}

// Chunks returns a defensive deep copy of every live indexed chunk.
func (s *store) Chunks() []Chunk {
	return s.Published().Chunks()
}

// Revision is the published revision's number.
func (s *store) Revision() uint64 {
	return s.Published().Num()
}

func (s *store) BuildSignature() string {
	return s.Published().buildSignature
}

func (s *store) SetBuildSignature(sig string) {
	st := s.Stage()
	st.SetBuildSignature(sig)
	s.publish(st)
}

func (s *store) SourceTag() string {
	return s.Published().sourceTag
}

func (s *store) SetSourceTag(tag string) {
	st := s.Stage()
	st.SetSourceTag(tag)
	s.publish(st)
}

// cloneChunk returns a defensive deep copy of c, including its metadata map
// and vector slice, so callers cannot mutate the store through a value.
func cloneChunk(c Chunk) Chunk {
	out := c
	if c.Metadata != nil {
		m := make(map[string]string, len(c.Metadata))
		for k, v := range c.Metadata {
			m[k] = v
		}
		out.Metadata = m
	}
	if c.Vector != nil {
		out.Vector = append([]float32(nil), c.Vector...)
	}
	return out
}
