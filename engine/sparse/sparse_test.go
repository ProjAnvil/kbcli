package sparse

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func TestAddDoesNotMutateTheReceiver(t *testing.T) {
	ix := New().Add([]string{"alpha beta", "beta gamma"})
	want := ix.Search(nil, 2, 5, "beta", 2, 1.5, 0.75)
	next := ix.Add([]string{"delta beta"})
	got := ix.Search(nil, 2, 5, "beta", 2, 1.5, 0.75)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Add mutated the receiver: got %v, want %v", got, want)
	}
	if len(next.Search(nil, 3, 8, "delta", 2, 1.5, 0.75)) == 0 {
		t.Fatal("the index returned by Add does not hold the new document")
	}
	if same := ix.Add(nil); same != ix {
		t.Fatal("Add of no texts did not return the receiver")
	}
}

func TestSearchEqualsRebuild(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	texts := []string{
		"alpha beta gamma",
		"beta beta delta",
		"token expire after one hour",
		"向量检索与 BM25",
		"the client retries requests with exponential backoff",
	}
	var ix *Index = New()
	liveTexts := make([]string, 0, len(texts))
	removed := make([]bool, 0, len(texts))
	totalLen := 0
	for step := 0; step < 200; step++ {
		switch {
		case len(liveTexts) == 0 || (len(liveTexts) < len(texts) && rng.Intn(3) == 0):
			text := texts[rng.Intn(len(texts))]
			ix = ix.Add([]string{text})
			removed = append(removed, false)
			liveTexts = append(liveTexts, text)
			totalLen += len(Tokenize(text))
		default:
			doc := rng.Intn(len(removed))
			if removed[doc] {
				continue
			}
			removed[doc] = true
			totalLen -= len(Tokenize(liveTexts[doc]))
			liveTexts[doc] = ""
		}
		live := len(liveTexts)
		for _, query := range []string{"beta", "expire token", "向量 检索", "no-such-term"} {
			got := ix.Search(removed, live, totalLen, query, 4, 1.5, 0.75)
			fresh := New()
			var freshRemoved []bool
			freshTotal := 0
			for _, text := range liveTexts {
				if text == "" {
					continue
				}
				fresh = fresh.Add([]string{text})
				freshRemoved = append(freshRemoved, false)
				freshTotal += len(Tokenize(text))
			}
			want := fresh.Search(freshRemoved, len(freshRemoved), freshTotal, query, 4, 1.5, 0.75)
			if len(got) != len(want) {
				t.Fatalf("step %d query %q: %d hits, want %d", step, query, len(got), len(want))
			}
			for i := range got {
				// Removed slots stay in the lineage, so a rebuilt index has
				// denser document numbers: compare by score and live text.
				gotText := liveTexts[got[i].Doc]
				if gotText == "" || got[i].Score != want[i].Score {
					t.Fatalf("step %d query %q hit %d = (%q, %v), want score %v",
						step, query, i, gotText, got[i].Score, want[i].Score)
				}
			}
		}
	}
}

func TestBM25RanksLexicalMatch(t *testing.T) {
	ix := New().Add([]string{
		"the client retries requests with exponential backoff",
		"tokens expire after one hour and must be refreshed",
		"caching layer stores compiled templates on disk",
	})
	hits := ix.Search([]bool{false, false, false}, 3, 18, "exponential backoff retry", 3, 1.5, 0.75)
	if len(hits) == 0 {
		t.Fatal("BM25 returned no hits")
	}
	if hits[0].Doc != 0 {
		t.Fatalf("BM25 top hit = %d, want 0", hits[0].Doc)
	}
	if hits[0].Score <= 0 || hits[0].Score > 1 {
		t.Fatalf("BM25 score = %f, want (0,1]", hits[0].Score)
	}
	empty := New().Search(nil, 0, 0, "anything", 3, 1.5, 0.75)
	if empty == nil || len(empty) != 0 {
		t.Fatal("empty corpus must return a non-nil empty slice")
	}
}

func TestDFCountsLiveDocumentsOnly(t *testing.T) {
	ix := New().Add([]string{"beta", "beta", "beta"})
	removed := []bool{false, true, true}
	full := ix.Search([]bool{false, false, false}, 3, 3, "beta", 3, 1.5, 0.75)
	live := ix.Search(removed, 1, 1, "beta", 3, 1.5, 0.75)
	if len(full) != 3 || len(live) != 1 {
		t.Fatalf("hits: all %d, live %d", len(full), len(live))
	}
	if live[0].Score != 1 {
		t.Fatalf("the only live document should score 1, got %v", live[0].Score)
	}
	if full[0].Score != 1 {
		t.Fatalf("all-live top score = %v, want 1", full[0].Score)
	}
}

func TestTokenizeIsUnchanged(t *testing.T) {
	got := strings.Join(Tokenize("Hello WORLD 42!"), "|")
	if !strings.Contains(got, "hello") || !strings.Contains(got, "world") || !strings.Contains(got, "42") {
		t.Fatalf("ASCII tokenization = %q", got)
	}
	joined := strings.Join(Tokenize("向量检索"), "|")
	for _, want := range []string{"向量检索", "向", "量", "检", "索", "向量", "量检", "检索"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("CJK tokenization %q missing %q", joined, want)
		}
	}
	if a, b := Tokenize("Retry Backoff"), Tokenize("Retry Backoff"); !reflect.DeepEqual(a, b) {
		t.Fatal("tokenize is not deterministic")
	}
	if got := Tokenize(""); len(got) != 0 {
		t.Fatalf("empty text produced %d tokens", len(got))
	}
}
