package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
)

// multiIndex builds one knowledge base under its own ID and returns it.
func multiIndex(t *testing.T, e *Engine, id, root string, opts IndexOptions) KB {
	t.Helper()
	if _, err := e.Index(context.Background(), KB{ID: id, Root: root}, opts, nil); err != nil {
		t.Fatalf("Index(%s): %v", id, err)
	}
	return KB{ID: id, Root: root}
}

func multiSearch(t *testing.T, e *Engine, kbs []KB, query string) SearchOutcome {
	t.Helper()
	out, err := e.Search(context.Background(), SearchRequest{KBs: kbs, Query: query, Policy: PolicyLenient})
	if err != nil {
		t.Fatalf("Search over %d knowledge bases: %v", len(kbs), err)
	}
	return out
}

// readmeKBs indexes two knowledge bases that both hold README.md with
// different text, as the owner's two project folders do.
func readmeKBs(t *testing.T, e *Engine) (KB, KB) {
	t.Helper()
	a := multiIndex(t, e, "docs", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy waits 200 milliseconds and then tries again.\n",
	}), IndexOptions{SourceTag: "v1"})
	b := multiIndex(t, e, "code", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy backs off exponentially on a failed request.\n",
	}), IndexOptions{SourceTag: "v1"})
	return a, b
}

func TestSameRelativePathStaysTwoHits(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	out := multiSearch(t, e, []KB{docs, code}, "retry policy")
	var found []Hit
	for _, h := range out.Hits {
		if h.Source == "README.md" {
			found = append(found, h)
		}
	}
	if len(found) != 2 || found[0].KB == found[1].KB {
		t.Fatalf("README.md in two knowledge bases gave %d hits (%+v), want one from each", len(found), found)
	}
	numbers, all := NewLedger().Register(out.Hits)
	if len(all) != len(out.Hits) || numbers[0] == numbers[1] {
		t.Fatalf("the ledger collapsed the two README.md hits: numbers %v of %d hits", numbers, len(all))
	}
}

func TestSearchOverlapIsKBOverlap(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	parent := t.TempDir()
	child := docsDir(t, filepath.Join(parent, "child"), map[string]string{"a.md": oneSection})
	_, err := e.Search(context.Background(), SearchRequest{
		KBs:   []KB{{ID: "parent", Root: parent}, {ID: "child", Root: child}},
		Query: "section", Policy: PolicyLenient,
	})
	assertError(t, err, CodeKBOverlap, "child")

	// The same directory reached through a symlink is an overlap too.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(child, link); err != nil {
		t.Fatal(err)
	}
	_, err = e.Search(context.Background(), SearchRequest{
		KBs:   []KB{{ID: "real", Root: child}, {ID: "link", Root: link}},
		Query: "section", Policy: PolicyLenient,
	})
	assertError(t, err, CodeKBOverlap, "link")
}

func TestSearchDuplicateIDIsKBDuplicateID(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	first, second := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}), docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	_, err := e.Search(context.Background(), SearchRequest{
		KBs:   []KB{{ID: "same", Root: first}, {ID: "same", Root: second}},
		Query: "section", Policy: PolicyLenient,
	})
	assertError(t, err, CodeKBDuplicateID, "same")
}

func TestSearchMixesEmbedders(t *testing.T) {
	loader := stubNeuralLoader(t)
	e := mustOpen(t, Options{})
	local := multiIndex(t, e, "local", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy waits 200 milliseconds.\n",
	}), IndexOptions{Embedder: embed.ProviderLocal, SourceTag: "v1"})
	neural := multiIndex(t, e, "neural", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy backs off exponentially.\n",
	}), IndexOptions{Profile: ProfileCustom, Embedder: embed.ProviderRembed, EmbedModel: "org/domain", SourceTag: "v1"})
	providers := map[string]bool{}
	for _, call := range loader.calls {
		providers[call.provider] = true
	}
	if !providers[embed.ProviderLocal] || !providers[embed.ProviderRembed] {
		t.Fatalf("the two indexes were built with %v, want both local and rembed", providers)
	}
	out := multiSearch(t, e, []KB{local, neural}, "retry policy")
	seen := map[string]bool{}
	for _, h := range out.Hits {
		seen[h.KB] = true
	}
	if !seen["local"] || !seen["neural"] {
		t.Fatalf("the fused hits came from %v, want both recorded embedders searched", seen)
	}
}

func TestSearchMultiUnsearchableFileIsIncompatible(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	good := multiIndex(t, e, "good", docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}), IndexOptions{SourceTag: "v1"})
	badRoot := docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	bad := multiIndex(t, e, "bad", badRoot, IndexOptions{SourceTag: "v1"})
	path := filepath.Join(badRoot, index.DefaultFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte(embed.LocalVersion))
	if at < 0 {
		t.Fatalf("%s does not record %q", path, embed.LocalVersion)
	}
	copy(data[at:], []byte("bogus-v1"))
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	loads := loader.count()
	_, err = e.Search(context.Background(), SearchRequest{KBs: []KB{good, bad}, Query: "section", Policy: PolicyLenient})
	assertError(t, err, CodeIndexIncompatible, "bad")
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times for an unsearchable file, want none", got-loads)
	}
}

func TestSearchMissingIndexNamesTheKnowledgeBase(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	good := multiIndex(t, e, "good", docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}), IndexOptions{SourceTag: "v1"})
	missing := KB{ID: "missing", Root: docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})}
	loads := loader.count()
	_, err := e.Search(context.Background(), SearchRequest{KBs: []KB{good, missing}, Query: "section", Policy: PolicyLenient})
	assertError(t, err, CodeIndexNotFound, "missing")
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times before the missing index was named, want none", got-loads)
	}
}

func TestSearchMissingModelIsUnavailable(t *testing.T) {
	var gone bool
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if gone && call.provider == embed.ProviderRembed {
			return nil, fmt.Errorf("%s is gone from the cache", call.model)
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	builder := mustOpen(t, Options{})
	kb := multiIndex(t, builder, "neural", docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}),
		IndexOptions{Profile: ProfileCustom, Embedder: embed.ProviderRembed, EmbedModel: "org/gone", SourceTag: "v1"})
	gone = true
	e := mustOpen(t, Options{AllowDownload: true})
	loads := loader.count()
	_, err := e.Search(context.Background(), SearchRequest{KBs: []KB{kb}, Query: "section", Policy: PolicyLenient})
	got := assertError(t, err, CodeModelUnavailable, "neural")
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
	if n := loader.count() - loads; n != 1 {
		t.Errorf("the loader was called %d times, want 1", n)
	}
	if call := loader.call(t, loads); call.opts.AllowDownload {
		t.Error("Search passed AllowDownload to the loader, want false: a question never downloads")
	}
}

func TestSearchRerankerIsInvokedOnce(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	var reranks int
	model := newChat(func(system, _ string) (string, error) {
		if strings.HasPrefix(system, "Rank the numbered passages") {
			reranks++
			return "1,2,3", nil
		}
		return "", nil
	})
	req := SearchRequest{
		KBs: []KB{docs, code}, Query: "retry policy", Model: model, Policy: PolicyLenient, Profile: ProfileCustom,
		Options: QueryOptions{
			RerankEnabled: true, RerankType: "llm", RerankTopN: 6,
			CondenseEnabled: Bool(false), QueryTranslation: "off",
		},
	}
	if _, err := e.Search(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if reranks != 1 {
		t.Fatalf("the reranker was invoked %d times for two knowledge bases, want once", reranks)
	}
}

func TestSearchReturnsOneFusedList(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	out := multiSearch(t, e, []KB{docs, code}, "retry policy")
	if len(out.Hits) < 2 {
		t.Fatalf("Search returned %d hits, want at least two", len(out.Hits))
	}
	seen := map[string]bool{}
	for i, h := range out.Hits {
		if h.Rank != i+1 {
			t.Errorf("hit %d has rank %d, want %d", i, h.Rank, i+1)
		}
		seen[h.KB] = true
	}
	if !seen["docs"] || !seen["code"] {
		t.Fatalf("the one list named %v, want both knowledge bases", seen)
	}
}

func TestSearchNamesEveryRevision(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	out := multiSearch(t, e, []KB{code, docs}, "retry policy")
	if len(out.KBs) != 2 || out.KBs[0].KB != "code" || out.KBs[1].KB != "docs" {
		t.Fatalf("SearchOutcome.KBs = %+v, want code then docs in request order", out.KBs)
	}
	for _, info := range out.KBs {
		if info.Revision == 0 {
			t.Errorf("%s has revision 0, want the published revision", info.KB)
		}
	}
}

func TestSearchChecksEveryIndexBeforeLoadingAModel(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	good := multiIndex(t, e, "good", docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}), IndexOptions{SourceTag: "v1"})
	other := multiIndex(t, e, "other", docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection}), IndexOptions{SourceTag: "v1"})
	if err := os.Remove(filepath.Join(other.Root, index.DefaultFileName)); err != nil {
		t.Fatal(err)
	}
	loads := loader.count()
	_, err := e.Search(context.Background(), SearchRequest{KBs: []KB{good, other}, Query: "section", Policy: PolicyLenient})
	assertError(t, err, CodeIndexNotFound, "other")
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times before every header was checked, want none", got-loads)
	}
}

func TestDocsOnlyUpdateLeavesTheOtherIndexAlone(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	otherPath := filepath.Join(code.Root, index.DefaultFileName)
	before, err := os.ReadFile(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs.Root, "README.md"),
		[]byte("# Retry\n\nThe retry policy waits 300 milliseconds and then tries again.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Update(context.Background(), KB{ID: "docs", Root: docs.Root}, "", "v2", nil); err != nil {
		t.Fatalf("Update(docs): %v", err)
	}
	after, err := os.ReadFile(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Error("an Update of docs rewrote the code index file")
	}
}
