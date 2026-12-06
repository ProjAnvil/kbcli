package model

import "testing"

func TestKnownDownloadBytes(t *testing.T) {
	if got, ok := KnownDownloadBytes(Embedder, "intfloat/multilingual-e5-small"); !ok || got != approxEmbedderBytes {
		t.Fatalf("embedder size = %d, %t", got, ok)
	}
	if got, ok := KnownDownloadBytes(Reranker, "ms-marco-MiniLM-L-6-v2"); !ok || got != rerankTotalBytes {
		t.Fatalf("reranker size = %d, %t", got, ok)
	}
	if got, ok := KnownDownloadBytes(Reranker, "hf:ms-marco-MiniLM-L-6-v2"); !ok || got != rerankTotalBytes {
		t.Fatalf("hf: reranker size = %d, %t", got, ok)
	}
	if _, ok := KnownDownloadBytes(Embedder, "acme/custom"); ok {
		t.Fatal("custom model must have no known size")
	}
}
