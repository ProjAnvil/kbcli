package index

import "testing"

// A read-only view built from an existing payload keeps vectors of any width.
// The old path loaded a 384-wide local embedder and re-embedded every chunk,
// which silently destroyed a remote index of another width.
func TestNewFromPayloadKeepsVectorsOfAnyWidth(t *testing.T) {
	path := saveValidIndex(t, newFakeEmbedder(1024, "remote:bge-m3#d1024#v1", nil))
	h, chunks, states, err := ReadPayload(path)
	if err != nil {
		t.Fatalf("ReadPayload: %v", err)
	}
	if int(h.Dim) != 1024 {
		t.Fatalf("header width = %d, want 1024", h.Dim)
	}
	s := NewFromPayload(chunks, states, h, "/root")
	if s.Len() != len(chunks) {
		t.Fatalf("store holds %d chunks, want %d", s.Len(), len(chunks))
	}
	for _, c := range s.Chunks() {
		if len(c.Vector) != 1024 {
			t.Fatalf("chunk %q holds a %d-wide vector, want 1024", c.ID, len(c.Vector))
		}
	}
	if s.EmbedderVersion() != h.EmbedderVersion || s.BuildSignature() != h.BuildSignature {
		t.Fatalf("the view lost the header metadata: %q / %q", s.EmbedderVersion(), s.BuildSignature())
	}
	// The view has no model. Adding chunks must fail instead of inventing
	// vectors at the wrong width.
	if err := s.Add([]Chunk{{ID: "new", Text: "new"}}); err == nil {
		t.Fatal("NewFromPayload accepted new chunks, want a read-only refusal")
	}
}
