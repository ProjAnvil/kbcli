package embed

import (
	"context"
	"strings"
	"testing"
)

type ctxRecorder struct {
	plainStub
	seen []string
}

func (r *ctxRecorder) EmbedContext(ctx context.Context, text string) ([]float32, error) {
	r.seen = append(r.seen, text)
	v := make([]float32, Dim)
	v[0] = 1
	return v, nil
}

func (r *ctxRecorder) EmbedBatchContext(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for _, text := range texts {
		r.seen = append(r.seen, text)
		v := make([]float32, Dim)
		v[0] = 1
		out = append(out, v)
	}
	return out, nil
}

type ctxAsymmetric struct{ ctxRecorder }

func (r *ctxAsymmetric) QueryPrefix() string    { return "query: " }
func (r *ctxAsymmetric) DocumentPrefix() string { return "passage: " }

func TestCtxHelpersApplyTheSamePrefixes(t *testing.T) {
	ctx := context.Background()
	e := &ctxAsymmetric{}
	if _, err := EmbedQueryCtx(ctx, e, "alpha"); err != nil {
		t.Fatalf("EmbedQueryCtx: %v", err)
	}
	if _, err := EmbedDocumentsCtx(ctx, e, []string{"beta", "gamma"}); err != nil {
		t.Fatalf("EmbedDocumentsCtx: %v", err)
	}
	want := []string{"query: alpha", "passage: beta", "passage: gamma"}
	if strings.Join(e.seen, "|") != strings.Join(want, "|") {
		t.Fatalf("seen = %v, want %v", e.seen, want)
	}
}

func TestCtxHelpersPreserveOrderAndFallBack(t *testing.T) {
	ctx := context.Background()
	withCtx := &ctxRecorder{}
	vecs, err := EmbedDocumentsCtx(ctx, withCtx, []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("EmbedDocumentsCtx: %v", err)
	}
	if len(vecs) != 3 || strings.Join(withCtx.seen, "|") != "a|b|c" {
		t.Fatalf("context path = %v / %d vectors", withCtx.seen, len(vecs))
	}

	plain := &plainStub{}
	if _, err := EmbedQueryCtx(ctx, plain, "alpha"); err != nil {
		t.Fatalf("EmbedQueryCtx fallback: %v", err)
	}
	if _, err := EmbedDocumentsCtx(ctx, plain, []string{"beta"}); err != nil {
		t.Fatalf("EmbedDocumentsCtx fallback: %v", err)
	}
	if strings.Join(plain.seen, "|") != "alpha|beta" {
		t.Fatalf("fallback seen = %v", plain.seen)
	}
}
