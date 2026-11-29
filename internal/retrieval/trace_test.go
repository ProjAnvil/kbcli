package retrieval

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/index"
)

// errSet stands in the table for "the stage carries an error, whichever".
var errSet = errors.New("an error, whichever")

// runNamed returns the one Run named name of res, and fails the test when
// there is not exactly one.
func runNamed(t *testing.T, res Result, name string) Run {
	t.Helper()
	var got []Run
	for _, r := range res.Runs {
		if r.Name == name {
			got = append(got, r)
		}
	}
	if len(got) != 1 {
		t.Fatalf("the result holds %d runs named %q, want exactly one; the runs are %+v", len(got), name, res.Runs)
	}
	return got[0]
}

// englishStore is a store over an English corpus that answers every query with
// one hit.
func englishStore() *fakeStore {
	return &fakeStore{
		chunks: []index.Chunk{mkChunk("a", "a.md", "the retry policy waits 200 milliseconds between attempts", 0)},
		hits:   []index.Hit{{Rank: 1, Score: 0.8, Chunk: mkChunk("a", "a.md", "the retry policy waits 200 milliseconds between attempts", 0)}},
		root:   "/kb",
		rev:    1,
	}
}

// chineseStore is englishStore over a Chinese corpus, so an English query and
// the knowledge base are not in the same language.
func chineseStore() *fakeStore {
	store := englishStore()
	store.chunks = []index.Chunk{mkChunk("a", "a.md", "重试策略 超时 退避 指数退避 最大重试次数", 0)}
	return store
}

// storeFailing is englishStore whose vector search fails with err.
func storeFailing(err error) *fakeStore {
	store := englishStore()
	store.err = err
	return store
}

// storeFailingOnly is englishStore whose vector search fails with err for each
// query in queries, and answers every other one as englishStore does.
func storeFailingOnly(err error, queries ...string) *fakeStore {
	store := storeFailing(err)
	store.failFor = make(map[string]bool, len(queries))
	for _, q := range queries {
		store.failFor[q] = true
	}
	return store
}

// condenseHistory is a history whose last user turn anchors a pronoun.
var condenseHistory = []Turn{{Role: "user", Content: "what is the retry policy?"}}

// TestRunReportsEachStage has one case per row of the stage table: what each
// stage was configured with, what it ran as, and whether it carries an error.
func TestRunReportsEachStage(t *testing.T) {
	storeDown := errors.New("store down")
	llmDown := errors.New("llm down")
	replies := func(out string) CompleteFunc {
		return func(context.Context, string, string) (string, error) { return out, nil }
	}
	fails := func(context.Context, string, string) (string, error) { return "", llmDown }
	answers := func(_ context.Context, system, user string) (string, error) { return user, nil }

	type want struct {
		stage, configured, ran string
		err                    error // nil, errSet, or the error the stage must wrap
	}
	tests := []struct {
		name     string
		settings func(*Settings)
		store    *fakeStore
		in       Input
		complete CompleteFunc
		want     want
		queried  []string // the queries the store must have been asked, in order
		quiet    []string // the stages that must carry no error: the failure is another stage's
	}{
		// condense
		{
			name:     "condense: the LLM rewrites",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory},
			complete: replies("kbcli retry policy rebuild"),
			want:     want{"condense", "on", "llm", nil},
		},
		{
			name:     "condense: the LLM fails and the rule rewrites",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory},
			complete: fails,
			want:     want{"condense", "on", "rule", llmDown},
		},
		{
			name:     "condense: the LLM passes and the rule rewrites",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory},
			complete: replies("PASS"),
			want:     want{"condense", "on", "rule", errSet},
		},
		{
			name:     "condense: no history",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"condense", "on", "not_needed", nil},
		},
		{
			name:     "condense: disabled",
			settings: func(s *Settings) { s.CondenseEnabled = false },
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory},
			complete: fails,
			want:     want{"condense", "off", "not_needed", nil},
		},
		{
			name:     "condense: quick",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory, Quick: true},
			complete: fails,
			want:     want{"condense", "on", "not_needed", nil},
		},
		{
			name:     "condense: no completion function",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "does it need a rebuild?", History: condenseHistory},
			complete: nil,
			want:     want{"condense", "on", "rule", errSet},
		},
		{
			name:     "condense: the LLM fails and nothing rewrites",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?", History: condenseHistory},
			complete: fails,
			want:     want{"condense", "on", "not_needed", llmDown},
		},

		// translation
		{
			name:     "translation: off",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOff },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"translation", "off", "disabled", nil},
		},
		{
			name:     "translation: the same language",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"translation", "auto", "same_language", nil},
		},
		{
			name:     "translation: on and the same language",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"translation", "on", "same_language", nil},
		},
		{
			name:     "translation: applied",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("重试策略是什么"),
			want:     want{"translation", "on", "applied", nil},
			queried:  []string{"重试策略是什么", "what is the retry policy?"},
		},
		{
			name:     "translation: the model fails",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"translation", "on", "skipped", llmDown},
		},
		{
			name:     "translation: the model returns nothing",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("  "),
			want:     want{"translation", "on", "skipped", errSet},
		},
		{
			name:     "translation: the model returns the query unchanged",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: answers,
			want:     want{"translation", "on", "same_language", nil},
			queried:  []string{"what is the retry policy?"},
		},
		{
			name:     "translation: no completion function",
			settings: func(s *Settings) { s.QueryTranslation = QueryTranslationOn },
			store:    chineseStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: nil,
			want:     want{"translation", "on", "skipped", errSet},
		},

		// transform
		{
			name:     "transform: none",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"transform", "none", "none", nil},
		},
		{
			name:     "transform: hyde runs",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("A passage about retry policies."),
			want:     want{"transform", "hyde", "hyde", nil},
			queried:  []string{"A passage about retry policies."},
		},
		{
			name:     "transform: the model fails",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"transform", "hyde", "none", llmDown},
			queried:  []string{"what is the retry policy?"},
		},
		{
			name:     "transform: the model returns nothing",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("  "),
			want:     want{"transform", "hyde", "none", errSet},
			queried:  []string{"what is the retry policy?"},
		},
		{
			name:     "transform: no completion function",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: nil,
			want:     want{"transform", "hyde", "none", errSet},
			queried:  []string{"what is the retry policy?"},
		},
		{
			name:     "transform: quick forces none",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?", Quick: true},
			complete: fails,
			want:     want{"transform", "none", "none", nil},
		},
		{
			name:     "transform: multi_query runs",
			settings: func(s *Settings) { s.QueryTransform = TransformMultiQuery },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("retry rules\nbackoff policy"),
			want:     want{"transform", "multi_query", "multi_query", nil},
			queried:  []string{"what is the retry policy?", "retry rules", "backoff policy"},
		},
		{
			name:     "transform: decomposition runs",
			settings: func(s *Settings) { s.QueryTransform = TransformDecomposition },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("how long does it wait?\nhow often does it retry?"),
			want:     want{"transform", "decomposition", "decomposition", nil},
			queried:  []string{"what is the retry policy?", "how long does it wait?", "how often does it retry?"},
		},
		{
			name:     "transform: step_back runs",
			settings: func(s *Settings) { s.QueryTransform = TransformStepBack },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("How do services recover from failures?"),
			want:     want{"transform", "step_back", "step_back", nil},
			queried:  []string{"How do services recover from failures?", "what is the retry policy?"},
		},

		// retrieval. A search that fails is the retrieval stage's failure and
		// no other's: the transform that made it reports none, with no error.
		{
			name:     "retrieval: hybrid",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			want:     want{"retrieval", "hybrid", "hybrid", nil},
		},
		{
			name:     "retrieval: vector",
			settings: func(s *Settings) { s.RetrievalMethod = RetrievalVector },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			want:     want{"retrieval", "vector", "vector", nil},
		},
		{
			name:     "retrieval: bm25",
			settings: func(s *Settings) { s.RetrievalMethod = RetrievalBM25 },
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			want:     want{"retrieval", "bm25", "bm25", nil},
		},
		{
			name:     "retrieval: the store fails",
			settings: func(*Settings) {},
			store:    storeFailing(storeDown),
			in:       Input{Query: "what is the retry policy?"},
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},
		{
			name:     "retrieval: the store fails what hyde would search",
			settings: func(s *Settings) { s.QueryTransform = TransformHyDE },
			store:    storeFailing(storeDown),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("A passage about retry policies."),
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},
		{
			name:     "retrieval: the store fails what multi_query would search",
			settings: func(s *Settings) { s.QueryTransform = TransformMultiQuery },
			store:    storeFailing(storeDown),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("retry rules\nbackoff policy"),
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},
		{
			name:     "retrieval: the store fails what decomposition would search",
			settings: func(s *Settings) { s.QueryTransform = TransformDecomposition },
			store:    storeFailing(storeDown),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("how long does it wait?\nhow often does it retry?"),
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},
		{
			name:     "retrieval: the store fails the question behind a step_back",
			settings: func(s *Settings) { s.QueryTransform = TransformStepBack },
			store:    storeFailing(storeDown),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("How do services recover from failures?"),
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},
		{
			// The step-back question is answered and the question itself
			// is not: the second search of the transform is the one that fails.
			name:     "retrieval: the store fails the question alone behind a step_back",
			settings: func(s *Settings) { s.QueryTransform = TransformStepBack },
			store:    storeFailingOnly(storeDown, "what is the retry policy?"),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("How do services recover from failures?"),
			want:     want{"retrieval", "hybrid", "hybrid", storeDown},
			quiet:    []string{"transform"},
		},

		// rerank
		{
			name:     "rerank: off",
			settings: func(*Settings) {},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			want:     want{"rerank", "off", "off", nil},
		},
		{
			name: "rerank: llm runs",
			settings: func(s *Settings) {
				s.RerankEnabled = true
				s.RerankType = RerankLLM
			},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: replies("1"),
			want:     want{"rerank", "llm", "llm", nil},
		},
		{
			name: "rerank: the model fails",
			settings: func(s *Settings) {
				s.RerankEnabled = true
				s.RerankType = RerankLLM
			},
			store:    englishStore(),
			in:       Input{Query: "what is the retry policy?"},
			complete: fails,
			want:     want{"rerank", "llm", "llm", llmDown},
		},
		{
			name: "rerank: local_maxsim without a token embedder",
			settings: func(s *Settings) {
				s.RerankEnabled = true
				s.RerankType = RerankLocalMaxSim
			},
			store: englishStore(),
			in:    Input{Query: "what is the retry policy?"},
			want:  want{"rerank", "local_maxsim", "local_maxsim", errSet},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultSettings()
			tt.settings(&cfg)
			r, err := New(Options{Settings: cfg, Store: tt.store, Complete: tt.complete})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			res, err := r.Run(context.Background(), cfg, tt.in)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Hits == nil {
				t.Fatalf("Run returned nil hits, want a slice")
			}

			// One record per stage, in the order the stages ran.
			var names []string
			for _, run := range res.Runs {
				names = append(names, run.Name)
			}
			if want := []string{"condense", "translation", "transform", "retrieval", "rerank"}; !slices.Equal(names, want) {
				t.Fatalf("the runs are named %v, want %v", names, want)
			}
			for _, run := range res.Runs {
				if run.Duration < 0 {
					t.Errorf("the %s run took a negative %s", run.Name, run.Duration)
				}
			}

			got := runNamed(t, res, tt.want.stage)
			if got.Configured != tt.want.configured || got.Ran != tt.want.ran {
				t.Errorf("the %s run is configured %q and ran %q, want %q and %q",
					got.Name, got.Configured, got.Ran, tt.want.configured, tt.want.ran)
			}
			switch tt.want.err {
			case nil:
				if got.Err != nil {
					t.Errorf("the %s run carries the error %v, want none", got.Name, got.Err)
				}
			case errSet:
				if got.Err == nil {
					t.Errorf("the %s run carries no error, want one", got.Name)
				}
			default:
				if !errors.Is(got.Err, tt.want.err) {
					t.Errorf("the %s run carries the error %v, want one that wraps %v", got.Name, got.Err, tt.want.err)
				}
			}
			for _, name := range tt.quiet {
				if run := runNamed(t, res, name); run.Err != nil {
					t.Errorf("the %s run carries the error %v, want none: the failure is the %s stage's", name, run.Err, tt.want.stage)
				}
			}

			if tt.queried != nil && !slices.Equal(tt.store.searchedQueries(), tt.queried) {
				t.Errorf("the store was asked for %q, want %q", tt.store.searchedQueries(), tt.queried)
			}
		})
	}
}

// TestRunReturnsTheCondenseMeta pins Result.Meta to the run it belongs to.
func TestRunReturnsTheCondenseMeta(t *testing.T) {
	// Result.Meta is this run's condense: what LastCondense reports after a
	// search with history, and no rewrite at all for a quick one.
	cfg := DefaultSettings()
	r, err := New(Options{Settings: cfg, Store: englishStore(), Complete: func(context.Context, string, string) (string, error) {
		return "kbcli retry policy rebuild", nil
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res, err := r.Run(context.Background(), cfg, Input{Query: "does it need a rebuild?", History: condenseHistory})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Meta.Applied || res.Meta.Method != "llm" || res.Meta.Rewritten != "kbcli retry policy rebuild" || res.Meta.Original != "does it need a rebuild?" {
		t.Errorf("Meta = %+v, want the LLM rewrite of the question", res.Meta)
	}
	res, err = r.Run(context.Background(), cfg, Input{Query: "what is the retry policy?", Quick: true})
	if err != nil {
		t.Fatalf("Run(quick): %v", err)
	}
	if res.Meta != (CondenseMeta{Original: "what is the retry policy?", QueryLang: KBLanguageEn, KBLang: KBLanguageEn}) {
		t.Errorf("Meta of a quick run = %+v, want no rewrite, the original question and the languages", res.Meta)
	}
}

// TestSearchMethodsReturnRunHits pins the three entry points to Run: each
// returns the hits Run returns for the same settings.
func TestSearchMethodsReturnRunHits(t *testing.T) {
	cfg := DefaultSettings()
	cfg.RerankEnabled = true
	cfg.RerankType = RerankLLM
	store := &fakeStore{
		chunks: []index.Chunk{mkChunk("a", "a.md", "A", 0), mkChunk("b", "b.md", "B", 1)},
		hits: []index.Hit{
			{Rank: 1, Score: 0.9, Chunk: mkChunk("a", "a.md", "A", 0)},
			{Rank: 2, Score: 0.8, Chunk: mkChunk("b", "b.md", "B", 1)},
		},
		root: "/kb",
		rev:  1,
	}
	r, err := New(Options{Settings: cfg, Store: store, Complete: func(context.Context, string, string) (string, error) {
		return "2, 1", nil
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const query = "does it need a rebuild?"
	// SearchQuick is the QuickRetriever extension, as before.
	quick, ok := r.(QuickRetriever)
	if !ok {
		t.Fatal("New returned a retriever without SearchQuick")
	}
	entryPoints := []struct {
		name string
		call func() ([]index.Hit, error)
		in   Input
	}{
		{"Search", func() ([]index.Hit, error) { return r.Search(context.Background(), query, 2) }, Input{Query: query, K: 2}},
		{"SearchWithHistory", func() ([]index.Hit, error) {
			return r.SearchWithHistory(context.Background(), query, 2, condenseHistory)
		}, Input{Query: query, K: 2, History: condenseHistory}},
		{"SearchQuick", func() ([]index.Hit, error) { return quick.SearchQuick(context.Background(), query, 2) }, Input{Query: query, K: 2, Quick: true}},
		{"Search with a zero k", func() ([]index.Hit, error) { return r.Search(context.Background(), query, 0) }, Input{Query: query}},
	}
	for _, entry := range entryPoints {
		t.Run(entry.name, func(t *testing.T) {
			want, err := r.Run(context.Background(), cfg, entry.in)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			got, err := entry.call()
			if err != nil {
				t.Fatalf("%s: %v", entry.name, err)
			}
			if !reflect.DeepEqual(got, want.Hits) {
				t.Errorf("%s returned %+v, want the hits Run returns: %+v", entry.name, got, want.Hits)
			}
			if len(got) == 0 || got[0].Chunk.ID != "b" {
				t.Errorf("%s returned %+v, want the LLM's order, which puts b first: the runs must go through the same pipeline", entry.name, got)
			}
		})
	}
}

// TestRunHonoursTheSettingsOfTheCall pins what TracedRetriever promises: one
// retriever serves any settings, so every setting Run is given is the one the
// run uses, not the ones the retriever was built with.
func TestRunHonoursTheSettingsOfTheCall(t *testing.T) {
	cfg := DefaultSettings()
	r, err := New(Options{Settings: cfg, Store: chineseStore(), Complete: func(context.Context, string, string) (string, error) {
		return "", errors.New("llm down")
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const query = "what is the retry policy?"

	// With the settings of the build the corpus reads as Chinese, so the
	// translation is attempted.
	res, err := r.Run(context.Background(), cfg, Input{Query: query})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := runNamed(t, res, "translation").Ran; got != "skipped" {
		t.Fatalf("with the built-with settings the translation ran %q, want skipped: the corpus is Chinese", got)
	}
	// A call that says the corpus is English needs no translation.
	english := cfg
	english.KBLanguage = KBLanguageEn
	res, err = r.Run(context.Background(), english, Input{Query: query})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := runNamed(t, res, "translation").Ran; got != "same_language" {
		t.Errorf("with KBLanguage en the translation ran %q, want same_language", got)
	}

	// The sparse index is built with the BM25 parameters of the call.
	tuned := cfg
	tuned.RetrievalMethod, tuned.BM25K1, tuned.BM25B = RetrievalBM25, 1.2, 0.5
	if _, err := r.Run(context.Background(), tuned, Input{Query: query}); err != nil {
		t.Fatalf("Run with tuned BM25: %v", err)
	}
	if idx := r.(*retriever).idx; idx.k1 != 1.2 || idx.b != 0.5 {
		t.Errorf("the sparse index was built with k1 %g and b %g, want the 1.2 and 0.5 of the call", idx.k1, idx.b)
	}
	// And with those of the next call.
	if _, err := r.Run(context.Background(), cfg, Input{Query: query}); err != nil {
		t.Fatalf("Run with the built-with BM25: %v", err)
	}
	if idx := r.(*retriever).idx; idx.k1 != cfg.BM25K1 || idx.b != cfg.BM25B {
		t.Errorf("the sparse index was built with k1 %g and b %g, want the %g and %g of the call", idx.k1, idx.b, cfg.BM25K1, cfg.BM25B)
	}
}
