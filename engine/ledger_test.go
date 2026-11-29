package engine

import (
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
)

// ledgerHit is a hit of knowledge base kb whose chunk ID is "chunk" in each
// knowledge base, so two of them are the same entry only when they share kb.
// n is its rank in the list it came in.
func ledgerHit(kb string, n int) Hit {
	return Hit{KB: kb, ChunkID: "chunk", Rank: n, Text: "the passage"}
}

func TestLedgerKeysOnKBAndChunkID(t *testing.T) {
	l := NewLedger()
	// The same chunk ID in two knowledge bases is two entries.
	numbers, all := l.Register([]Hit{ledgerHit("a", 1), ledgerHit("b", 2)})
	if want := []int{1, 2}; !slices.Equal(numbers, want) {
		t.Errorf("the first Register returned the numbers %v, want %v: a chunk ID is unique inside a knowledge base, not across them", numbers, want)
	}
	if want := []Hit{ledgerHit("a", 1), ledgerHit("b", 2)}; !reflect.DeepEqual(all, want) {
		t.Errorf("the ledger holds %+v, want %+v in the order of registration", all, want)
	}

	// The same entry again keeps its number, whatever its rank now is, and the
	// ledger keeps the hit it saw first.
	numbers, all = l.Register([]Hit{ledgerHit("b", 1), ledgerHit("a", 2)})
	if want := []int{2, 1}; !slices.Equal(numbers, want) {
		t.Errorf("the second Register returned the numbers %v, want %v: an entry keeps the number it was first given", numbers, want)
	}
	if len(all) != 2 || all[0] != ledgerHit("a", 1) || all[1] != ledgerHit("b", 2) {
		t.Errorf("the ledger holds %+v after registering two known ones, want the two as first registered", all)
	}

	// A new entry takes the next number, after every earlier one.
	numbers, _ = l.Register([]Hit{ledgerHit("a", 1), ledgerHit("c", 3)})
	if want := []int{1, 3}; !slices.Equal(numbers, want) {
		t.Errorf("the third Register returned the numbers %v, want %v", numbers, want)
	}
}

func TestLedgerRegisterIsStable(t *testing.T) {
	l := NewLedger()
	hits := []Hit{{KB: "docs", ChunkID: "retry", Rank: 1}, {KB: "docs", ChunkID: "backoff", Rank: 2}, {KB: "rp-RP0001", ChunkID: "p-7", Rank: 3}}
	first, _ := l.Register(hits)
	if want := []int{1, 2, 3}; !slices.Equal(first, want) {
		t.Fatalf("the first Register returned %v, want %v", first, want)
	}
	for n := 2; n <= 3; n++ {
		again, _ := l.Register(hits)
		if !slices.Equal(again, first) {
			t.Fatalf("Register call %d returned %v, want %v: the numbers of a turn do not move", n, again, first)
		}
	}
	// The same chunks in another order, as a second search may rank them,
	// keep their numbers.
	again, _ := l.Register([]Hit{hits[2], hits[0]})
	if want := []int{3, 1}; !slices.Equal(again, want) {
		t.Errorf("a second search's hits %v got the numbers %v, want %v", []string{"rp-RP0001/p-7", "docs/retry"}, again, want)
	}

	// What Register hands back is the caller's to change.
	_, all := l.Register(nil)
	if len(all) != 3 {
		t.Fatalf("the ledger holds %d entries, want 3", len(all))
	}
	all[0] = Hit{}
	if _, again := l.Register(nil); again[0] != hits[0] {
		t.Errorf("a change to a returned list reached the ledger: %+v", again[0])
	}
}

func TestLedgerRegisterReturnsEmptySlicesForNoHits(t *testing.T) {
	numbers, all := NewLedger().Register(nil)
	if numbers == nil || len(numbers) != 0 {
		t.Errorf("Register(nil) returned the numbers %v, want an empty slice", numbers)
	}
	if all == nil || len(all) != 0 {
		t.Errorf("a new ledger holds %v, want an empty slice", all)
	}
}

func TestLedgerIsSafeForConcurrentUse(t *testing.T) {
	// Several searches of one turn may register at once. Every entry gets one
	// number of its own, and the numbers run 1..N with no gap.
	l := NewLedger()
	const callers, each = 8, 20
	var wg sync.WaitGroup
	numbers := make(chan int, callers*each)
	for c := 0; c < callers; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			hits := make([]Hit, each)
			for i := range hits {
				hits[i] = Hit{KB: strconv.Itoa(c), ChunkID: "chunk-" + strconv.Itoa(i)}
			}
			got, _ := l.Register(hits)
			for _, n := range got {
				numbers <- n
			}
		}(c)
	}
	wg.Wait()
	close(numbers)
	var got []int
	for n := range numbers {
		got = append(got, n)
	}
	slices.Sort(got)
	if len(got) != callers*each {
		t.Fatalf("%d numbers were handed out, want %d", len(got), callers*each)
	}
	for i, n := range got {
		if n != i+1 {
			t.Fatalf("the numbers are %v, want 1..%d with each once", got, callers*each)
		}
	}
	if _, all := l.Register(nil); len(all) != callers*each {
		t.Errorf("the ledger holds %d entries, want %d", len(all), callers*each)
	}
}
