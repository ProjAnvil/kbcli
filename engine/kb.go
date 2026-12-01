package engine

import (
	"container/list"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// KB is one knowledge base in kbcli's own shape: a folder with its index
// inside it. The host is authoritative for every path.
type KB struct {
	ID        string // the host's stable name; unique in one request
	Root      string // the folder; the engine resolves symlinks
	IndexPath string // optional; "" = <Root>/.kbvec
}

// resolvedKB is a KB whose paths the engine has resolved: Root is the real
// directory and IndexPath is absolute.
type resolvedKB struct{ ID, Root, IndexPath string }

// resolveKB resolves the paths of kb. Root is evaluated with
// filepath.EvalSymlinks, so a root reached through a symlink is the directory
// it points to; a root that is empty, missing or not a directory is
// KB_ROOT_INVALID and names kb.ID. IndexPath is kb.IndexPath made absolute, or
// .kbvec under the resolved root when the host left it empty. Nothing checks
// that IndexPath exists: Index creates what it needs.
func (e *Engine) resolveKB(kb KB) (resolvedKB, error) {
	if err := e.checkOpen(); err != nil {
		return resolvedKB{}, err
	}
	// An empty root would resolve to the working directory, which is a
	// folder the host never named.
	if kb.Root == "" {
		return resolvedKB{}, &Error{Code: CodeKBRootInvalid, KB: kb.ID, Cause: errors.New("root is empty")}
	}
	abs, err := filepath.Abs(kb.Root)
	if err != nil {
		return resolvedKB{}, rootError(kb, fmt.Errorf("resolve root %q: %w", kb.Root, err))
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return resolvedKB{}, rootError(kb, err)
	}
	fi, err := os.Stat(root)
	if err != nil {
		return resolvedKB{}, rootError(kb, err)
	}
	if !fi.IsDir() {
		return resolvedKB{}, rootError(kb, fmt.Errorf("%s is not a directory", root))
	}

	indexPath := filepath.Join(root, index.DefaultFileName)
	if kb.IndexPath != "" {
		indexPath, err = filepath.Abs(kb.IndexPath)
		if err != nil {
			return resolvedKB{}, rootError(kb, fmt.Errorf("resolve index path %q: %w", kb.IndexPath, err))
		}
	}
	return resolvedKB{ID: kb.ID, Root: root, IndexPath: indexPath}, nil
}

// rootError is the KB_ROOT_INVALID error of kb for cause.
func rootError(kb KB, cause error) error {
	return &Error{Code: CodeKBRootInvalid, KB: kb.ID, Cause: cause}
}

// validateKBs checks what one request needs from the knowledge bases it names.
// An ID that names two of them is KB_DUPLICATE_ID. A root that lies inside
// another, or is one directory reached by two paths, is KB_OVERLAP and names
// the knowledge base inside. Every ID is checked before any root is.
func validateKBs(kbs []resolvedKB) error {
	roots := make(map[string]string, len(kbs))
	for _, kb := range kbs {
		if root, used := roots[kb.ID]; used {
			return &Error{
				Code:  CodeKBDuplicateID,
				KB:    kb.ID,
				Cause: fmt.Errorf("ID names both %s and %s", root, kb.Root),
			}
		}
		roots[kb.ID] = kb.Root
	}
	for later := 1; later < len(kbs); later++ {
		for earlier := 0; earlier < later; earlier++ {
			a, b := kbs[earlier], kbs[later]
			var inside, around resolvedKB
			switch {
			case rootContains(a.Root, b.Root):
				inside, around = b, a
			case rootContains(b.Root, a.Root):
				inside, around = a, b
			default:
				continue
			}
			return &Error{
				Code: CodeKBOverlap,
				KB:   inside.ID,
				Cause: fmt.Errorf("root %s is inside, or is the same directory as, %s, the root of %q",
					inside.Root, around.Root, around.ID),
			}
		}
	}
	return nil
}

// rootContains reports whether dir is parent itself or lies inside it. Both
// must be resolved roots: absolute and clean.
func rootContains(parent, dir string) bool {
	rel, err := filepath.Rel(parent, dir)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// IngestOptions are the settings of chunking. Each one changes the text the
// embedder sees, so each is sealed into the index file and compared by Status.
//
// A nil *IngestOptions is the defaults, and so is every zero field inside one
// as the contract's ingest defaults say: chunk_size 4000, chunk_overlap 200,
// section_size 1000, chunk_strategy auto and exclude_hidden off. ChunkOverlap
// is the exception (spec §19 ruling 14): a nil pointer is the default and
// engine.Int(0) is an overlap of none.
type IngestOptions struct {
	ChunkSize     int
	ChunkOverlap  *int // nil = 200; engine.Int(0) is a real zero (spec §19 ruling 14)
	SectionSize   int
	ChunkStrategy string // "auto" | "fixed"
	ExcludeHidden bool
}

// IndexOptions are what an Index builds with, and what a StatusRequest says
// the host would index with. They are index-affecting: sealed into the file,
// and compared on every later call.
type IndexOptions struct {
	Profile    Profile        // ProfileLite | ProfilePro | ProfileCustom; "" reads as ProfileLite
	Embedder   string         // "local" | "rembed"; "" = the profile's default
	EmbedModel string         // model ref for a neural embedder; "" = the default model
	Ingest     *IngestOptions // nil = defaults
	SourceTag  string         // the host's fingerprint of the folder; stamped into the index
}

// The phases an Index and an Update report, in order.
const (
	PhaseLoadingModel = "loading_model"
	PhaseScanning     = "scanning"
	PhaseIndexing     = "indexing"
	PhaseSaving       = "saving"
)

// Progress is one checkpoint of an Index or an Update, handed to its progress
// callback on the caller's goroutine. Current is the name of the file at hand
// while files are indexed, and Chunks is how many chunks the index holds.
type Progress struct {
	Phase                 string // one of the four Phase constants
	FilesDone, FilesTotal int
	Chunks                int
	Current               string
}

// IndexInfo describes the index of one knowledge base. Index and Update
// return it for the index they produced; Status reports it in KBStatus.Index
// for the index on disk; Search names in it each knowledge base it searched.
//
// Files and Chunks are what the index holds. Changed and Removed count the
// files an Update re-indexed and dropped; they are 0 for Index and Status.
// Revision is the revision a search in the same engine names for the index.
// BuiltAt is when the index was written: the time of the call for Index and
// Update, and for Status and Search the modification time of the file, which
// records no time of its own. An Index that wrote nothing returns the zero
// time. Signature is the index-affecting settings as the file records them,
// and SourceTag the tag the host stamped. Effective is QueryOptions after the
// profile's forced changes, and Forced holds the notes of the call; a Search
// fills both, and an Index, an Update and a Status report in Forced only what
// the profile forced of the index. Status and Search alone fill StaleFields,
// with the settings that drifted since the build.
type IndexInfo struct {
	KB          string
	Files       int
	Chunks      int
	Revision    uint64
	Changed     int
	Removed     int
	BuiltAt     time.Time
	Signature   string
	SourceTag   string
	Effective   QueryOptions
	Forced      []PolicyNote
	StaleFields []string
}

// StatusRequest is what Status compares each index with: the profile, the
// embedder, the model and the ingest options the host would index with.
//
// Deep asks for a hash of every supported file whatever its size and
// modification time; without it a file is opened only when its size or time
// differs from the recorded state.
type StatusRequest struct {
	Profile    Profile
	Embedder   string         // the embedder the host would index with; "" = the profile's default
	EmbedModel string         // the model the host would index with
	Ingest     *IngestOptions // the ingest options the host would index with; nil = defaults
	Deep       bool           // hash every supported file; default compares size and modification time first
}

// KBState is the state of one knowledge base's index, as Status reports it.
type KBState string

const (
	KBReady        KBState = "ready"
	KBUpdating     KBState = "updating"
	KBBuilding     KBState = "building"
	KBMissing      KBState = "missing"
	KBIncompatible KBState = "incompatible"
	KBStale        KBState = "stale"
	KBFailed       KBState = "failed"
)

// KBStatus is what Status reports for one knowledge base.
//
// The state is missing when there is no index file; failed when the file
// cannot be read, or when its folder cannot be checked, because the folder
// cannot be walked or a file in it cannot be read; incompatible when the file
// cannot be searched, because it stores another vector width or names an
// embedder domain this kbcli does not know; stale when a recorded setting or
// embedder differs from what the request would index with; and ready otherwise.
// building is reported while an Index runs without the write lock.
//
// Changed and Removed are filled for a ready or updating index only.
type KBStatus struct {
	KB      string
	State   KBState
	Changed []string // supported files that differ from the index; relative to KB.Root, slash-separated
	Removed []string // files the index holds that are no longer on disk; relative to KB.Root, slash-separated
	Index   IndexInfo
}

// kbCache is the knowledge bases the engine holds an index for in memory, by
// the IndexPath each was resolved to. It is bounded by MaxOpenKBs: the least
// recently used unpinned knowledge base is evicted, and one that is evicted is
// loaded from its file on its next use.
type kbCache struct {
	mu  sync.Mutex
	kbs map[string]*loadedKB
	max int
	lru *list.List // front is the most recently used
}

func newKBCache(max int) *kbCache {
	return &kbCache{kbs: make(map[string]*loadedKB), max: max, lru: list.New()}
}

// loadedKB is one knowledge base the engine has open.
//
// mu is the knowledge base's writer lock: an Index or an Update holds it from
// start to end, so two writes to one knowledge base never interleave and the
// second waits for the first.
//
// store is the index in memory: the one the last successful Index or Update
// saved, or the one the first Search loaded from the file when the engine held
// none. It is nil until one of them. It is read and replaced under the cache's
// mutex and never under mu, so a reader never waits for a writer.
//
// ret is the retriever over store, with emb, the embedder recorded in the
// file, and rev the revision it searches. A search builds ret the first time
// it needs it; a new store in memory makes it nil, so the next search builds
// one over the new index. In this release that is the whole life of a
// retriever: the revision swap and the bound of Options.MaxOpenKBs arrive with
// tasks 3.5 and 3.6.
type loadedKB struct {
	res   resolvedKB
	mu    sync.Mutex
	store index.Source
	ret   retrieval.TracedRetriever
	rev   uint64
	emb   embed.Embedder

	// A build marks building while it runs without the write lock, then
	// replays the updates it journaled before it swaps the new revision in.
	building bool
	journal  []updateDelta
	readAt   map[string]index.FileState

	elem   *list.Element // position in the LRU list
	pinned int           // jobs in progress; a pinned entry is never evicted
}

// updateDelta is one update that succeeded while a build was running.
type updateDelta struct {
	Changed, Removed []string // relative, slash-separated paths
}

// openIndex is what a search runs over: the knowledge base's index in
// memory, a retriever over it, and the revision that index is at.
type openIndex struct {
	store index.Source
	ret   retrieval.TracedRetriever
	rev   uint64
}

// get returns the entry of res, making it when the engine has none yet. One
// IndexPath always gives the same entry, which is what makes a second writer
// wait for the first.
func (c *kbCache) get(res resolvedKB) *loadedKB {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kb, ok := c.kbs[res.IndexPath]; ok {
		c.lru.MoveToFront(kb.elem)
		return kb
	}
	if c.max > 0 {
		for len(c.kbs) >= c.max {
			oldest := c.lru.Back()
			if oldest == nil {
				break
			}
			kb := oldest.Value.(*loadedKB)
			if kb.pinned > 0 {
				// Every entry is busy: let the cache grow for this moment
				// rather than evict a job's knowledge base under it.
				break
			}
			c.lru.Remove(oldest)
			delete(c.kbs, kb.res.IndexPath)
		}
	}
	kb := &loadedKB{res: res}
	kb.elem = c.lru.PushFront(kb)
	c.kbs[res.IndexPath] = kb
	return kb
}

// pin and unpin mark a knowledge base as used by a job in progress. The
// least-recently-used eviction never removes a pinned entry.
func (c *kbCache) pin(kb *loadedKB) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kb.pinned++
	c.lru.MoveToFront(kb.elem)
}

func (c *kbCache) unpin(kb *loadedKB) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kb.pinned--
}

// lookup returns the entry of res, or nil when the engine has none. It makes
// nothing, so a read-only call cannot grow the cache.
func (c *kbCache) lookup(res resolvedKB) *loadedKB {
	c.mu.Lock()
	defer c.mu.Unlock()
	kb := c.kbs[res.IndexPath]
	if kb != nil {
		c.lru.MoveToFront(kb.elem)
	}
	return kb
}

// live returns the live index of kb, or nil when kb is nil or holds none.
func (c *kbCache) live(kb *loadedKB) index.Source {
	if kb == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if kb.elem != nil {
		c.lru.MoveToFront(kb.elem)
	}
	return kb.store
}

// setLive makes store the index in memory of kb, and emb the embedder it
// belongs to. A writer calls it once the file the index was saved to is on
// disk, and a search once it has loaded the file, so the index in memory is
// never ahead of the file. The retriever over the index that was there before
// is dropped: the next search builds one over the new index.
func (c *kbCache) setLive(kb *loadedKB, store index.Source, emb embed.Embedder) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kb.store, kb.emb = store, emb
	kb.ret, kb.rev = nil, 0
}

// open returns what a search over kb runs over, building the retriever when
// kb has none for the index in memory. The index, the retriever and the
// revision are read under one lock, so they always describe the same index.
// A kb that holds no index returns the zero openIndex.
func (c *kbCache) open(kb *loadedKB) (openIndex, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kb.elem != nil {
		c.lru.MoveToFront(kb.elem)
	}
	if kb.store == nil {
		return openIndex{}, nil
	}
	if kb.ret == nil {
		ret, err := newSearchRetriever(kb.store, kb.emb)
		if err != nil {
			return openIndex{}, err
		}
		kb.ret, kb.rev = ret, kb.store.Revision()
	}
	return openIndex{store: kb.store, ret: kb.ret, rev: kb.rev}, nil
}
