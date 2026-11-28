package tui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ProjAnvil/kbcli/internal/scan"
)

// staleModel returns a chat model whose settings banner reports one stale
// field, the state a real rebuild is expected to clear.
func staleModel(t *testing.T, opts Options) *model {
	t.Helper()
	m := testModel(t, opts)
	m.reindexRequired = true
	m.reindexChanged = []string{"chunk_size"}
	m.info.IndexStale = true
	m.info.StaleFields = []string{"chunk_size"}
	return m
}

// checkStaleBanner reports every banner field that no longer holds the state
// staleModel set up.
func checkStaleBanner(t *testing.T, m *model) {
	t.Helper()
	if !m.reindexRequired {
		t.Error("reindexRequired was cleared")
	}
	if !m.info.IndexStale {
		t.Error("info.IndexStale was cleared")
	}
	if !slices.Equal(m.reindexChanged, []string{"chunk_size"}) {
		t.Errorf("reindexChanged = %v, want [chunk_size]", m.reindexChanged)
	}
	if !slices.Equal(m.info.StaleFields, []string{"chunk_size"}) {
		t.Errorf("info.StaleFields = %v, want [chunk_size]", m.info.StaleFields)
	}
}

// indexRunner returns the last cmd of a startIndex batch: the one that
// actually invokes RunIndex.
func indexRunner(t *testing.T, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("startIndex cmd = %T, want tea.BatchMsg", msg)
	}
	if len(batch) == 0 {
		t.Fatal("empty index batch")
	}
	return batch[len(batch)-1]
}

func TestReindexZeroChunksKeepsStaleBanner(t *testing.T) {
	opts := baseOpts()
	opts.ReindexWithProgress = func(func(IndexProgress)) (int, error) { return 0, nil }
	m := staleModel(t, opts)

	done := reindexRunner(t, m.startReindex(screenChat))().(reindexDoneMsg)
	if done.n != 0 || done.err != nil {
		t.Fatalf("reindex done message = %+v, want 0 chunks and no error", done)
	}
	got, _ := m.Update(done)
	m = got.(*model)

	// No file was written and the old index stays loaded, so the banner must
	// still describe that index. Every check reports, so one run shows the
	// whole picture.
	checkStaleBanner(t, m)
	if !chatHas(m, "no index written") {
		t.Errorf("chat does not say that no index was written: %q", chatTexts(m))
	}
	if chatHas(m, "Reindex done: 0 chunks") {
		t.Errorf("a zero-chunk reindex claims it is done: %q", chatTexts(m))
	}
}

func TestReindexWithChunksClearsStaleBanner(t *testing.T) {
	opts := baseOpts()
	opts.ReindexWithProgress = func(func(IndexProgress)) (int, error) { return 5, nil }
	m := staleModel(t, opts)

	done := reindexRunner(t, m.startReindex(screenChat))().(reindexDoneMsg)
	if done.n != 5 || done.err != nil {
		t.Fatalf("reindex done message = %+v, want 5 chunks and no error", done)
	}
	got, _ := m.Update(done)
	m = got.(*model)

	if m.reindexRequired || m.info.IndexStale || len(m.reindexChanged) != 0 || len(m.info.StaleFields) != 0 {
		t.Fatalf("a real rebuild must clear the banner: reindexRequired = %v, IndexStale = %v, reindexChanged = %v, StaleFields = %v",
			m.reindexRequired, m.info.IndexStale, m.reindexChanged, m.info.StaleFields)
	}
	if !chatHas(m, "Reindex done: 5 chunks") {
		t.Fatalf("completion status was not appended to chat: %q", chatTexts(m))
	}
}

func TestIndexZeroChunksSaysNothingWritten(t *testing.T) {
	opts, _ := confirmOpts(scan.RiskOK, nil)
	opts.RunIndex = func(string, func(IndexProgress)) (int, error) { return 0, nil }
	m := confirmDir(t, testModel(t, opts))
	got, cmd := pressKey(m, "y")
	m = got.(*model)
	if cmd == nil || !m.confirm.indexing {
		t.Fatal("y did not start indexing")
	}

	done := indexRunner(t, cmd)().(indexDoneMsg)
	if done.n != 0 || done.err != nil {
		t.Fatalf("index done message = %+v, want 0 chunks and no error", done)
	}
	got, _ = m.Update(done)
	m = got.(*model)

	if m.screen != screenChat || m.confirm.indexing {
		t.Fatalf("a zero-chunk index must return to chat: screen = %v, indexing = %v", m.screen, m.confirm.indexing)
	}
	if !chatHas(m, "no index written") {
		t.Fatalf("chat does not say that no index was written: %q", chatTexts(m))
	}
	if chatHas(m, "Index ready: 0 chunks") {
		t.Fatalf("a zero-chunk index claims the index is ready: %q", chatTexts(m))
	}
}
