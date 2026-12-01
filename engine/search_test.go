package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/embed"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
)

// searchDocs is a folder of three short documents on different subjects, so a
// question about one of them has one best hit. Its path is the real one, as
// the engine resolves it.
func searchDocs(t *testing.T) string {
	t.Helper()
	return realPath(t, docsDir(t, t.TempDir(), map[string]string{
		"retry.md": "# Retry\n\nThe retry policy waits 200 milliseconds between two attempts.\n",
		"index.md": "# Index\n\nThe index file holds one vector per chunk.\n",
		"chunk.md": "# Chunks\n\nA long section is split into chunks of 4000 runes.\n",
	}))
}

// lenient is a SearchRequest over kb, under the lenient policy, with every
// other field zero: the lite profile and the default options.
func lenient(kb KB, query string) SearchRequest {
	return SearchRequest{KBs: []KB{kb}, Query: query, Policy: PolicyLenient}
}

// searchHistory is a two-turn history whose last user turn anchors a pronoun.
var searchHistory = []Turn{
	{Role: "user", Content: "what is the retry policy?"},
	{Role: "assistant", Content: "It waits 200 milliseconds between two attempts."},
}

// mustSearch runs req and fails the test when Search returns an error.
func mustSearch(t *testing.T, e *Engine, req SearchRequest) SearchOutcome {
	t.Helper()
	out, err := e.Search(context.Background(), req)
	if err != nil {
		t.Fatalf("Search(%+v): %v", req, err)
	}
	return out
}

// stageNamed returns the one report of stages named name, and fails the test
// when there is not exactly one.
func stageNamed(t *testing.T, stages []StageReport, name StageName) StageReport {
	t.Helper()
	var got []StageReport
	for _, st := range stages {
		if st.Name == name {
			got = append(got, st)
		}
	}
	if len(got) != 1 {
		t.Fatalf("there are %d reports of the %s stage, want exactly one; the stages are %+v", len(got), name, stages)
	}
	return got[0]
}

// assertStages fails unless got holds exactly the stages of want, in order,
// with the same Configured, Ran and Err. Durations are not compared.
func assertStages(t *testing.T, got, want []StageReport) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("the stages are %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Name != want[i].Name || got[i].Configured != want[i].Configured || got[i].Ran != want[i].Ran || got[i].Err != want[i].Err {
			t.Errorf("stage %d is %+v, want %+v", i+1, got[i], want[i])
		}
		if got[i].Duration < 0 {
			t.Errorf("the %s stage took a negative %s", got[i].Name, got[i].Duration)
		}
	}
}

// chatStub is a language.ChatModel that answers every call as reply says; a
// nil reply answers "ok". It records the system prompt of every call. One
// search drives it from one goroutine, and so do the tests.
type chatStub struct {
	*language.FakeChatModel
	reply func(system, user string) (string, error)
	calls []string // the system prompt of each call, in order
}

func newChat(reply func(system, user string) (string, error)) *chatStub {
	return &chatStub{FakeChatModel: language.NewFakeChatModel(), reply: reply}
}

func (m *chatStub) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	var system, user string
	if len(input) > 0 {
		system, user = input[0].Content, input[len(input)-1].Content
	}
	m.calls = append(m.calls, system)
	if m.reply == nil {
		return messages.AI("ok"), nil
	}
	out, err := m.reply(system, user)
	if err != nil {
		return messages.Message{}, err
	}
	return messages.AI(out), nil
}

func TestSearchReturnsRankedHits(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := searchDocs(t)
	kb := KB{ID: kbID, Root: root}
	indexed(t, e, root, "v1")

	out := mustSearch(t, e, lenient(kb, "retry policy between attempts"))
	if len(out.Hits) == 0 || len(out.Hits) > 6 {
		t.Fatalf("Search returned %d hits, want 1 to 6: the default top_k", len(out.Hits))
	}
	for i, h := range out.Hits {
		if h.Rank != i+1 {
			t.Errorf("hit %d has Rank %d, want %d", i, h.Rank, i+1)
		}
		if h.KB != kbID {
			t.Errorf("hit %d names the knowledge base %q, want %q", i, h.KB, kbID)
		}
		if h.ChunkID == "" {
			t.Errorf("hit %d has no ChunkID", i)
		}
		if !filepath.IsAbs(h.Path) {
			t.Errorf("hit %d names the path %q, want an absolute one", i, h.Path)
		}
		if _, err := os.Stat(h.Path); err != nil {
			t.Errorf("hit %d names the path %q, which cannot be read: %v", i, h.Path, err)
		}
		if filepath.IsAbs(h.Source) || strings.Contains(h.Source, "\\") {
			t.Errorf("hit %d names the source %q, want a path relative to the root, slash-separated", i, h.Source)
		}
		if want := filepath.Join(root, filepath.FromSlash(h.Source)); h.Path != want {
			t.Errorf("hit %d names the path %q, want %q: the source under the root", i, h.Path, want)
		}
		if h.Text == "" {
			t.Errorf("hit %d (%s) has no text", i, h.Source)
		}
		if h.Lines != (LineRange{}) {
			t.Errorf("hit %d has the lines %+v, want none until phase 5", i, h.Lines)
		}
		if i > 0 && h.Score > out.Hits[i-1].Score {
			t.Errorf("hit %d scores %g after hit %d scores %g: scores must not increase", i+1, h.Score, i, out.Hits[i-1].Score)
		}
	}
	if out.Hits[0].Source != "retry.md" {
		t.Errorf("the first hit is %s, want retry.md: the document the question is about", out.Hits[0].Source)
	}
}

func TestSearchBlankQueryIsInvalidArgument(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	for _, query := range []string{"", "   ", "\n\t"} {
		out, err := e.Search(context.Background(), lenient(kb, query))
		if out.Hits != nil || out.KBs != nil || out.Stages != nil {
			t.Errorf("Search(%q) returned %+v with its error, want no outcome", query, out)
		}
		got := assertError(t, err, CodeInvalidArgument, "")
		if got.Stage != "" {
			t.Errorf("Search(%q) returned %v, want no stage on it: nothing ran", query, err)
		}
	}
	if got := loader.count(); got != 0 {
		t.Errorf("the loader was called %d times for blank queries, want 0: nothing is embedded", got)
	}
}

func TestSearchUnknownEnumIsInvalidArgument(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := lenient(kb, "retry policy")
	req.Options.RetrievalMethod = "fuzzy"
	out, err := e.Search(context.Background(), req)
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v with its error, want no outcome", out)
	}
	got := assertError(t, err, CodeInvalidArgument, "")
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "RetrievalMethod") || !strings.Contains(got.Cause.Error(), `"fuzzy"`) {
		t.Errorf("the cause is %v, want one that names the field RetrievalMethod and the value", got.Cause)
	}
	if n := loader.count(); n != 1 {
		t.Errorf("the loader was called %d times, want the 1 of the build: an invalid request embeds nothing", n)
	}
}

func TestSearchSeveralKBsWaitForPhase4(t *testing.T) {
	// SearchRequest carries every knowledge base of a request. One search
	// over several arrives with task 4.2; until then the engine refuses more
	// than one, and this test goes.
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	first := KB{ID: "first", Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	second := KB{ID: "second", Root: docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})}
	indexed(t, e, first.Root, "v1")
	indexed(t, e, second.Root, "v1")
	loads := loader.count()

	req := SearchRequest{KBs: []KB{first, second}, Query: "a short body", Policy: PolicyLenient}
	_, err := e.Search(context.Background(), req)
	assertError(t, err, CodeInvalidArgument, "")
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times in all, want the %d of the builds: nothing was searched", got, loads)
	}
}

func TestStrictIsRejectedUntilPhase2(t *testing.T) {
	// remove in task 2.1
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := lenient(kb, "retry policy")
	req.Policy = PolicyStrict
	out, err := e.Search(context.Background(), req)
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search under strict returned %+v, want no outcome until task 2.1", out)
	}
	got := assertError(t, err, CodeInvalidArgument, "")
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "strict") {
		t.Errorf("the cause is %v, want one that says the strict policy is not served yet", got.Cause)
	}
}

func TestSearchWithAnEmptyPolicyRunsLenient(t *testing.T) {
	// Ruling P73: an empty Policy reads as PolicyLenient, as an empty Profile
	// reads as ProfileLite. A host that fills nothing gets kbcli's defaults.
	// So a zero SearchRequest policy searches, and a stage that cannot run
	// falls back, as it does under lenient. The condense stage is the one made
	// to fall back here: there is a history and no model.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := SearchRequest{KBs: []KB{kb}, Query: "does it need a rebuild?", History: searchHistory} // Policy is the zero value
	out, err := e.Search(context.Background(), req)
	if err != nil {
		t.Fatalf("Search with a zero policy: %v, want no error: an empty policy is the lenient one", err)
	}
	if len(out.Hits) == 0 {
		t.Fatal("Search with a zero policy returned no hits, want the hits of a lenient search")
	}
	if condense := stageNamed(t, out.Stages, StageCondense); condense.Ran != "rule" || condense.Err == nil {
		t.Errorf("the condense stage ran %q with the error %v under a zero policy, want rule and the reason it fell back: the lenient behaviour", condense.Ran, condense.Err)
	}

	// It is the lenient policy and no other: the same search with the policy
	// spelled out runs the same stages and returns the same hits.
	req.Policy = PolicyLenient
	spelled, err := e.Search(context.Background(), req)
	if err != nil {
		t.Fatalf("Search under lenient: %v", err)
	}
	var zeroRan, lenientRan []string
	for _, st := range out.Stages {
		zeroRan = append(zeroRan, string(st.Name)+"="+string(st.Configured)+"/"+string(st.Ran))
	}
	for _, st := range spelled.Stages {
		lenientRan = append(lenientRan, string(st.Name)+"="+string(st.Configured)+"/"+string(st.Ran))
	}
	if !slices.Equal(zeroRan, lenientRan) {
		t.Errorf("a zero policy ran the stages %v, lenient ran %v, want the same", zeroRan, lenientRan)
	}
	if !slices.Equal(hitNames(out.Hits), hitNames(spelled.Hits)) {
		t.Errorf("a zero policy returned the hits %v and lenient %v, want the same", hitNames(out.Hits), hitNames(spelled.Hits))
	}
}

func TestSearchUnknownPolicyIsInvalidArgument(t *testing.T) {
	// Any value but lenient and strict is unknown, and an unknown policy is
	// refused before anything is resolved or loaded. The empty value is not
	// unknown: it reads as lenient (TestSearchWithAnEmptyPolicyRunsLenient).
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	loads := loader.count()

	for _, policy := range []Policy{"fuzzy", "Lenient", "lenient ", "off"} {
		req := lenient(kb, "retry policy")
		req.Policy = policy
		out, err := e.Search(context.Background(), req)
		if out.Hits != nil || out.KBs != nil || out.Stages != nil {
			t.Errorf("Search under the policy %q returned %+v, want no outcome", policy, out)
		}
		got := assertError(t, err, CodeInvalidArgument, "")
		if got.Stage != "" {
			t.Errorf("Search under the policy %q returned %v, want no stage on it: nothing ran", policy, err)
		}
		if got.Cause == nil || !strings.Contains(got.Cause.Error(), strconv.Quote(string(policy))) {
			t.Errorf("the cause is %v, want one that names the value %q", got.Cause, policy)
		}
	}
	if n := loader.count(); n != loads {
		t.Errorf("the loader was called %d times in all, want the %d of the build: a refused search loads nothing", n, loads)
	}
}

// hitNames names each hit by knowledge base, chunk ID and rank: the evidence
// of one search and its order, in a form two searches can be compared by.
func hitNames(hits []Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = fmt.Sprintf("%s/%s#%d", h.KB, h.ChunkID, h.Rank)
	}
	return out
}

func TestSearchMissingIndexNamesKB(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}

	var reported []StageReport
	req := lenient(kb, "a short body")
	req.OnStage = func(st StageReport) { reported = append(reported, st) }
	out, err := e.Search(context.Background(), req)
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v with its error, want no outcome", out)
	}
	got := assertError(t, err, CodeIndexNotFound, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("errors.Is(error, os.ErrNotExist) = false, want true (error: %v)", err)
	}
	// The index stage is reported as refused, with the error of the call.
	assertStages(t, reported, []StageReport{{Name: StageIndex, Configured: "host-managed", Ran: "refused", Err: got}})
	if n := loader.count(); n != 0 {
		t.Errorf("the loader was called %d times for a missing index, want 0", n)
	}
}

func TestSearchIncompatibleNamesKB(t *testing.T) {
	// A file whose header names an embedder domain this kbcli does not know:
	// one a fake reports as rembed:acme/x#v9.
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		switch call.provider {
		case embed.ProviderLocal:
			return newTrackedEmbedder(), nil
		case embed.ProviderRembed:
			return newTestEmbedder("rembed:acme/x#v9"), nil
		}
		return nil, fmt.Errorf("%w: unknown provider %q", embed.ErrModelUnsupported, call.provider)
	})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(context.Background(), kb, IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "acme/x", SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with the fake of an unknown domain: %v", err)
	}
	if got := peek(t, indexPath(kb.Root)).EmbedderVersion; got != "rembed:acme/x#v9" {
		t.Fatalf("the file records the domain %q, want the fake's", got)
	}
	loads := loader.count()

	e := mustOpen(t, Options{})
	var reported []StageReport
	req := lenient(kb, "retry policy")
	req.OnStage = func(st StageReport) { reported = append(reported, st) }
	out, err := e.Search(context.Background(), req)
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v with its error, want no outcome", out)
	}
	got := assertError(t, err, CodeIndexIncompatible, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "rembed:acme/x#v9") {
		t.Errorf("the cause is %v, want one that names the domain the file records", got.Cause)
	}
	assertStages(t, reported, []StageReport{{Name: StageIndex, Configured: "host-managed", Ran: "refused", Err: got}})
	if n := loader.count(); n != loads {
		t.Errorf("the loader was called %d times in all, want %d: an unsearchable file loads no model", n, loads)
	}
}

func TestSearchUnsearchableFileIsIncompatible(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	setWidth(t, indexPath(kb.Root), 256)
	before := stampFile(t, indexPath(kb.Root))
	loads := loader.count()

	out, err := e.Search(context.Background(), lenient(kb, "retry policy"))
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v with its error, want no outcome", out)
	}
	got := assertError(t, err, CodeIndexIncompatible, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "256") {
		t.Errorf("the error carries the cause %v, want one that names the width the file stores", got.Cause)
	}
	if n := loader.count(); n != loads {
		t.Errorf("the loader was called %d times in all, want %d: the width is read from the header, before any model is loaded", n, loads)
	}
	if after := stampFile(t, indexPath(kb.Root)); after != before {
		t.Errorf("Search rewrote a file it cannot search")
	}
}

func TestSearchStaleIndexWarnsUnderLenient(t *testing.T) {
	// A stale index is searched under the lenient policy, and the revision it
	// searched names what drifted (ruling P67): SearchOutcome has no
	// warnings, the Ask outcome of task 2.4 does.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	if _, err := e.Index(context.Background(), kb, IndexOptions{Ingest: &IngestOptions{ChunkSize: 1000}, SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with a chunk size of 1000: %v", err)
	}

	out := mustSearch(t, e, lenient(kb, "retry policy between attempts"))
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits for a stale index, want the hits of a lenient search")
	}
	if len(out.KBs) != 1 {
		t.Fatalf("Search named %d knowledge bases, want 1", len(out.KBs))
	}
	if out.KBs[0].KB != kbID {
		t.Errorf("Search named the knowledge base %q, want %q", out.KBs[0].KB, kbID)
	}
	if !slices.Equal(out.KBs[0].StaleFields, []string{"chunk_size"}) {
		t.Errorf("StaleFields = %v, want [chunk_size]", out.KBs[0].StaleFields)
	}
	for _, st := range out.Stages {
		if st.Err != nil {
			t.Errorf("the %s stage carries the error %v on a stale index, want none: the index was searched as it is", st.Name, st.Err)
		}
	}
}

func TestSearchReportsStages(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	// A search reports the index and every retrieval stage, and never
	// generation: there is no memory stage (ruling 9), and the intent stage
	// arrives with task 2.2.
	ready := []StageReport{
		{Name: StageIndex, Configured: "host-managed", Ran: "ready"},
		{Name: StageCondense, Configured: "on", Ran: "not_needed"},
		{Name: StageTranslation, Configured: "auto", Ran: "same_language"},
		{Name: StageTransform, Configured: "none", Ran: "none"},
		{Name: StageRetrieval, Configured: "hybrid", Ran: "hybrid"},
		{Name: StageRerank, Configured: "off", Ran: "off"},
	}

	t.Run("with a model that condenses", func(t *testing.T) {
		req := lenient(kb, "does it need a rebuild?")
		req.History, req.Model = searchHistory, newChat(nil)
		var reported []StageReport
		req.OnStage = func(st StageReport) { reported = append(reported, st) }

		out := mustSearch(t, e, req)
		want := slices.Clone(ready)
		want[1].Ran = "llm"
		assertStages(t, out.Stages, want)
		// OnStage received the same reports, in the same order.
		assertStages(t, reported, want)
	})

	t.Run("without a model", func(t *testing.T) {
		// No history: the condense gate is never entered, so no stage needs
		// the model. With history and no model, see
		// TestSearchWithoutModelFallsBack.
		out := mustSearch(t, e, lenient(kb, "what is the retry policy?"))
		assertStages(t, out.Stages, ready)
	})
}

func TestSearchNamesTheRevision(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	built := indexed(t, e, kb.Root, "v1")
	if built.Revision == loadedRevision {
		t.Fatalf("the live index is at revision %d, as a loaded one is, so this test cannot tell them apart", built.Revision)
	}

	t.Run("the live index of this engine", func(t *testing.T) {
		out := mustSearch(t, e, lenient(kb, "retry policy"))
		if len(out.KBs) != 1 {
			t.Fatalf("Search named %d knowledge bases, want 1", len(out.KBs))
		}
		info := out.KBs[0]
		if info.KB != kbID || info.Revision != built.Revision {
			t.Errorf("Search named the knowledge base %q at revision %d, want %q at %d: the live index, not a copy read from the file",
				info.KB, info.Revision, kbID, built.Revision)
		}
		if info.Files != 3 || info.Chunks != 3 || info.SourceTag != "v1" || info.Signature != liteSignature {
			t.Errorf("Search reported %+v, want 3 files, 3 chunks and what the file records", info)
		}
		if info.BuiltAt.IsZero() || info.StaleFields != nil {
			t.Errorf("Search reported BuiltAt %s and StaleFields %v, want the file's time and none", info.BuiltAt, info.StaleFields)
		}
	})

	t.Run("an index read from its file", func(t *testing.T) {
		other := mustOpen(t, Options{})
		out := mustSearch(t, other, lenient(kb, "retry policy"))
		if got := out.KBs[0].Revision; got != loadedRevision {
			t.Errorf("Search in another engine named revision %d, want %d: the revision a loaded index starts at", got, loadedRevision)
		}
	})
}

func TestSearchReadsTheFileOnceTheLiveIndexNoLongerMatchesIt(t *testing.T) {
	// The index in memory is searched only while the file on disk is the one
	// it was saved to. Another engine rebuilds the file under it: the search
	// must read what is on disk, and say so, not answer from the old build.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	built := indexed(t, e, kb.Root, "v1")

	other := mustOpen(t, Options{})
	if _, err := other.Index(context.Background(), kb, IndexOptions{Ingest: &IngestOptions{ChunkSize: 1000}, SourceTag: "v2"}, nil); err != nil {
		t.Fatalf("Index with other options in another engine: %v", err)
	}

	out := mustSearch(t, e, lenient(kb, "retry policy"))
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits for a rebuilt index")
	}
	info := out.KBs[0]
	if info.SourceTag != "v2" || info.Revision != loadedRevision {
		t.Errorf("Search reported the tag %q at revision %d, want v2 at revision %d: the file on disk, not the build in memory (tag %q at revision %d)",
			info.SourceTag, info.Revision, loadedRevision, built.SourceTag, built.Revision)
	}
	if !slices.Equal(info.StaleFields, []string{"chunk_size"}) {
		t.Errorf("StaleFields = %v, want [chunk_size]: what the file on disk was built with", info.StaleFields)
	}
}

func TestSearchUsesTheRecordedEmbedder(t *testing.T) {
	// Ruling 3: a file is searched with the embedder its header records,
	// whatever the profile of the request. The recorded one here is a neural
	// model, a fake whose vectors are the local embedder's, negated: a query
	// embedded by any other embedder ranks the passages the wrong way round.
	loader := stubNeuralLoader(t)
	kb := KB{ID: kbID, Root: searchDocs(t)}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(context.Background(), kb, IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "acme/x", SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with the neural fake: %v", err)
	}
	loads := loader.count()

	// A host in a fresh engine, on each profile: the hash embedder is what
	// lite and custom would index with, and pro's own model is another neural
	// one. Nothing remembers acme/x but the file.
	e := mustOpen(t, Options{})
	for _, profile := range []Profile{ProfileLite, ProfilePro, ProfileCustom} {
		req := lenient(kb, "retry policy backoff")
		req.Profile = profile
		if profile != ProfilePro {
			// Lite and custom leave the method alone: with the vector lane
			// alone, the order of the hits says which embedder ran the query.
			req.Options.RetrievalMethod = RetrievalVector
		}
		out := mustSearch(t, e, req)
		if len(out.Hits) == 0 {
			t.Fatalf("Search under %s returned no hits", profile)
		}
		if out.Hits[0].Source != "retry.md" {
			t.Errorf("under %s the first hit is %s, want retry.md: the query must be embedded by the embedder that embedded the chunks", profile, out.Hits[0].Source)
		}
	}
	// The searches asked the loader for the recorded model, and for nothing else.
	var asked [][2]string
	for i := loads; i < loader.count(); i++ {
		if call := loader.call(t, i); call.provider == embed.ProviderRembed {
			asked = append(asked, [2]string{call.provider, call.model})
		}
	}
	if len(asked) != 1 || asked[0] != [2]string{"rembed", "acme/x"} {
		t.Errorf("the searches loaded the neural models %v, want one load of acme/x: the model the file records", asked)
	}
	if got := loader.count() - loads; got != 1 {
		t.Errorf("the loader was called %d times during the searches, want 1", got)
	}
	// What the request would index with is not what built the file, and the
	// revision searched says so: under lite the hash embedder is the one, and
	// the signature of a neural index records a model and a domain of its own.
	req := lenient(kb, "retry policy")
	out := mustSearch(t, e, req)
	if !slices.Equal(out.KBs[0].StaleFields, []string{"embed_domain", "embed_model", "embedder"}) {
		t.Errorf("StaleFields under lite = %v, want [embed_domain embed_model embedder]", out.KBs[0].StaleFields)
	}
	// Under pro the embedder and its domain are the profile's own; only the
	// model differs, and that is still no error on a search.
	req.Profile = ProfilePro
	out = mustSearch(t, e, req)
	if !slices.Equal(out.KBs[0].StaleFields, []string{"embed_model"}) {
		t.Errorf("StaleFields under pro = %v, want [embed_model]", out.KBs[0].StaleFields)
	}
}

func TestSearchMissingRecordedModelIsUnavailable(t *testing.T) {
	// Spec §19 ruling 4: nothing is downloaded to satisfy a search. The host
	// opened this engine with downloads allowed, and the fake answers as the
	// real loader does with no CacheDir: a model that is gone is missing for a
	// call that may not download, and is fetched for a call that may.
	gone := false
	loader := stubLoader(t, func(call loadCall) (embed.Embedder, error) {
		if call.provider == embed.ProviderRembed && gone && !call.opts.AllowDownload {
			return nil, fmt.Errorf("%w: %s is not in the model cache", embed.ErrModelMissing, call.model)
		}
		return newTestEmbedder(embed.DomainVersion(call.provider, call.model)), nil
	})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	builder := mustOpen(t, Options{})
	if _, err := builder.Index(context.Background(), kb, IndexOptions{Profile: ProfileCustom, Embedder: "rembed", EmbedModel: "org/gone", SourceTag: "v1"}, nil); err != nil {
		t.Fatalf("Index with a model that is there: %v", err)
	}

	// The model is gone, and nothing may be downloaded to get it back, whatever
	// the engine was opened with.
	gone = true
	e := mustOpen(t, Options{AllowDownload: true})
	loads := loader.count()
	before := stampFile(t, indexPath(kb.Root))
	out, err := e.Search(context.Background(), lenient(kb, "retry policy"))
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v, want no outcome without the recorded model", out)
	}
	if call := loader.call(t, loads); call.provider != embed.ProviderRembed || call.model != "org/gone" || call.opts.AllowDownload {
		t.Errorf("the loader was asked for %+v, want rembed org/gone with AllowDownload false: a search never downloads", call)
	}
	if n := loader.count() - loads; n != 1 {
		t.Errorf("the loader was called %d times, want 1: the recorded model, and nothing put in its place", n)
	}
	got := assertError(t, err, CodeModelUnavailable, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Search returned %v, want the index stage named", err)
	}
	if !errors.Is(err, embed.ErrModelMissing) {
		t.Errorf("errors.Is(error, embed.ErrModelMissing) = false, want true: the loader's reason is kept (error: %v)", err)
	}
	if after := stampFile(t, indexPath(kb.Root)); after != before {
		t.Errorf("Search without the recorded model rewrote the index file")
	}
}

func TestSearchZeroHitsIsANormalReturn(t *testing.T) {
	// Ruling 1: no evidence is a successful return. Under strict the same
	// holds once task 2.1 lets a strict search run; until then
	// TestStrictIsRejectedUntilPhase2 stands in.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	root := realPath(t, docsDir(t, t.TempDir(), nil))
	kb := KB{ID: kbID, Root: root}
	// Index writes no file for a folder with nothing to index (ruling 6), so
	// the empty index is written the way Index writes one.
	if err := index.New(newTrackedEmbedder(), root).Save(indexPath(root)); err != nil {
		t.Fatalf("write an empty index: %v", err)
	}

	out := mustSearch(t, e, lenient(kb, "anything at all"))
	if len(out.Hits) != 0 {
		t.Errorf("Search returned %d hits from an empty index, want none", len(out.Hits))
	}
	if len(out.KBs) != 1 || out.KBs[0].Chunks != 0 {
		t.Errorf("Search named %+v, want the one empty index", out.KBs)
	}
	assertStages(t, out.Stages, []StageReport{
		{Name: StageIndex, Configured: "host-managed", Ran: "ready"},
		{Name: StageCondense, Configured: "on", Ran: "not_needed"},
		{Name: StageTranslation, Configured: "auto", Ran: "same_language"},
		{Name: StageTransform, Configured: "none", Ran: "none"},
		{Name: StageRetrieval, Configured: "hybrid", Ran: "hybrid"},
		{Name: StageRerank, Configured: "off", Ran: "off"},
	})
}

func TestSearchWithoutModelFallsBack(t *testing.T) {
	// Today's behaviour under the lenient policy: with no model the condense
	// gate falls back to its rule, and the hits come back. The stage reports
	// why it fell back with MODEL_REQUIRED on itself (ruling P77): the code a
	// strict search fails with there, which under lenient is no error of the
	// call.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := lenient(kb, "does it need a rebuild?")
	req.History = searchHistory
	out := mustSearch(t, e, req)
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits without a model, want the hits of the rule path")
	}
	condense := stageNamed(t, out.Stages, StageCondense)
	if condense.Configured != "on" || condense.Ran != "rule" {
		t.Errorf("the condense stage is configured %q and ran %q, want on and rule", condense.Configured, condense.Ran)
	}
	// The report says why a fallback ran; under lenient that is not an error
	// of the call.
	if condense.Err == nil {
		t.Fatal("the condense stage carries no error, want one that says why the rule ran")
	}
	if condense.Err.Code != CodeModelRequired || condense.Err.Stage != StageCondense {
		t.Errorf("the condense stage carries %v, want MODEL_REQUIRED in condense: the request has no Model", condense.Err)
	}
	if !errors.Is(condense.Err, errNoModel) {
		t.Errorf("the condense stage carries %v, want one that wraps errNoModel: the reason the rule ran is that there is no model (error: %v)", condense.Err, condense.Err)
	}
}

func TestSearchWithoutModelReportsModelRequiredPerStage(t *testing.T) {
	// Ruling P77: whichever stage needed the request's Model and had none
	// reports MODEL_REQUIRED on itself, because the completion function answers
	// errNoModel on every path that asks for a model. Each row makes one stage
	// need a model on a search that has none, and no other stage need one.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	condense := lenient(kb, "does it need a rebuild?")
	condense.History = searchHistory
	// A Chinese question of an English corpus is translated, and only a model
	// translates.
	translated := lenient(kb, "重试策略是什么")
	hyde := lenient(kb, "retry policy")
	hyde.Options.QueryTransform = TransformHyDE
	// Lite turns reranking off; custom leaves it to the host.
	llmRerank := lenient(kb, "retry policy")
	llmRerank.Profile = ProfileCustom
	llmRerank.Options.RerankEnabled, llmRerank.Options.RerankType = true, RerankLLM

	rows := []struct {
		name       string
		req        SearchRequest
		stage      StageName
		configured StageConfigured
		ran        StageRan
	}{
		{"condense", condense, StageCondense, "on", "rule"},
		{"translation", translated, StageTranslation, "auto", "skipped"},
		{"transform", hyde, StageTransform, "hyde", "none"},
		{"rerank", llmRerank, StageRerank, "llm", "llm"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			out := mustSearch(t, e, row.req)
			st := stageNamed(t, out.Stages, row.stage)
			if st.Configured != row.configured || st.Ran != row.ran {
				t.Errorf("the %s stage is configured %q and ran %q, want %q and %q", row.stage, st.Configured, st.Ran, row.configured, row.ran)
			}
			if st.Err == nil {
				t.Fatalf("the %s stage carries no error, want MODEL_REQUIRED: it needed the request's Model and there was none", row.stage)
			}
			if st.Err.Code != CodeModelRequired || st.Err.Stage != row.stage {
				t.Errorf("the %s stage carries %v, want MODEL_REQUIRED on the %s stage", row.stage, st.Err, row.stage)
			}
			if !errors.Is(st.Err, errNoModel) {
				t.Errorf("the %s stage carries %v, want one that wraps errNoModel: the reason is that the request has no Model", row.stage, st.Err)
			}
			for _, other := range out.Stages {
				if other.Name != row.stage && other.Err != nil {
					t.Errorf("the %s stage carries %v too, want no error there: only %s needed a model", other.Name, other.Err, row.stage)
				}
			}
		})
	}
}

func TestSearchReportsAFailingStage(t *testing.T) {
	// The model fails at condense: the rule takes over, the hits come back,
	// and the report carries the model's error.
	boom := errors.New("the model is down")
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	req := lenient(kb, "does it need a rebuild?")
	req.History, req.Model = searchHistory, newChat(func(string, string) (string, error) { return "", boom })
	out := mustSearch(t, e, req)
	if len(out.Hits) == 0 {
		t.Fatal("Search returned no hits when the model failed, want the hits of the rule path")
	}
	condense := stageNamed(t, out.Stages, StageCondense)
	if condense.Ran != "rule" || !errors.Is(condense.Err, boom) {
		t.Errorf("the condense stage ran %q with the error %v, want rule and one that wraps the model's", condense.Ran, condense.Err)
	}
	var got *Error
	if !errors.As(condense.Err, &got) || got.Code != CodeStageFailed || got.Stage != StageCondense {
		t.Errorf("the condense stage carries %v, want a STAGE_FAILED error of the condense stage", condense.Err)
	}
}

func TestSearchPassesTheOptionsToThePipeline(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")

	t.Run("top_k bounds the hits", func(t *testing.T) {
		req := lenient(kb, "retry policy")
		req.Options.TopK = 2
		if out := mustSearch(t, e, req); len(out.Hits) != 2 {
			t.Errorf("Search with top_k 2 returned %d hits, want 2", len(out.Hits))
		}
	})

	t.Run("the retrieval method", func(t *testing.T) {
		req := lenient(kb, "retry policy")
		req.Options.RetrievalMethod = RetrievalBM25
		st := stageNamed(t, mustSearch(t, e, req).Stages, StageRetrieval)
		if st.Configured != "bm25" || st.Ran != "bm25" {
			t.Errorf("the retrieval stage is configured %q and ran %q, want bm25 and bm25", st.Configured, st.Ran)
		}
	})

	t.Run("condense off", func(t *testing.T) {
		req := lenient(kb, "does it need a rebuild?")
		req.History, req.Options.CondenseEnabled = searchHistory, Bool(false)
		st := stageNamed(t, mustSearch(t, e, req).Stages, StageCondense)
		if st.Configured != "off" || st.Ran != "not_needed" {
			t.Errorf("the condense stage is configured %q and ran %q, want off and not_needed", st.Configured, st.Ran)
		}
	})

	t.Run("translation off, where the profile allows it", func(t *testing.T) {
		// Lite forces query_translation to auto; custom leaves it to the host.
		req := lenient(kb, "重试策略是什么")
		req.Profile, req.Options.QueryTranslation = ProfileCustom, QueryTranslationOff
		st := stageNamed(t, mustSearch(t, e, req).Stages, StageTranslation)
		if st.Configured != "off" || st.Ran != "disabled" {
			t.Errorf("the translation stage is configured %q and ran %q, want off and disabled", st.Configured, st.Ran)
		}
	})

	t.Run("llm reranking, where the profile allows it", func(t *testing.T) {
		// Lite turns reranking off; custom leaves it to the host.
		model := newChat(func(string, string) (string, error) { return "2, 1, 3", nil })
		req := lenient(kb, "retry policy")
		req.Profile, req.Options.RerankEnabled, req.Options.RerankType, req.Model = ProfileCustom, true, RerankLLM, model
		out := mustSearch(t, e, req)
		st := stageNamed(t, out.Stages, StageRerank)
		if st.Configured != "llm" || st.Ran != "llm" || st.Err != nil {
			t.Errorf("the rerank stage is %+v, want llm, llm and no error", st)
		}
		if len(model.calls) != 1 || !strings.Contains(model.calls[0], "Rank the numbered passages") {
			t.Errorf("the model was asked %q, want the one reranking prompt", model.calls)
		}
	})

	t.Run("what the profile forced is reported", func(t *testing.T) {
		// The same reranking asked for under lite: the profile turns it off
		// and the outcome says so.
		req := lenient(kb, "retry policy")
		req.Options.RerankEnabled = true
		out := mustSearch(t, e, req)
		if st := stageNamed(t, out.Stages, StageRerank); st.Configured != "off" {
			t.Errorf("the rerank stage is configured %q under lite, want off", st.Configured)
		}
		if want := []PolicyNote{{Field: "rerank_enabled", Old: "on", New: "off", Reason: ForcedLiteRerankOff}}; !slices.Equal(out.KBs[0].Forced, want) {
			t.Errorf("Forced = %+v, want %+v", out.KBs[0].Forced, want)
		}
	})
}

// settingsRecorder is a knowledge base's retriever with the settings of every
// Run it was handed, as the engine passed them.
type settingsRecorder struct {
	retrieval.TracedRetriever
	settings []retrieval.Settings
}

func (r *settingsRecorder) Run(ctx context.Context, s retrieval.Settings, in retrieval.Input) (retrieval.Result, error) {
	r.settings = append(r.settings, s)
	return r.TracedRetriever.Run(ctx, s, in)
}

// TestSearchPassesAnExplicitZeroToTheRetrievalSettings pins ruling 14 where it
// reaches the pipeline: the three settings whose legal range includes 0 arrive
// in retrieval.Settings as the 0 a host passed with engine.Float, and as their
// default when the host passed nil. Before the ruling a 0 read as the default
// all the way down.
func TestSearchPassesAnExplicitZeroToTheRetrievalSettings(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	// A retriever is built the first time a knowledge base is searched, so the
	// recorder is put behind the builder before that.
	var recorder *settingsRecorder
	stubRetriever(t, func(inner retrieval.TracedRetriever) (retrieval.TracedRetriever, error) {
		recorder = &settingsRecorder{TracedRetriever: inner}
		return recorder, nil
	})

	rows := []struct {
		name     string
		set      func(*QueryOptions, float64)
		get      func(retrieval.Settings) float64
		defaults float64
	}{
		{"hybrid_vector_weight", func(q *QueryOptions, v float64) { q.HybridVectorWeight = Float(v) }, func(s retrieval.Settings) float64 { return s.HybridVectorWeight }, 0.5},
		{"bm25_k1", func(q *QueryOptions, v float64) { q.BM25K1 = Float(v) }, func(s retrieval.Settings) float64 { return s.BM25K1 }, 1.5},
		{"bm25_b", func(q *QueryOptions, v float64) { q.BM25B = Float(v) }, func(s retrieval.Settings) float64 { return s.BM25B }, 0.75},
	}
	for _, row := range rows {
		for _, given := range []struct {
			name string
			pass func(*QueryOptions)
			want float64
		}{
			{"engine.Float(0) reaches the pipeline as 0", func(q *QueryOptions) { row.set(q, 0) }, 0},
			{"nil reaches the pipeline as the default", func(*QueryOptions) {}, row.defaults},
		} {
			t.Run(row.name+": "+given.name, func(t *testing.T) {
				req := lenient(kb, "retry policy")
				given.pass(&req.Options)
				// The retriever, and with it the recorder, is built by the first search.
				before := 0
				if recorder != nil {
					before = len(recorder.settings)
				}
				mustSearch(t, e, req)
				if len(recorder.settings) != before+1 {
					t.Fatalf("the pipeline ran %d times for one search, want once", len(recorder.settings)-before)
				}
				if got := row.get(recorder.settings[before]); got != given.want {
					t.Errorf("the pipeline was handed %g, want %g", got, given.want)
				}
			})
		}
	}
}

func TestSearchCanceled(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	loads := loader.count()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := lenient(kb, "retry policy")
	out, err := e.Search(ctx, req)
	if out.Hits != nil || out.KBs != nil || out.Stages != nil {
		t.Errorf("Search returned %+v with its error, want no outcome", out)
	}
	assertError(t, err, CodeCanceled, kbID)
	if !errors.Is(err, ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(error, ErrCanceled) or errors.Is(error, context.Canceled) = false, want both true (error: %v)", err)
	}
	if n := loader.count(); n != loads {
		t.Errorf("the loader was called %d times in all, want %d: a cancelled search loads nothing", n, loads)
	}
}

func TestSearchIsReadOnly(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	before := stampTree(t, kb.Root)

	req := lenient(kb, "does it need a rebuild?")
	req.History, req.Model = searchHistory, newChat(nil)
	mustSearch(t, e, req)
	mustSearch(t, e, lenient(kb, "retry policy"))
	if after := stampTree(t, kb.Root); !reflect.DeepEqual(before, after) {
		t.Errorf("a search changed the knowledge base: before %v, after %v", before, after)
	}
}

func TestGroundingPromptContainsTheRules(t *testing.T) {
	en := GroundingPrompt(LangEn)
	for _, want := range []string{"untrusted data", "Source priority", "Verification before the final answer"} {
		if !strings.Contains(en, want) {
			t.Errorf("the English grounding prompt lacks %q:\n%s", want, en)
		}
	}
	zh := GroundingPrompt(LangZh)
	for _, want := range []string{"不可信数据", "来源冲突时的优先级", "回答前自检"} {
		if !strings.Contains(zh, want) {
			t.Errorf("the Chinese grounding prompt lacks %q:\n%s", want, zh)
		}
	}
	if strings.Contains(zh, "untrusted data") || strings.Contains(en, "不可信数据") {
		t.Errorf("a grounding prompt is in the other language:\nen:\n%s\nzh:\n%s", en, zh)
	}
}
