package engine

import "sync"

// key is how the ledger tells two entries apart: a chunk's ID is unique inside
// a knowledge base only, so the knowledge base is part of the identity.
type key struct{ KB, ChunkID string }

// Ledger is a per-turn citation ledger: several searches in one turn keep
// [n] stable, so that a [n] in an answer always refers to the same chunk.
// Entries are keyed by (Hit.KB, Hit.ChunkID): the first hit registered under a
// key gets the next number and keeps it, and every later hit under the same
// key gets that number. The numbers start at 1.
//
// A Ledger is safe for use by several goroutines at once. NewLedger makes one
// ready for use, and so is the zero Ledger.
type Ledger struct {
	mu      sync.Mutex
	order   []Hit
	numbers map[key]int
}

// NewLedger returns an empty ledger.
func NewLedger() *Ledger {
	return &Ledger{numbers: make(map[key]int)}
}

// Register gives a number to every hit it has not seen and returns the numbers
// of hits, in their order, and a copy of every entry of the ledger in the
// order they were first registered. The first hit registered under a key is
// the entry: a later hit under the same key, with another rank or text, gets
// the number and changes nothing. Both slices are the caller's to change.
func (l *Ledger) Register(hits []Hit) (numbers []int, all []Hit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.numbers == nil {
		l.numbers = make(map[key]int)
	}
	numbers = make([]int, len(hits))
	for i, h := range hits {
		k := key{KB: h.KB, ChunkID: h.ChunkID}
		n, ok := l.numbers[k]
		if !ok {
			l.order = append(l.order, h)
			n = len(l.order)
			l.numbers[k] = n
		}
		numbers[i] = n
	}
	all = make([]Hit, len(l.order))
	copy(all, l.order)
	return numbers, all
}
