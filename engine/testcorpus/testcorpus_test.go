package testcorpus

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// corpusDigest is the sha256 of every text field of every chunk of
// Chunks(Seed), in order. It pins the input of every benchmark: if this
// test fails, the corpus changed, and the numbers of later phases are no
// longer comparable with docs/perf/baselines.md. Recompute it with
// `go test ./internal/testcorpus/ -run TestCorpusDigest -v` when the change
// is meant.
const corpusDigest = "161f51914bb828f318517cd95b4f925e5c1b24582e5ed3c4a77c6df11a30facb"

// maxBodyBytes bounds "about 600 bytes": no sentence is longer than this.
const maxBodyBytes = BodyBytes + 120

func TestCorpusSameSeedGivesSameChunks(t *testing.T) {
	first, second := Chunks(Seed), Chunks(Seed)
	if len(first) != ChunkCount {
		t.Fatalf("got %d chunks, want %d", len(first), ChunkCount)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("two calls with the same seed gave different corpora")
	}
	// Each call owns its chunks: a benchmark that edits one must not change
	// what another call returns.
	second[0].Body = "edited"
	if first[0].Body == "edited" {
		t.Fatal("two calls share chunk memory")
	}
	if reflect.DeepEqual(first, Chunks(Seed+1)) {
		t.Fatal("a different seed gave the same corpus; the seed is not used")
	}
}

// TestCorpusShape checks what the benchmarks assume of the corpus: the
// chunk shape of a build, both languages spread through it, bodies of about
// 600 bytes, and a file state per document.
func TestCorpusShape(t *testing.T) {
	docs := Documents(Seed)
	if len(docs) != DocumentCount {
		t.Fatalf("got %d documents, want %d", len(docs), DocumentCount)
	}
	seen := make(map[string]bool, ChunkCount)
	chinese, english := 0, 0
	minBody, maxBody, totalBody := maxBodyBytes, 0, 0
	for _, doc := range docs {
		if len(doc.Chunks) != chunksPerDocument {
			t.Fatalf("%s has %d chunks, want %d", doc.Source, len(doc.Chunks), chunksPerDocument)
		}
		if doc.State.Path != doc.Source || doc.State.Chunks != len(doc.Chunks) || len(doc.State.SHA256) != 64 {
			t.Fatalf("%s has an inconsistent file state: %+v", doc.Source, doc.State)
		}
		for i, c := range doc.Chunks {
			if len(c.ID) != 16 || strings.Trim(c.ID, "0123456789abcdef") != "" {
				t.Fatalf("chunk %d of %s has ID %q, want 16 hex characters", i, doc.Source, c.ID)
			}
			if seen[c.ID] {
				t.Fatalf("ID %s appears twice", c.ID)
			}
			seen[c.ID] = true
			if want := c.Title + "\n" + c.Heading + "\n" + c.Body; c.Text != want {
				t.Fatalf("chunk %d of %s: Text is not title, heading and body", i, doc.Source)
			}
			if c.Source != doc.Source || c.Title != doc.Title || c.Ordinal != i {
				t.Fatalf("chunk %d of %s does not name its document: %+v", i, doc.Source, c)
			}
			if c.Vector != nil || c.Metadata != nil {
				t.Fatalf("chunk %d of %s arrives with a vector or metadata; Add embeds it", i, doc.Source)
			}
			if !utf8.ValidString(c.Body) {
				t.Fatalf("chunk %d of %s has a body that is not valid UTF-8", i, doc.Source)
			}
			if n := len(c.Body); n < BodyBytes || n >= maxBodyBytes {
				t.Fatalf("chunk %d of %s has a %d-byte body, want %d..%d", i, doc.Source, n, BodyBytes, maxBodyBytes-1)
			}
			minBody, maxBody = min(minBody, len(c.Body)), max(maxBody, len(c.Body))
			totalBody += len(c.Body)
			if hasHan(c.Body) {
				chinese++
			} else {
				english++
			}
		}
	}
	// 59 documents cannot split evenly; neither language may dominate.
	for _, part := range []struct {
		name  string
		count int
	}{{"Chinese", chinese}, {"English", english}} {
		if part.count < ChunkCount*4/10 || part.count > ChunkCount*6/10 {
			t.Errorf("%d of %d chunks are %s, want 40..60 percent", part.count, ChunkCount, part.name)
		}
	}
	t.Logf("%d chunks: %d Chinese, %d English; body %d..%d bytes, mean %d",
		ChunkCount, chinese, english, minBody, maxBody, totalBody/ChunkCount)
}

func TestCorpusDigest(t *testing.T) {
	h := sha256.New()
	for _, c := range Chunks(Seed) {
		for _, field := range []string{c.ID, c.Source, c.Title, c.Heading, c.Body, c.Text} {
			_, _ = h.Write([]byte(field))
			_, _ = h.Write([]byte{0})
		}
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != corpusDigest {
		t.Fatalf("corpus digest = %s, want %s: the benchmark input changed", got, corpusDigest)
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
