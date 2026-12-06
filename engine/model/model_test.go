package model

import (
	"net/http"
	"strings"
	"testing"
)

func TestDefaultRef(t *testing.T) {
	if got := DefaultRef(Embedder); got != "intfloat/multilingual-e5-small" {
		t.Errorf("DefaultRef(Embedder) = %q", got)
	}
	if got := DefaultRef(Reranker); got != "ms-marco-MiniLM-L-6-v2" {
		t.Errorf("DefaultRef(Reranker) = %q", got)
	}
	if got := DefaultRef(Kind("other")); got != "" {
		t.Errorf("DefaultRef(unknown) = %q, want empty", got)
	}
}

func TestWithBaseURL(t *testing.T) {
	o := &fetchOptions{baseURL: defaultBaseURL}
	WithBaseURL("https://example.test/")(o)
	if o.baseURL != "https://example.test" {
		t.Fatalf("baseURL = %q", o.baseURL)
	}
}

func TestWithClient(t *testing.T) {
	client := &http.Client{}
	o := &fetchOptions{}
	WithClient(client)(o)
	if o.client != client {
		t.Fatal("WithClient did not set the client")
	}
}

func TestSpecKinds(t *testing.T) {
	if string(Embedder) != "embedder" || string(Reranker) != "reranker" {
		t.Fatalf("kinds = %q, %q", Embedder, Reranker)
	}
	if !strings.Contains(string(Embedder), "embed") {
		t.Fatal("unexpected embedder kind")
	}
}
