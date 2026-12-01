package retrieval

import (
	"context"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/index"
)

func TestTextLanguage(t *testing.T) {
	if got := textLanguage("What is the retry policy?"); got != KBLanguageEn {
		t.Fatalf("english = %q", got)
	}
	if got := textLanguage("重试策略是什么？"); got != KBLanguageZh {
		t.Fatalf("chinese = %q", got)
	}
	if got := textLanguage("123?"); got != "" {
		t.Fatalf("no-letter = %q", got)
	}
}

func TestQuickSearchStillTranslates(t *testing.T) {
	cfg := DefaultSettings()
	cfg.QueryTranslation = QueryTranslationOn
	cfg.RerankEnabled = false
	store := &fakeStore{
		chunks: []index.Chunk{{Body: "系统设计面试沟通策略", Metadata: map[string]string{"language": "en"}}},
		hits:   []index.Hit{{Rank: 1, Chunk: index.Chunk{ID: "a", Body: "hit"}}},
		root:   "/kb",
		rev:    1,
	}
	complete := func(_ context.Context, _, _ string) (string, error) {
		return "system design interview", nil
	}
	r, err := newRetriever(Options{Settings: cfg, Sources: []Source{Single(store)}, Complete: complete})
	if err != nil {
		t.Fatal(err)
	}
	quick, ok := r.(QuickRetriever)
	if !ok {
		t.Fatal("retriever lacks QuickRetriever")
	}
	if _, err := quick.SearchQuick(context.Background(), "什么是系统设计", 3); err != nil {
		t.Fatal(err)
	}
	queries := store.searchedQueries()
	translated := false
	for _, q := range queries {
		if q == "system design interview" {
			translated = true
		}
	}
	if !translated {
		t.Fatalf("quick search queries = %v, want translated query", queries)
	}
	reporter, ok := r.(CondenseReporter)
	if !ok {
		t.Fatal("retriever lacks CondenseReporter")
	}
	if meta := reporter.LastCondense(); !meta.Translated || meta.SearchQuery != "system design interview" {
		t.Fatalf("translation meta = %+v", meta)
	}
}

func TestTranslateQueryPreservesLiteral(t *testing.T) {
	var gotSystem, gotUser string
	complete := func(_ context.Context, system, user string) (string, error) {
		gotSystem, gotUser = system, user
		return "retry policy RETRY_TIMEOUT_MS", nil
	}
	out, err := translateQuery(context.Background(), "重试策略 RETRY_TIMEOUT_MS", KBLanguageZh, KBLanguageEn, complete)
	if err != nil {
		t.Fatal(err)
	}
	if out != "retry policy RETRY_TIMEOUT_MS" {
		t.Fatalf("translation = %q", out)
	}
	if !strings.Contains(gotSystem, "Preserve product names") || gotUser != "重试策略 RETRY_TIMEOUT_MS" {
		t.Fatalf("prompt = %q / %q", gotSystem, gotUser)
	}
}
