package index

import (
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

// A file whose width is not the built-in 384 must round-trip when the
// embedder loaded for its own header has that width.
func TestNonBuiltinWidthRoundTrips(t *testing.T) {
	emb := newFakeEmbedder(1024, "remote:bge-m3#d1024#v1", nil)
	path := saveValidIndex(t, emb)

	h, chunks, states, err := ReadPayload(path)
	if err != nil {
		t.Fatalf("ReadPayload on a 1024-wide file: %v", err)
	}
	if h.Dim != 1024 {
		t.Fatalf("header Dim = %d, want 1024", h.Dim)
	}
	if len(chunks) == 0 || len(states) == 0 {
		t.Fatal("ReadPayload returned no payload")
	}
	updater, err := Load(path, emb)
	if err != nil {
		t.Fatalf("Load with the matching descriptor: %v", err)
	}
	if updater.Len() != len(chunks) {
		t.Fatalf("loaded %d chunks, want %d", updater.Len(), len(chunks))
	}
}

// loadStore rejects a width or domain mismatch with the typed sentinel, so
// the engine can map it to INDEX_INCOMPATIBLE instead of INDEX_FAILED.
func TestLoadStoreReportsDescriptorMismatch(t *testing.T) {
	emb := newFakeEmbedder(1024, "remote:bge-m3#d1024#v1", nil)
	path := saveValidIndex(t, emb)

	for _, tc := range []struct {
		name string
		emb  *fakeEmbedder
	}{
		{"wrong width", newFakeEmbedder(384, "remote:bge-m3#d1024#v1", nil)},
		{"wrong domain", newFakeEmbedder(1024, "remote:bge-m3#d768#v1", nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(path, tc.emb)
			if err == nil {
				t.Fatal("Load = nil error, want a descriptor mismatch")
			}
			if !errors.Is(err, embed.ErrDescriptorMismatch) {
				t.Fatalf("Load error = %v, want ErrDescriptorMismatch", err)
			}
		})
	}
}

// An undescribed fake with an arbitrary domain still validates against its
// own header. DescriptorOf keeps every existing test fake working.
func TestLoadStoreKeepsUndescribedFakesValid(t *testing.T) {
	emb := newFakeEmbedder(7, "acme:v9", nil)
	path := saveValidIndex(t, emb)
	if _, err := Load(path, emb); err != nil {
		t.Fatalf("Load with an undescribed fake: %v", err)
	}
}
