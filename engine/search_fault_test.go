package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/retrieval"
)

// faultRetriever stands in for the embedder the engine owns: it fails the
// retrieval stage of a marked query while every other stage still runs.
type faultRetriever struct {
	retrieval.TracedRetriever
	fault error
}

func (r faultRetriever) Run(ctx context.Context, s retrieval.Settings, in retrieval.Input) (retrieval.Result, error) {
	res, err := r.TracedRetriever.Run(ctx, s, in)
	if err != nil {
		return res, err
	}
	res.Hits = nil
	for i := range res.Runs {
		if res.Runs[i].Name == "retrieval" {
			res.Runs[i].Err = r.fault
			res.Runs[i].Ran = s.RetrievalMethod
		}
	}
	return res, nil
}

var retrievalFault = errors.New("enginetest: the embedder failed on a marked query")

func TestStrictSearchRetrievalFault(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	stubRetriever(t, func(inner retrieval.TracedRetriever) (retrieval.TracedRetriever, error) {
		return faultRetriever{TracedRetriever: inner, fault: retrievalFault}, nil
	})

	out, err := e.Search(context.Background(), strictReq(kb, "retry policy"))
	assertNoSearchOutcome(t, out)
	got := assertError(t, err, CodeRetrievalFailed, "")
	if got.Stage != StageRetrieval {
		t.Errorf("Search returned %v, want the retrieval stage named", err)
	}
	if !errors.Is(got, retrievalFault) {
		t.Errorf("Search returned %v, want one that wraps the embedder's error", err)
	}
}

func TestLenientSearchRetrievalFaultIsUnchanged(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	stubRetriever(t, func(inner retrieval.TracedRetriever) (retrieval.TracedRetriever, error) {
		return faultRetriever{TracedRetriever: inner, fault: retrievalFault}, nil
	})

	out := mustSearch(t, e, lenient(kb, "retry policy"))
	if len(out.Hits) != 0 {
		t.Errorf("lenient Search returned %d hits after a retrieval fault, want none", len(out.Hits))
	}
	st := stageNamed(t, out.Stages, StageRetrieval)
	if st.Err == nil || !errors.Is(st.Err, retrievalFault) {
		t.Errorf("the retrieval stage carries %v, want the embedder's error", st.Err)
	}
	if got := st.Err; got == nil || got.Code != CodeRetrievalFailed {
		t.Errorf("the retrieval report carries %v, want RETRIEVAL_FAILED", got)
	}
}
