package retrieval

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// multiSource is a Source whose vector lane is a controlled list of hits.
type multiSource struct {
	*fakeStore
	id  string
	emb embed.Embedder
}

func (s *multiSource) ID() string               { return s.id }
func (s *multiSource) Embedder() embed.Embedder { return s.emb }

func sourceHits(id string, n int) *multiSource {
	store := &fakeStore{}
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("doc-%02d.md", i)
		store.hits = append(store.hits, index.Hit{
			Rank: i, Score: 1 - float64(i)/100,
			Chunk: mkChunk(name, name, "body of "+id+"/"+name, i),
		})
	}
	return &multiSource{fakeStore: store, id: id}
}

func multiSettings(topK, candK int) Settings {
	s := DefaultSettings()
	s.TopK, s.CandidateK, s.BM25TopK = topK, candK, 0
	s.RetrievalMethod = RetrievalVector
	s.RerankTopN = 60
	s.CondenseEnabled = false
	s.QueryTranslation = QueryTranslationOff
	return s
}

// echoRanker is a completion function that keeps the reranker's own order.
func echoRanker(_ context.Context, system, _ string) (string, error) {
	if strings.HasPrefix(system, "Rank the numbered passages") {
		return "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40,41,42,43,44,45,46,47,48,49,50,51,52,53,54,55,56,57,58,59,60", nil
	}
	return "", nil
}

func TestOverTheCapFusesByRank(t *testing.T) {
	s := multiSettings(40, 40)
	s.RerankEnabled, s.RerankType = true, RerankLLM
	r, err := New(Options{Sources: []Source{sourceHits("a", 30), sourceHits("b", 30)}, Settings: s, Complete: echoRanker})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := r.Search(context.Background(), "query", 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 40 {
		t.Fatalf("search returned %d hits, want the candidate cap of 40", len(hits))
	}
	var a, b int
	for _, h := range hits {
		switch h.KB {
		case "a":
			a++
		case "b":
			b++
		}
		if h.KB == "" {
			t.Fatal("a hit from a multi-source search has no KB")
		}
	}
	if a == 0 || b == 0 {
		t.Fatalf("fused hits came from a=%d, b=%d; both sources must be present", a, b)
	}
}

func TestUnderTheCapKeepsEveryList(t *testing.T) {
	s := multiSettings(30, 40)
	s.RerankEnabled, s.RerankType = true, RerankLLM
	a, b := sourceHits("a", 10), sourceHits("b", 10)
	r, err := New(Options{Sources: []Source{a, b}, Settings: s, Complete: echoRanker})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := r.Search(context.Background(), "query", 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 20 {
		t.Fatalf("search returned %d hits, want both lists (20)", len(hits))
	}
	for i := 0; i < 10; i++ {
		if hits[i].KB != "a" || hits[10+i].KB != "b" {
			t.Fatalf("under the cap the lists must stay in source order: hit %d is %q", i, hits[i].KB)
		}
	}
}

func TestRerankOffRanksByTheFusionScore(t *testing.T) {
	s := multiSettings(10, 10)
	a, b := sourceHits("a", 3), sourceHits("b", 3)
	r, err := New(Options{Sources: []Source{a, b}, Settings: s})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := r.Search(context.Background(), "query", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := fuseRRF([][]index.Hit{stamped(a.hits, "a"), stamped(b.hits, "b")}, nil, defaultRRFK)
	if len(hits) != len(want) {
		t.Fatalf("search returned %d hits, want %d", len(hits), len(want))
	}
	for i := range want {
		if hits[i].KB != want[i].KB || hits[i].Chunk.ID != want[i].Chunk.ID {
			t.Fatalf("hit %d = %s/%s, want %s/%s (fuseRRF order)", i,
				hits[i].KB, hits[i].Chunk.ID, want[i].KB, want[i].Chunk.ID)
		}
	}
}

func stamped(hits []index.Hit, kb string) []index.Hit {
	out := make([]index.Hit, len(hits))
	copy(out, hits)
	for i := range out {
		out[i].KB = kb
	}
	return out
}

func TestTheRerankerRunsOnce(t *testing.T) {
	s := multiSettings(10, 40)
	s.RerankEnabled, s.RerankType = true, RerankLLM
	var prompts atomic.Int32
	complete := func(ctx context.Context, system, user string) (string, error) {
		if strings.HasPrefix(system, "Rank the numbered passages") {
			prompts.Add(1)
			return "1,2", nil
		}
		return "", nil
	}
	r, err := New(Options{Sources: []Source{sourceHits("a", 4), sourceHits("b", 4)}, Settings: s, Complete: complete})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), s, Input{Query: "query", K: 10}); err != nil {
		t.Fatal(err)
	}
	if got := prompts.Load(); got != 1 {
		t.Fatalf("the model saw %d rerank prompts, want exactly one", got)
	}
}

func TestCondenseRunsOnce(t *testing.T) {
	s := multiSettings(10, 40)
	s.CondenseEnabled = true
	var calls atomic.Int32
	complete := func(ctx context.Context, system, user string) (string, error) {
		calls.Add(1)
		return "standalone query", nil
	}
	sources := []Source{sourceHits("a", 2), sourceHits("b", 2), sourceHits("c", 2)}
	r, err := New(Options{Sources: sources, Settings: s, Complete: complete})
	if err != nil {
		t.Fatal(err)
	}
	history := []Turn{{Role: "user", Content: "what is the retry policy?"}}
	if _, err := r.Run(context.Background(), s, Input{Query: "what about it?", K: 10, History: history}); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("the model saw %d completion calls, want one condense call", got)
	}
}

func TestTranslationRunsPerLanguage(t *testing.T) {
	s := multiSettings(10, 40)
	s.QueryTranslation = QueryTranslationOn
	zh, en := chineseStore(), englishStore()
	zh.hits = []index.Hit{{Rank: 1, Score: 0.8, Chunk: mkChunk("z", "z.md", "重试策略", 0)}}
	en.hits = []index.Hit{{Rank: 1, Score: 0.7, Chunk: mkChunk("e", "e.md", "retry policy", 0)}}
	var translations atomic.Int32
	complete := func(ctx context.Context, system, user string) (string, error) {
		if strings.HasPrefix(system, "Translate the retrieval query") {
			translations.Add(1)
			return "重试", nil
		}
		return "", nil
	}
	r, err := New(Options{Sources: []Source{
		&multiSource{fakeStore: zh, id: "zh"}, &multiSource{fakeStore: en, id: "en"},
	}, Settings: s, Complete: complete})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), s, Input{Query: "retry policy", K: 10}); err != nil {
		t.Fatal(err)
	}
	if got := translations.Load(); got != 1 {
		t.Fatalf("the model saw %d translation calls, want one per language group", got)
	}
	if !containsQuery(zh.searchedQueries(), "重试") {
		t.Fatalf("the Chinese source was searched with %v, want the translated query", zh.searchedQueries())
	}
	if !containsQuery(en.searchedQueries(), "retry policy") {
		t.Fatalf("the English source was searched with %v, want the original query", en.searchedQueries())
	}
	if containsQuery(en.searchedQueries(), "重试") {
		t.Fatalf("the English source was searched with the translation: %v", en.searchedQueries())
	}
}

func containsQuery(queries []string, want string) bool {
	for _, q := range queries {
		if q == want {
			return true
		}
	}
	return false
}

func TestASmallKnowledgeBaseIsNotCrowdedOut(t *testing.T) {
	small, large := sourceHits("small", 1), sourceHits("large", 30)
	out := combineKBs([][]index.Hit{stamped(large.hits, "large"), stamped(small.hits, "small")}, 40, true)
	if len(out) == 0 {
		t.Fatal("fusion returned no hits")
	}
	var smallScore, largeScore float64
	for _, h := range out {
		switch h.KB {
		case "small":
			smallScore = h.Score
		case "large":
			if largeScore == 0 {
				largeScore = h.Score
			}
		}
	}
	if smallScore == 0 || smallScore != largeScore {
		t.Fatalf("the small KB's first hit scored %g and the large one's %g; rank fusion must give both the same weight", smallScore, largeScore)
	}
}

// countingEmbedder records the queries it embeds. It wraps the deterministic
// local embedder so vectors stay valid without a model download. version lets
// a test give two sources different retrieval domains; the query cache is
// keyed by that domain, so identical domains share one embedding.
type countingEmbedder struct {
	embed.Embedder
	version string
	mu      sync.Mutex
	queries []string
}

func (e *countingEmbedder) Version() string {
	if e.version != "" {
		return e.version
	}
	return e.Embedder.Version()
}

func (e *countingEmbedder) Embed(text string) ([]float32, error) {
	e.mu.Lock()
	e.queries = append(e.queries, text)
	e.mu.Unlock()
	return e.Embedder.Embed(text)
}

func (e *countingEmbedder) seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.queries...)
}

func embedSource(t *testing.T, id string, n int) (*multiSource, *countingEmbedder) {
	t.Helper()
	local, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	counter := &countingEmbedder{Embedder: local, version: "domain-" + id}
	src := sourceHits(id, n)
	src.emb = counter
	for i := range src.hits {
		vec, err := local.Embed(src.hits[i].Chunk.Text)
		if err != nil {
			t.Fatal(err)
		}
		src.hits[i].Chunk.Vector = vec
		chunk := src.hits[i].Chunk
		chunk.Vector = vec
		src.chunks = append(src.chunks, chunk)
	}
	return src, counter
}

// Two sources with different retrieval domains each embed the query with
// their own embedder. The cache must not collapse distinct domains.
func TestEachSourceEmbedsWithItsOwnEmbedder(t *testing.T) {
	s := multiSettings(10, 20)
	a, ea := embedSource(t, "a", 2)
	b, eb := embedSource(t, "b", 2)
	r, err := New(Options{Sources: []Source{a, b}, Settings: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Search(context.Background(), "shared query", 10); err != nil {
		t.Fatal(err)
	}
	qa, qb := ea.seen(), eb.seen()
	if len(qa) != 1 || qa[0] != "shared query" || len(qb) != 1 || qb[0] != "shared query" {
		t.Fatalf("query embeds = a:%v b:%v, want one embed of the query by each source", qa, qb)
	}
}

// Two knowledge bases in one retrieval domain embed the query once. The
// request-scoped cache exists so a remote endpoint is not called once per KB.
func TestQueryCacheEmbedsOncePerDomain(t *testing.T) {
	s := multiSettings(10, 20)
	a, ea := embedSource(t, "a", 2)
	b, eb := embedSource(t, "b", 2)
	ea.version, eb.version = "shared-domain", "shared-domain"
	r, err := New(Options{Sources: []Source{a, b}, Settings: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Search(context.Background(), "shared query", 10); err != nil {
		t.Fatal(err)
	}
	total := len(ea.seen()) + len(eb.seen())
	if total != 1 {
		t.Fatalf("shared-domain query embeds = %d (a:%v b:%v), want 1", total, ea.seen(), eb.seen())
	}
	// A second search gets a fresh cache, so it embeds again.
	if _, err := r.Search(context.Background(), "shared query", 10); err != nil {
		t.Fatal(err)
	}
	if total = len(ea.seen()) + len(eb.seen()); total != 2 {
		t.Fatalf("two searches embedded %d times, want 2: each Run owns its cache", total)
	}
}

func TestSingleSourceRunIsUnchanged(t *testing.T) {
	s := multiSettings(6, 20)
	store := englishStore()
	direct, err := New(Options{Settings: s, Sources: []Source{Single(store)}})
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := New(Options{Settings: s, Sources: []Source{Single(store)}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		q := "query " + strconv.Itoa(i)
		want, err := direct.Search(context.Background(), q, 6)
		if err != nil {
			t.Fatal(err)
		}
		got, err := wrapped.Search(context.Background(), q, 6)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) || (len(got) > 0 && (got[0].Chunk.ID != want[0].Chunk.ID || got[0].Score != want[0].Score)) {
			t.Fatalf("query %q: Single wrapper changed the single-source result: %+v vs %+v", q, got, want)
		}
	}
}

// slowSource counts how many searches are in flight at once.
type slowSource struct {
	*multiSource
	active    *atomic.Int32
	peak      *atomic.Int32
	releaseCh chan struct{}
}

func (s *slowSource) Search(q string, k int) ([]index.Hit, error) {
	now := s.active.Add(1)
	for {
		old := s.peak.Load()
		if now <= old || s.peak.CompareAndSwap(old, now) {
			break
		}
	}
	defer s.active.Add(-1)
	<-s.releaseCh
	return s.multiSource.Search(q, k)
}

func TestFanOutIsBounded(t *testing.T) {
	s := multiSettings(10, 20)
	s.Workers = 2
	var active, peak atomic.Int32
	release := make(chan struct{})
	sources := make([]Source, 0, 5)
	for i := 0; i < 5; i++ {
		sources = append(sources, &slowSource{
			multiSource: sourceHits("s"+strconv.Itoa(i), 1),
			active:      &active, peak: &peak, releaseCh: release,
		})
	}
	r, err := New(Options{Sources: sources, Settings: s})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Search(context.Background(), "query", 10)
		done <- err
	}()
	deadline := time.After(2 * time.Second)
	for peak.Load() < 2 {
		select {
		case <-deadline:
			t.Fatal("two sources never started their searches")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := peak.Load(); got > 2 {
		t.Fatalf("fan-out reached %d concurrent searches, want at most 2", got)
	}
}
