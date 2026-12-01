package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
	enginetest "github.com/ProjAnvil/kbcli/engine/internal/testmodel"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// strictReq is a SearchRequest under PolicyStrict with every other field at
// its default. It is the strict twin of lenient in search_test.go.
func strictReq(kb KB, query string) SearchRequest {
	req := lenient(kb, query)
	req.Policy = PolicyStrict
	return req
}

// assertNoSearchOutcome fails unless out is the zero value: a failed strict
// search returns no hits, no index reports and no stage reports.
func assertNoSearchOutcome(t *testing.T, out SearchOutcome) {
	t.Helper()
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Fatalf("Search returned %+v with its error, want no outcome", out)
	}
}

// chineseDocs is an all-Chinese knowledge base, so an English question is
// translated before the lexical lane runs.
func chineseDocs(t *testing.T) string {
	t.Helper()
	return realPath(t, docsDir(t, t.TempDir(), map[string]string{
		"zh.md": "# 重试\n\n重试策略在两次尝试之间等待二百毫秒。\n",
	}))
}

const (
	condensePrompt    = "Judge whether the current question"
	translationPrompt = "Translate the retrieval query into"
	transformPrompt   = "Write a short passage that would answer the question"
	rerankPrompt      = "Rank the numbered passages by relevance"
)

var policyBoom = errors.New("enginetest: injected policy fault")

func TestStrictSearchFailsOnCondenseRule(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := strictReq(kb, "does it need a rebuild?")
	req.History = searchHistory
	req.Model = enginetest.NewModel().On(condensePrompt, enginetest.Script{Err: policyBoom})
	out, err := e.Search(context.Background(), req)
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageCondense {
		t.Errorf("Search returned %v, want the condense stage named", err)
	}
}

func TestStrictSearchFailsOnTranslationSkipped(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: chineseDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := strictReq(kb, "retry policy between attempts")
	req.Model = enginetest.NewModel().On(translationPrompt, enginetest.Script{Err: policyBoom})
	out, err := e.Search(context.Background(), req)
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageTranslation {
		t.Errorf("Search returned %v, want the translation stage named", err)
	}
}

func TestStrictSearchFailsOnTransformFallback(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := strictReq(kb, "retry policy between attempts")
	req.Options.QueryTransform = TransformHyDE
	req.Model = enginetest.NewModel().On(transformPrompt, enginetest.Script{Err: policyBoom})
	out, err := e.Search(context.Background(), req)
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageTransform {
		t.Errorf("Search returned %v, want the transform stage named", err)
	}
}

func TestStrictSearchFailsOnRerankFallback(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := strictReq(kb, "retry policy between attempts")
	req.Profile = ProfileCustom
	req.Options.RerankEnabled, req.Options.RerankType = true, RerankLLM
	req.Model = enginetest.NewModel().On(rerankPrompt, enginetest.Script{Err: policyBoom})
	out, err := e.Search(context.Background(), req)
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeStageFailed, "")
	if got.Stage != StageRerank {
		t.Errorf("Search returned %v, want the rerank stage named", err)
	}
}

func TestStrictSearchFailsOnStaleIngestSettings(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := e.Index(context.Background(), kb, IndexOptions{Ingest: &IngestOptions{ChunkSize: 1000}, SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with a chunk size of 1000: %v", err)
	}

	out, err := e.Search(context.Background(), strictReq(kb, "retry policy"))
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeIndexIncompatible, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
}

func TestStrictSearchIgnoresADifferentEmbedder(t *testing.T) {
	stubNeuralLoader(t)
	kb := KB{ID: kbID, Root: searchDocs(t)}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(context.Background(), kb, IndexOptions{
		Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "acme/x", SourceTag: "v1",
	}, nil); err != nil {
		t.Fatalf("Index with the neural fake: %v", err)
	}
	// A fresh engine has no memory of acme/x: only the file records it.
	e := mustOpen(t, Options{})
	out, err := e.Search(context.Background(), strictReq(kb, "retry policy backoff"))
	if err != nil {
		t.Fatalf("strict Search over a file built by another embedder: %v, want no error (ruling 3)", err)
	}
	if len(out.Hits) == 0 {
		t.Fatal("strict Search returned no hits over a file built by another embedder")
	}
}

func TestStrictSearchZeroHitsIsANormalReturn(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), nil))
	kb := KB{ID: kbID, Root: root}
	if err := index.New(newTrackedEmbedder(), root).Save(indexPath(root)); err != nil {
		t.Fatalf("write an empty index: %v", err)
	}

	out, err := e.Search(context.Background(), strictReq(kb, "anything at all"))
	if err != nil {
		t.Fatalf("strict Search over an empty index: %v, want no error (ruling 1)", err)
	}
	if len(out.Hits) != 0 {
		t.Errorf("strict Search returned %d hits from an empty index, want none", len(out.Hits))
	}
	if len(out.KBs) != 1 || out.KBs[0].Chunks != 0 {
		t.Errorf("strict Search named %+v, want the one empty index", out.KBs)
	}
}

func TestStrictSearchWithoutModelFailsWhenTheStageNeedsIt(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := strictReq(kb, "does it need a rebuild?")
	req.History = searchHistory // no Model: condense must fall back to its rule
	out, err := e.Search(context.Background(), req)
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeModelRequired, "")
	if got.Stage != StageCondense {
		t.Errorf("Search returned %v, want MODEL_REQUIRED in the condense stage", err)
	}
}

func TestStrictSearchSucceedsWhenEveryStageRan(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	out, err := e.Search(context.Background(), strictReq(kb, "retry policy between attempts"))
	if err != nil {
		t.Fatalf("strict Search with no fallback: %v, want no error", err)
	}
	if len(out.Hits) == 0 {
		t.Fatal("strict Search with no fallback returned no hits")
	}
	// not_needed and same_language are outcomes, not fallbacks.
	if condense := stageNamed(t, out.Stages, StageCondense); condense.Ran != "not_needed" {
		t.Errorf("the condense stage ran %q, want not_needed", condense.Ran)
	}
	if translation := stageNamed(t, out.Stages, StageTranslation); translation.Ran != "same_language" {
		t.Errorf("the translation stage ran %q, want same_language", translation.Ran)
	}
}

func TestLenientSearchIsUnchangedByReports(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := lenient(kb, "does it need a rebuild?")
	req.History = searchHistory
	req.Model = enginetest.NewModel().On(condensePrompt, enginetest.Script{Err: policyBoom})
	out := mustSearch(t, e, req)
	if len(out.Hits) == 0 {
		t.Fatal("lenient Search returned no hits: the report must not change the answer")
	}
	condense := stageNamed(t, out.Stages, StageCondense)
	if condense.Ran != "rule" || condense.Err == nil || !errors.Is(condense.Err, policyBoom) {
		t.Errorf("the condense stage is %+v, want rule with the model's error", condense)
	}
}

func TestStrictSearchErrorPicksTheFirstFailingStage(t *testing.T) {
	runs := []retrieval.Run{
		{Name: "condense", Configured: "on", Ran: "llm"},
		{Name: "translation", Configured: "auto", Ran: "skipped", Err: policyBoom},
		{Name: "transform", Configured: "hyde", Ran: "none", Err: policyBoom},
		{Name: "retrieval", Configured: "hybrid", Ran: "hybrid", Err: policyBoom},
		{Name: "rerank", Configured: "llm", Ran: "llm", Err: policyBoom},
	}
	got := strictSearchError(runs, false)
	if got == nil || got.Code != CodeStageFailed || got.Stage != StageTranslation {
		t.Errorf("strictSearchError = %v, want STAGE_FAILED in translation: the first failing stage", got)
	}
	if got := strictSearchError(runs, true); got == nil || got.Code != CodeModelRequired || got.Stage != StageTranslation {
		t.Errorf("strictSearchError with no model = %v, want MODEL_REQUIRED in translation", got)
	}
	if got := strictSearchError(nil, false); got != nil {
		t.Errorf("strictSearchError with no runs = %v, want nil", got)
	}
}
