package agent

import (
	"sync"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// citationLedger assigns every chunk discovered during one answer a stable
// 1-based [n] number. The grounded prompt and the kb_search tool share the
// ledger, so a follow-up lookup cannot silently renumber the evidence the
// model already cited. The TUI sink is published in ledger order, which keeps
// the visible evidence pane aligned with the numbers in the answer.
//
// An answer resets its ledger when it begins: each answer builds a fresh
// prompt, so numbers must start at 1 again instead of growing forever.
type citationLedger struct {
	mu      sync.Mutex
	order   []index.Hit
	numbers map[string]int
}

// ledgerKey is the identity of a passage: a chunk ID is unique only inside
// its knowledge base, so README.md in two bases must get two numbers.
func ledgerKey(h index.Hit) string {
	return h.KB + "\x00" + h.Chunk.ID
}

func newCitationLedger() *citationLedger {
	return &citationLedger{numbers: make(map[string]int)}
}

// Reset starts a new answer.
func (l *citationLedger) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.order = nil
	l.numbers = make(map[string]int)
}

// Register assigns numbers to hits and returns the numbers in input order
// plus a defensive copy of the full ordered evidence list.
func (l *citationLedger) Register(hits []index.Hit) ([]int, []index.Hit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]int, len(hits))
	for i, h := range hits {
		id := ledgerKey(h)
		n, ok := l.numbers[id]
		if !ok {
			l.order = append(l.order, h)
			n = len(l.order)
			l.numbers[id] = n
		}
		out[i] = n
	}
	all := make([]index.Hit, len(l.order))
	copy(all, l.order)
	return out, all
}

// sequentialNumbers numbers hits in order from 1: how the extractive
// fallback cites its evidence, where no ledger applies.
func sequentialNumbers(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i + 1
	}
	return out
}
