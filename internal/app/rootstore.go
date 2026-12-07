package app

import (
	"errors"

	"github.com/ProjAnvil/kbcli/internal/index"
)

// rootStore is the read-only view of an index file the host hands to the TUI.
// The engine owns the live index and every write; this store answers the
// readers the TUI still makes through index.Store and refuses every mutation.
type rootStore struct {
	mem index.Store
}

// openRootStore reads the payload of an index file and builds the view of its
// root. Vectors are already in the file: the in-memory store only holds them,
// at whatever width the header records. No model is loaded and no text is
// re-embedded, so a remote index of any width stays intact.
func openRootStore(path, root string) (*rootStore, error) {
	h, chunks, states, err := index.ReadPayload(path)
	if err != nil {
		return nil, err
	}
	mem := index.NewFromPayload(chunks, states, h, root)
	return &rootStore{mem: mem}, nil
}

var errReadOnlyStore = errors.New("app: the index is owned by the engine; the host's store is read-only")

func (s *rootStore) Add([]index.Chunk) error   { return errReadOnlyStore }
func (s *rootStore) Save(string) error         { return errReadOnlyStore }
func (s *rootStore) SetSource(index.FileState) {}
func (s *rootStore) DropSource(string)         {}
func (s *rootStore) SetBuildSignature(string)  {}
func (s *rootStore) SetSourceTag(string)       {}

func (s *rootStore) Search(query string, k int) ([]index.Hit, error) {
	return s.mem.Search(query, k)
}
func (s *rootStore) Sources() map[string]index.FileState { return s.mem.Sources() }
func (s *rootStore) Len() int                            { return s.mem.Len() }
func (s *rootStore) EmbedderVersion() string             { return s.mem.EmbedderVersion() }
func (s *rootStore) Root() string                        { return s.mem.Root() }
func (s *rootStore) Chunks() []index.Chunk               { return s.mem.Chunks() }
func (s *rootStore) Revision() uint64                    { return s.mem.Revision() }
func (s *rootStore) BuildSignature() string              { return s.mem.BuildSignature() }
func (s *rootStore) SourceTag() string                   { return s.mem.SourceTag() }
