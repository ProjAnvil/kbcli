package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/i18n"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/messages"
)

// stubAnswer builds an answer over ret whose agent is stub and which streams
// with streamer when it is not nil. edit changes the options the agent tests
// use.
func stubAnswer(t *testing.T, ret retrieval.TracedRetriever, stub invoker, streamer streamInvoker, edit func(*AnswerOptions)) *answer {
	t.Helper()
	opts := answerOptions(ret)
	if edit != nil {
		edit(&opts)
	}
	a, err := newAnswerWith(opts, stub, streamer)
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}
	return a
}

// evidenceShown is the text the model was shown beside the question: the human
// message that follows the system prompt.
func evidenceShown(t *testing.T, stub *stubInvoker) string {
	t.Helper()
	if len(stub.got) < 2 || stub.got[1].Role != messages.RoleHuman {
		t.Fatalf("the model received %#v, want a system message and then the question with the evidence", stub.got)
	}
	return stub.got[1].Content
}

// citation is one passage as the evidence numbers it: "[n] source".
var citation = regexp.MustCompile(`\[(\d+)\] (\S+) score=`)

// cited lists every passage shown as evidence, in order, as "[n] source".
func cited(shown string) []string {
	var out []string
	for _, m := range citation.FindAllStringSubmatch(shown, -1) {
		out = append(out, "["+m[1]+"] "+m[2])
	}
	return out
}

// answerHits is the evidence of answer i: two passages of its own, whose IDs
// and sources carry i, so that no other answer retrieves them.
func answerHits(i int) []index.Hit {
	hits := makeHits(2)
	for j := range hits {
		hits[j].Chunk.ID = fmt.Sprintf("answer-%d-%d", i, j+1)
		hits[j].Chunk.Source = fmt.Sprintf("doc%d-%d.md", i, j+1)
		hits[j].Chunk.Body = fmt.Sprintf("body %d-%d", i, j+1)
		hits[j].Chunk.Text = fmt.Sprintf("text %d-%d", i, j+1)
	}
	return hits
}

func TestAnswersAreIndependent(t *testing.T) {
	// Run under -race. Thirty-two answers share one retriever, and each is
	// shown its own evidence, numbered from [1] on its own: answer i asks for
	// two passages that no other answer retrieves, so one ledger shared by
	// them all would number a later answer's from [3] on. No sink is passed:
	// one is optional.
	const answers = 32
	questions := make([]string, answers)
	byQuery := make(map[string][]index.Hit, answers)
	for i := range answers {
		questions[i] = fmt.Sprintf("what does document %d say?", i+1)
		byQuery[questions[i]] = answerHits(i + 1)
	}
	ret := &fakeRetriever{byQuery: byQuery}
	var wg sync.WaitGroup
	failures := make([]error, answers)
	shown := make([]string, answers)
	for i := range failures {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
			a, err := newAnswerWith(answerOptions(ret), stub, nil)
			if err != nil {
				failures[i] = err
				return
			}
			res, err := a.Run(context.Background(), nil, questions[i], StreamHooks{})
			if err != nil {
				failures[i] = err
				return
			}
			// evidenceShown would fail the test, which only this goroutine may.
			if len(stub.got) < 2 || stub.got[1].Role != messages.RoleHuman {
				failures[i] = errors.New("the model received no question with the evidence")
				return
			}
			if got, want := hitSources(res.Hits), []string{fmt.Sprintf("doc%d-1.md", i+1), fmt.Sprintf("doc%d-2.md", i+1)}; !slices.Equal(got, want) {
				failures[i] = fmt.Errorf("the answer retrieved %v, want its own two passages %v", got, want)
			}
			shown[i] = stub.got[1].Content
		}(i)
	}
	wg.Wait()
	for i := range failures {
		if failures[i] != nil {
			t.Fatalf("answer %d: %v", i+1, failures[i])
		}
		want := []string{fmt.Sprintf("[1] doc%d-1.md", i+1), fmt.Sprintf("[2] doc%d-2.md", i+1)}
		if got := cited(shown[i]); !slices.Equal(got, want) {
			t.Errorf("answer %d was shown the citations %q, want %q and nothing else: its own two passages, numbered from [1]", i+1, got, want)
		}
	}
	ret.mu.Lock()
	defer ret.mu.Unlock()
	if ret.withHistoryCalls != answers {
		t.Errorf("the retriever was asked with a history %d times, want %d: once per answer", ret.withHistoryCalls, answers)
	}
}

func TestEachRunStartsItsCitationsAtOne(t *testing.T) {
	// One AnswerRunner answers twice. The second answer's evidence is
	// numbered from [1] again, whatever the first one cited.
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
	a := stubAnswer(t, ret, stub, nil, nil)

	if _, err := a.Run(context.Background(), nil, "first question", StreamHooks{}); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if ev := evidenceShown(t, stub); !strings.Contains(ev, "[1] doc1.md") || !strings.Contains(ev, "[2] doc2.md") {
		t.Fatalf("the first answer was shown %q, want doc1 as [1] and doc2 as [2]", ev)
	}

	// The next answer retrieves a chunk the first one never saw, first.
	ret.mu.Lock()
	ret.hits = []index.Hit{makeHits(3)[2], makeHits(2)[0]}
	ret.mu.Unlock()
	stub.msgs = []messages.Message{messages.AI("second [1]")}
	res, err := a.Run(context.Background(), nil, "second question", StreamHooks{})
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	ev := evidenceShown(t, stub)
	i1, i2 := strings.Index(ev, "[1] doc3.md"), strings.Index(ev, "[2] doc1.md")
	if i1 < 0 || i2 < 0 || strings.Contains(ev, "[3]") {
		t.Fatalf("the second answer was shown %q, want doc3 as [1] and doc1 as [2]: a fresh ledger for every call", ev)
	}
	if len(res.Hits) != 2 || res.Hits[0].Chunk.Source != "doc3.md" {
		t.Fatalf("the second answer returned %+v, want the two hits of its own retrieval in their order", hitSources(res.Hits))
	}
}

func hitSources(hits []index.Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Chunk.Source
	}
	return out
}

func TestActiveLangIsCarried(t *testing.T) {
	cases := []struct {
		name     string
		lang     string // the configured language
		active   string // the language carried from the answer before
		question string
		want     string
	}{
		{"no carried language and an ambiguous question: the configured language answers", "zh", "", "123?", "zh"},
		{"a clear English question answers in English", "zh", "", "What is the retry policy?", "en"},
		{"the carried language holds for an ambiguous question", "en", "zh", "123?", "zh"},
		{"a clear question in another language replaces the carried one", "en", "zh", "What is the retry policy?", "en"},
	}
	directives := map[string]string{"en": answerDirectiveEn, "zh": answerDirectiveZh}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ret := &fakeRetriever{hits: makeHits(1)}
			stub := &stubInvoker{msgs: []messages.Message{messages.AI("ok")}}
			a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) {
				o.Lang, o.ActiveLang = c.lang, c.active
			})
			res, err := a.Run(context.Background(), nil, c.question, StreamHooks{})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.ActiveLang != c.want {
				t.Errorf("the answer reports the language %q, want %q", res.ActiveLang, c.want)
			}
			last := stub.got[len(stub.got)-1]
			if want := c.question + "\n\n" + directives[c.want]; last.Content != want {
				t.Errorf("the model was asked %q, want %q: the directive of the answer's language", last.Content, want)
			}
		})
	}
}

func TestContextIsPlacedBeforeTheEvidence(t *testing.T) {
	// The host's conversation memory stands where the session block stood:
	// after the question, as session facts, and before the evidence header.
	const memory = "USER_PREFS: prefers concise answers"
	ret := &fakeRetriever{hits: makeHits(1)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("ok")}}
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) { o.Context = memory })

	if _, err := a.Run(context.Background(), nil, "what?", StreamHooks{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	shown := evidenceShown(t, stub)
	question := strings.Index(shown, "Question:\nwhat?")
	facts := strings.Index(shown, "Session facts:\n"+memory)
	evidence := strings.Index(shown, "Evidence:\n")
	if question < 0 || facts <= question || evidence <= facts {
		t.Fatalf("the model was shown %q, want the question, then the context as session facts, then the evidence header", shown)
	}

	// Without a context there is no facts block at all.
	stub.got = nil
	a = stubAnswer(t, ret, stub, nil, nil)
	if _, err := a.Run(context.Background(), nil, "what?", StreamHooks{}); err != nil {
		t.Fatalf("Run without a context: %v", err)
	}
	if shown := evidenceShown(t, stub); strings.Contains(shown, "Session facts:") {
		t.Fatalf("without a context the model was still shown a facts block: %q", shown)
	}
}

func TestDirectAnswerComesFromTheIntentModel(t *testing.T) {
	// Ruling P83. The classifier's model says the message is smalltalk; the
	// direct answer is the intent model's when the options name one, and the
	// chat model's otherwise. The chat model classifies in both cases.
	const classification = `{"intent":"direct","reason":"test reason"}`
	newChat := func() *completionModel {
		return newCompletionModel(func(ctx context.Context, system, user string) (string, error) {
			if strings.Contains(system, "Classify the user message") {
				return classification, nil
			}
			return "from the chat model", nil
		})
	}
	newIntentModel := func() *completionModel {
		return newCompletionModel(func(ctx context.Context, system, user string) (string, error) {
			return "from the intent model", nil
		})
	}

	t.Run("an intent model serves the direct answer", func(t *testing.T) {
		chat, intentModel := newChat(), newIntentModel()
		ret := &fakeRetriever{}
		stub := &stubInvoker{msgs: []messages.Message{messages.AI("the agent must not be asked")}}
		a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) {
			o.Model, o.IntentModel = chat, intentModel
			o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(CompleteWith(chat)))
		})
		res, err := a.Run(context.Background(), nil, "hello", StreamHooks{})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Answer != "from the intent model" {
			t.Errorf("the direct answer is %q, want the intent model's", res.Answer)
		}
		if got := intentModel.callCount(); got != 1 {
			t.Errorf("the intent model was called %d times, want 1: the direct answer", got)
		}
		if got := chat.callCount(); got != 1 || !strings.Contains(chat.calls[0][0], "Classify the user message") {
			t.Errorf("the chat model's calls are %q, want the classification alone: it does not serve the direct answer", chat.calls)
		}
		if stub.got != nil {
			t.Errorf("a direct answer asked the agent for %#v, want none: it needs no evidence", stub.got)
		}
		if got := ret.withHistoryCalls + ret.quickCalls + ret.searchCalls; got != 0 {
			t.Errorf("a direct answer made %d retriever calls, want none", got)
		}
	})

	t.Run("without an intent model the chat model serves it", func(t *testing.T) {
		chat := newChat()
		stub := &stubInvoker{}
		a := stubAnswer(t, &fakeRetriever{}, stub, nil, func(o *AnswerOptions) {
			o.Model = chat
			o.Classifier = intent.New("adaptive", "en", intent.CompleteFunc(CompleteWith(chat)))
		})
		res, err := a.Run(context.Background(), nil, "hello", StreamHooks{})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Answer != "from the chat model" {
			t.Errorf("the direct answer is %q, want the chat model's", res.Answer)
		}
		if got := chat.callCount(); got != 2 {
			t.Errorf("the chat model was called %d times, want 2: the classification, then the direct answer", got)
		}
	})
}

func TestNewAnswerNeedsAModelAndARetriever(t *testing.T) {
	if _, err := NewAnswer(AnswerOptions{}); err == nil || !strings.Contains(err.Error(), "Model") {
		t.Errorf("NewAnswer without a Model returned %v, want an error that names Model", err)
	}
	model := newCompletionModel(func(context.Context, string, string) (string, error) { return "ok", nil })
	if _, err := NewAnswer(AnswerOptions{Model: model}); err == nil || !strings.Contains(err.Error(), "Retriever") {
		t.Errorf("NewAnswer without a Retriever returned %v, want an error that names Retriever", err)
	}
}

func TestNewAnswerBuildsTheConfiguredAgent(t *testing.T) {
	model := func() *scriptedChatModel {
		return &scriptedChatModel{rounds: []modelRound{{text: "ok"}}}
	}
	build := func(agentType string) (AnswerRunner, error) {
		opts := answerOptions(&fakeRetriever{hits: makeHits(1)})
		opts.Model = model()
		opts.Agent = agentType
		return NewAnswer(opts)
	}
	// An empty Agent keeps the legacy react path. Every named agent builds.
	for _, agentType := range []string{"", "react", "deep", "woca"} {
		if _, err := build(agentType); err != nil {
			t.Errorf("NewAnswer with Agent %q: %v, want an answer", agentType, err)
		}
	}
	if _, err := build("fancy"); err == nil || !strings.Contains(err.Error(), `unsupported agent type "fancy"`) {
		t.Errorf("NewAnswer with Agent %q returned %v, want the error that names it", "fancy", err)
	}
}

func TestCompleteWith(t *testing.T) {
	if CompleteWith(nil) != nil {
		t.Fatal("CompleteWith(nil) returned a function, want nil: no model means no completion")
	}

	model := newCompletionModel(func(ctx context.Context, system, user string) (string, error) { return "a reply", nil })
	complete := CompleteWith(model)
	if complete == nil {
		t.Fatal("CompleteWith(model) returned nil")
	}
	got, err := complete(context.Background(), "the system", "the user")
	if err != nil || got != "a reply" {
		t.Fatalf("the completion returned %q, %v, want the model's reply", got, err)
	}
	if want := [][2]string{{"the system", "the user"}}; len(model.calls) != 1 || model.calls[0] != want[0] {
		t.Fatalf("the model was asked %q, want the system prompt and the user text as two messages", model.calls)
	}

	boom := errors.New("the endpoint is down")
	failing := CompleteWith(newCompletionModel(func(context.Context, string, string) (string, error) { return "", boom }))
	if _, err := failing(context.Background(), "s", "u"); !errors.Is(err, boom) {
		t.Errorf("a failing model gave %v, want an error that wraps its own", err)
	}
	// An empty reply is an error, so the pipeline fails open to plain
	// retrieval instead of searching nothing. A reply of spaces is not empty:
	// it is passed on as it is.
	empty := CompleteWith(newCompletionModel(func(context.Context, string, string) (string, error) { return "", nil }))
	if _, err := empty(context.Background(), "s", "u"); err == nil {
		t.Error("an empty reply gave no error, want one")
	}
	spaces := CompleteWith(newCompletionModel(func(context.Context, string, string) (string, error) { return "  ", nil }))
	if got, err := spaces(context.Background(), "s", "u"); err != nil || got != "  " {
		t.Errorf("a reply of spaces gave %q, %v, want it passed on unchanged", got, err)
	}
}

func TestNilSinkIsAllowedAndEvidenceIsStillPublished(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("ok")}}
	var published [][]index.Hit
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) {
		o.OnEvidence = func(hits []index.Hit) { published = append(published, hits) }
	})
	res, err := a.Run(context.Background(), nil, "what?", StreamHooks{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(published) != 1 || !sameSources(published[0], []string{"doc1.md", "doc2.md"}) {
		t.Fatalf("OnEvidence received %v, want the two hits once, in rank order", published)
	}
	if !sameSources(res.Hits, []string{"doc1.md", "doc2.md"}) {
		t.Fatalf("the answer returned %v, want the hits of its retrieval", hitSources(res.Hits))
	}
}

func sameSources(hits []index.Hit, want []string) bool {
	return strings.Join(hitSources(hits), ",") == strings.Join(want, ",")
}

// The tests below are those of the answer path that predate the per-answer
// object. Their assertions are as they were; each builds its answer with
// newAnswerWith instead of a struct literal.

func TestLastAIAnswer(t *testing.T) {
	out := []messages.Message{
		messages.AI("first"),
		messages.Human("q"),
		messages.AI(""), // empty AI messages must be skipped
		messages.AI("last answer"),
		messages.System("sys"),
	}
	if got := lastAIAnswer(out); got != "last answer" {
		t.Fatalf("lastAIAnswer = %q, want last answer", got)
	}

	if got := lastAIAnswer([]messages.Message{messages.AI("real"), messages.AI("")}); got != "real" {
		t.Fatalf("lastAIAnswer with trailing empty = %q, want real", got)
	}
	if got := lastAIAnswer([]messages.Message{messages.Human("only")}); got != "" {
		t.Fatalf("lastAIAnswer with no AI = %q, want empty", got)
	}
}

func TestBuildMessagesHistoryTruncation(t *testing.T) {
	history := make([]Turn, 25)
	for i := range history {
		history[i] = Turn{Role: "user", Content: fmt.Sprintf("turn-%d", i)}
	}
	msgs := buildMessages(history, "question")
	// 1 system + 20 kept turns + 1 question.
	if len(msgs) != 22 {
		t.Fatalf("len(msgs) = %d, want 22", len(msgs))
	}
	if msgs[0].Role != messages.RoleSystem {
		t.Fatalf("first message role = %q, want system", msgs[0].Role)
	}
	if msgs[1].Content != "turn-5" {
		t.Fatalf("first kept turn = %q, want turn-5", msgs[1].Content)
	}
	if last := msgs[len(msgs)-1]; last.Role != messages.RoleHuman || last.Content != "question" {
		t.Fatalf("last message = %#v, want human question", last)
	}
}

func TestBuildMessagesRoleMapping(t *testing.T) {
	history := []Turn{
		{Role: "user", Content: "u1"},
		{Role: "assistant", Content: "a1"},
		{Role: "tool", Content: "ignored"},
	}
	msgs := buildMessages(history, "q")
	// 1 system + 2 recognised turns + 1 question; the "tool" turn is dropped.
	if len(msgs) != 4 {
		t.Fatalf("len(msgs) = %d, want 4", len(msgs))
	}
	if msgs[1].Role != messages.RoleHuman || msgs[1].Content != "u1" {
		t.Fatalf("msgs[1] = %#v", msgs[1])
	}
	if msgs[2].Role != messages.RoleAI || msgs[2].Content != "a1" {
		t.Fatalf("msgs[2] = %#v", msgs[2])
	}
}

func TestFallbackAnswer(t *testing.T) {
	hits := makeHits(5)
	got := fallbackAnswer(hits, errors.New("offline"), i18n.LangEn)
	if !strings.Contains(got, "LLM unavailable (offline); showing retrieved evidence instead.") {
		t.Fatalf("missing fallback note: %q", got)
	}
	for _, c := range []string{"[1]", "[2]", "[3]"} {
		if !strings.Contains(got, c) {
			t.Fatalf("fallback missing citation %s: %q", c, got)
		}
	}
	if strings.Contains(got, "[4]") {
		t.Fatalf("fallback must list only the top 3 hits: %q", got)
	}
}

func TestFallbackAnswerNoHits(t *testing.T) {
	got := fallbackAnswer(nil, errors.New("x"), i18n.LangEn)
	if !strings.Contains(got, "(no matching evidence)") {
		t.Fatalf("fallback with no hits = %q", got)
	}
}

func TestAskReturnsAgentAnswer(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	sink := newSink()
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("grounded [1]")}}
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) { o.Sink = sink })

	res, err := a.Run(context.Background(), nil, "what?", StreamHooks{})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if answer != "grounded [1]" {
		t.Fatalf("answer = %q", answer)
	}
	if len(hits) != 2 {
		t.Fatalf("len(hits) = %d, want 2", len(hits))
	}
	if len(sink.Get()) != 2 {
		t.Fatal("Ask did not publish hits to the sink")
	}
	if ret.withHistoryCalls != 1 {
		t.Fatalf("SearchWithHistory calls = %d, want 1", ret.withHistoryCalls)
	}
	if ret.gotQuery != "what?" || ret.gotK != testTopK {
		t.Fatalf("retriever args = (%q, %d)", ret.gotQuery, ret.gotK)
	}
	if stub.got == nil || len(stub.got) < 2 || stub.got[0].Role != messages.RoleSystem {
		t.Fatalf("agent did not receive built messages: %#v", stub.got)
	}
}

func TestAskConvertsHistoryToRetrievalTurns(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(1)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("ok")}}
	a := stubAnswer(t, ret, stub, nil, nil)

	history := []Turn{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "second"},
		{Role: "user", Content: "third"},
	}
	if _, err := a.Run(context.Background(), history, "follow up", StreamHooks{}); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	want := []retrieval.Turn{
		{Role: "user", Content: "first"},
		{Role: "assistant", Content: "second"},
		{Role: "user", Content: "third"},
	}
	if len(ret.gotHistory) != len(want) {
		t.Fatalf("history turns = %d, want %d", len(ret.gotHistory), len(want))
	}
	for i := range want {
		if ret.gotHistory[i] != want[i] {
			t.Fatalf("turn[%d] = %#v, want %#v", i, ret.gotHistory[i], want[i])
		}
	}
}

func TestAskInjectsEvidenceBeforeHistory(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("ok")}}
	a := stubAnswer(t, ret, stub, nil, nil)

	history := []Turn{{Role: "user", Content: "earlier"}}
	if _, err := a.Run(context.Background(), history, "what?", StreamHooks{}); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	got := stub.got
	// system + evidence + history + final question.
	if len(got) < 4 {
		t.Fatalf("want system + evidence + history + question, got %d: %#v", len(got), got)
	}
	if got[0].Role != messages.RoleSystem {
		t.Fatalf("first message role = %q, want system", got[0].Role)
	}
	// The budget-trimmed parts (question + evidence) are injected as a Human
	// message before the history so citations reach the model.
	minQ := "Question:\nwhat?"
	if got[1].Role != messages.RoleHuman || !strings.Contains(got[1].Content, minQ) {
		t.Fatalf("question not injected before history: %#v", got[1])
	}
	if len(got[1].Content) <= len(minQ) {
		t.Fatalf("evidence missing from injected message: %q", got[1].Content)
	}
	if got[2].Content != "earlier" {
		t.Fatalf("history turn not after evidence: %#v", got[2])
	}
	last := got[len(got)-1]
	if last.Role != messages.RoleHuman || !strings.HasPrefix(last.Content, "what?\n\n") {
		t.Fatalf("last message = %#v, want final human question", last)
	}
	if last.Content != "what?\n\n"+answerDirectiveEn {
		t.Fatalf("last message directive = %q, want %q", last.Content, answerDirectiveEn)
	}
}

func TestAskFallbackOnInvokeError(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{err: errors.New("offline")}
	a := stubAnswer(t, ret, stub, nil, nil)

	res, err := a.Run(context.Background(), nil, "q", StreamHooks{})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("Ask must not surface LLM errors: %v", err)
	}
	if !strings.Contains(answer, "LLM unavailable (offline)") {
		t.Fatalf("expected fallback, got %q", answer)
	}
	if len(hits) != 2 {
		t.Fatal("hits must still be returned on fallback")
	}
}

func TestAskFallbackOnEmptyAnswer(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("")}}
	a := stubAnswer(t, ret, stub, nil, nil)

	res, err := a.Run(context.Background(), nil, "q", StreamHooks{})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if !strings.Contains(answer, "LLM unavailable") {
		t.Fatalf("expected fallback on empty answer, got %q", answer)
	}
	if len(hits) != 2 {
		t.Fatal("hits must still be returned on fallback")
	}
}

func TestAskFallbackOnNoAIMessage(t *testing.T) {
	ret := &fakeRetriever{hits: makeHits(2)}
	stub := &stubInvoker{msgs: []messages.Message{messages.Human("no ai")}}
	a := stubAnswer(t, ret, stub, nil, nil)

	res, err := a.Run(context.Background(), nil, "q", StreamHooks{})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if !strings.Contains(answer, "LLM unavailable") || !strings.Contains(answer, "no AI message") {
		t.Fatalf("expected no-AI fallback, got %q", answer)
	}
	if len(hits) != 2 {
		t.Fatal("hits must still be returned on fallback")
	}
}

func TestAskFallbackOnRetrieverError(t *testing.T) {
	boom := errors.New("db down")
	ret := &fakeRetriever{err: boom}
	stub := &stubInvoker{msgs: []messages.Message{messages.AI("unused")}}
	sink := newSink()
	a := stubAnswer(t, ret, stub, nil, func(o *AnswerOptions) { o.Sink = sink })

	res, err := a.Run(context.Background(), nil, "q", StreamHooks{})
	answer, hits := res.Answer, res.Hits
	if err != nil {
		t.Fatalf("Ask must not surface errors: %v", err)
	}
	if !strings.Contains(answer, "LLM unavailable") || !strings.Contains(answer, "db down") {
		t.Fatalf("expected fallback mentioning cause, got %q", answer)
	}
	if hits == nil {
		t.Fatal("hits must be non-nil on fallback")
	}
	if sink.Get() == nil {
		t.Fatal("sink must hold non-nil hits on fallback")
	}
	if stub.got != nil {
		t.Fatal("agent must not run when retrieval fails")
	}
}
