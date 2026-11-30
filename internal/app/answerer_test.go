package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/retrieval"
	"github.com/ProjAnvil/kbcli/internal/session"
)

// The answerer is what the TUI takes: all four interfaces, and nothing the TUI
// does not know.
var (
	_ agent.Answerer             = (*answerer)(nil)
	_ agent.StreamAnswerer       = (*answerer)(nil)
	_ agent.HookedStreamAnswerer = (*answerer)(nil)
	_ agent.MetaAnswerer         = (*answerer)(nil)
)

// appRetriever is a retrieval.TracedRetriever that finds nothing: the
// answerer hands it to the runner and never calls it itself.
type appRetriever struct{}

func (*appRetriever) Search(context.Context, string, int) ([]index.Hit, error) {
	return nil, nil
}

func (*appRetriever) SearchQuick(context.Context, string, int) ([]index.Hit, error) {
	return nil, nil
}

func (*appRetriever) SearchWithHistory(context.Context, string, int, []retrieval.Turn) ([]index.Hit, error) {
	return nil, nil
}

func (*appRetriever) Run(context.Context, retrieval.Settings, retrieval.Input) (retrieval.Result, error) {
	return retrieval.Result{}, nil
}

// sessionSnapshot is what the session held when a runner was asked.
type sessionSnapshot struct {
	turns []session.Turn
	block string
}

// runnerAsk is one Run the answerer made on a runner.
type runnerAsk struct {
	history  []agent.Turn
	question string
	hooks    agent.StreamHooks
	atStart  sessionSnapshot
}

// runnerStub stands in for agent.NewAnswer: it records what each runner was
// built with and what it was asked, and answers as the test says.
type runnerStub struct {
	mu     sync.Mutex
	sess   *session.Store // snapshotted when a Run begins
	built  []agent.AnswerOptions
	asks   []runnerAsk
	result agent.AnswerResult // what Run returns
	err    error              // the error Run returns
	block  bool               // Run waits until ctx is done and returns ctx.Err()
}

func (s *runnerStub) build(opts agent.AnswerOptions) (agent.AnswerRunner, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.built = append(s.built, opts)
	return stubRunner{s}, nil
}

func (s *runnerStub) run(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (agent.AnswerResult, error) {
	s.mu.Lock()
	ask := runnerAsk{history: history, question: question, hooks: hooks}
	if s.sess != nil {
		ask.atStart = sessionSnapshot{turns: s.sess.Turns(), block: s.sess.ContextBlock()}
	}
	s.asks = append(s.asks, ask)
	result, err, block := s.result, s.err, s.block
	s.mu.Unlock()
	if block {
		<-ctx.Done()
		return agent.AnswerResult{}, ctx.Err()
	}
	return result, err
}

// optionsBuilt returns what the runner of the i-th answer was built with.
func (s *runnerStub) optionsBuilt(t *testing.T, i int) agent.AnswerOptions {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.built) {
		t.Fatalf("the answerer built %d runners, so there is none for answer %d", len(s.built), i+1)
	}
	return s.built[i]
}

// ask returns the i-th Run.
func (s *runnerStub) ask(t *testing.T, i int) runnerAsk {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.asks) {
		t.Fatalf("the answerer made %d runs, so there is no run %d", len(s.asks), i+1)
	}
	return s.asks[i]
}

// counts returns how many runners were built and how many runs were made.
func (s *runnerStub) counts() (built, asks int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.built), len(s.asks)
}

// stubRunner is one runner the runnerStub built.
type stubRunner struct{ stub *runnerStub }

func (r stubRunner) Run(ctx context.Context, history []agent.Turn, question string, hooks agent.StreamHooks) (agent.AnswerResult, error) {
	return r.stub.run(ctx, history, question, hooks)
}

// stubAnswerRunner makes every answerer of the test build its runners from
// stub. The real builder is put back when the test ends.
func stubAnswerRunner(t *testing.T, stub *runnerStub) {
	t.Helper()
	newAnswerRunner = stub.build
	t.Cleanup(func() { newAnswerRunner = agent.NewAnswer })
}

// testSession opens an enabled session store in a temporary directory, with
// the given options beside the ones config.Default() gives a session: facts
// on, and the last five turns in the context block.
func testSession(t *testing.T, complete func(ctx context.Context, system, user string) (string, error), opts session.Options) *session.Store {
	t.Helper()
	opts.Dir, opts.Workspace = sessionDir(t), t.TempDir()
	opts.Enabled, opts.Complete, opts.FactsEnabled, opts.MemoryTopK = true, complete, true, 5
	st, err := session.Open(opts)
	if err != nil {
		t.Fatalf("open the session: %v", err)
	}
	return st
}

// sessionDir is a folder for a session file. The extraction and compaction
// of an answer run in the background and save into it; a test may end while
// they still do, so the folder is removed once nothing writes to it anymore.
func sessionDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kbcli-session-")
	if err != nil {
		t.Fatalf("make a folder for the session: %v", err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		for {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("remove the session folder %s: %v", dir, err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	return dir
}

// turnTexts lists the role and content of each turn of a session.
func turnTexts(turns []session.Turn) [][2]string {
	out := make([][2]string, len(turns))
	for i, turn := range turns {
		out[i] = [2]string{turn.Role, turn.Content}
	}
	return out
}

// savedTurns reads the turns the session file on disk holds.
func savedTurns(t *testing.T, sess *session.Store) [][2]string {
	t.Helper()
	data, err := os.ReadFile(sess.Path())
	if err != nil {
		t.Fatalf("read the session file: %v", err)
	}
	var saved session.Session
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("parse the session file: %v", err)
	}
	return turnTexts(saved.Turns)
}

// waitFor fails the test unless cond holds within a few seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within 10 seconds", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestAnswererSatisfiesTheTUIInterfaces(t *testing.T) {
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(testConfig(t), &appRetriever{}, t.TempDir(), agent.NewSink(), nil)
	if _, ok := a.(agent.StreamAnswerer); !ok {
		t.Errorf("a %T is no agent.StreamAnswerer", a)
	}
	if _, ok := a.(agent.HookedStreamAnswerer); !ok {
		t.Errorf("a %T is no agent.HookedStreamAnswerer", a)
	}
	if _, ok := a.(agent.MetaAnswerer); !ok {
		t.Errorf("a %T is no agent.MetaAnswerer", a)
	}
	// Nothing is built until a question is asked: the runner of an answer
	// carries that answer's context and language.
	if built, asks := stub.counts(); built != 0 || asks != 0 {
		t.Errorf("the answerer built %d runners and made %d runs before any question, want none", built, asks)
	}
}

func TestAnswererRecordsTheSessionAroundTheAnswer(t *testing.T) {
	// Ruling P81, in today's order: the user turn, the background extraction
	// and compaction, then the call with the session's context; the assistant
	// turn and the save once it answered.
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &runnerStub{sess: sess}
	stubAnswerRunner(t, stub)
	stub.result = agent.AnswerResult{
		Answer:     "the answer",
		Hits:       []index.Hit{{Rank: 1, Chunk: index.Chunk{ID: "id-1", Source: "doc1.md"}}},
		ActiveLang: "en",
	}
	sink := agent.NewSink()
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), sink, sess)
	history := []agent.Turn{{Role: "user", Content: "earlier"}}
	answer, hits, err := a.Ask(context.Background(), history, "the question")
	if err != nil || answer != "the answer" || len(hits) != 1 {
		t.Fatalf("Ask returned %q, %d hits and %v, want the runner's answer and hits", answer, len(hits), err)
	}

	if built, asks := stub.counts(); built != 1 || asks != 1 {
		t.Fatalf("the answerer built %d runners and made %d runs, want 1 and 1", built, asks)
	}
	run := stub.ask(t, 0)
	if run.question != "the question" || !reflect.DeepEqual(run.history, history) {
		t.Errorf("the runner was asked %q with the history %v, want the question and the history as given", run.question, run.history)
	}
	if run.hooks.OnDelta != nil || run.hooks.OnReset != nil {
		t.Errorf("Ask passed the hooks %v and %v, want none: it is the Invoke path", run.hooks.OnDelta != nil, run.hooks.OnReset != nil)
	}
	// When the call began the session held the user turn alone.
	if want := [][2]string{{"user", "the question"}}; !reflect.DeepEqual(turnTexts(run.atStart.turns), want) {
		t.Errorf("the session held %v when the call began, want %v", turnTexts(run.atStart.turns), want)
	}
	opts := stub.optionsBuilt(t, 0)
	if opts.Context == "" || !strings.Contains(opts.Context, "the question") {
		t.Errorf("the runner was built with the context %q, want the session's context block once the user turn is in", opts.Context)
	}
	if opts.Context != run.atStart.block {
		t.Errorf("the runner was built with the context %q, want the session's block as it stood at the call: %q", opts.Context, run.atStart.block)
	}
	if opts.ActiveLang != "en" || opts.Lang != cfg.Language || opts.Sink != sink {
		t.Errorf("the runner was built with ActiveLang %q, Lang %q and the sink of the window %t, want the configured language at first and the window's sink", opts.ActiveLang, opts.Lang, opts.Sink == sink)
	}
	// After the answer the session holds both turns, in memory and on disk.
	want := [][2]string{{"user", "the question"}, {"assistant", "the answer"}}
	if got := turnTexts(sess.Turns()); !reflect.DeepEqual(got, want) {
		t.Errorf("after the answer the session holds %v, want %v", got, want)
	}
	if got := savedTurns(t, sess); !reflect.DeepEqual(got, want) {
		t.Errorf("after the answer the file holds %v, want %v: the answer is saved at once", got, want)
	}
}

func TestAnswererCarriesTheLanguageAndPublishesTheMeta(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{CompactAfterTurns: 1, RecentContextTurns: 1})
	// One fact and a summary are in the session before any answer: the meta
	// of the answer reports both, as the runner's did.
	if n := sess.ExtractFacts(context.Background(), "we decided to use gRPC for the API"); n != 1 {
		t.Fatalf("the session extracted %d facts, want 1", n)
	}
	sess.AddTurn("user", "first question")
	sess.AddTurn("assistant", "first answer")
	if !sess.Compact(context.Background()) {
		t.Fatal("the session did not compact two turns with a threshold of one")
	}

	stub := &runnerStub{sess: sess}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	asMeta := a.(agent.MetaAnswerer)

	stub.result = agent.AnswerResult{Answer: "第一", ActiveLang: "zh", Meta: agent.AnswerMeta{Intent: "rag", IntentEngine: "llm"}}
	if _, _, err := a.Ask(context.Background(), nil, "重试策略是什么？"); err != nil {
		t.Fatalf("first Ask: %v", err)
	}
	if meta := asMeta.LastMeta(); meta.Intent != "rag" || meta.IntentEngine != "llm" || meta.FactsCount != 1 || !meta.HasSummary {
		t.Errorf("LastMeta() = %+v, want the runner's diagnostics with one fact and a summary from the session", meta)
	}

	// The language of the first answer is carried into the second.
	if _, _, err := a.Ask(context.Background(), nil, "and 123?"); err != nil {
		t.Fatalf("second Ask: %v", err)
	}
	if got := stub.optionsBuilt(t, 1).ActiveLang; got != "zh" {
		t.Errorf("the second runner was built with ActiveLang %q, want zh: the language of the answer before", got)
	}
}

func TestAnswererCancelledRunWritesNoAssistantTurn(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &runnerStub{sess: sess}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	asMeta := a.(agent.MetaAnswerer)

	// An answer before the cancelled one, so that a meta is published.
	stub.result = agent.AnswerResult{Answer: "answered", Meta: agent.AnswerMeta{Intent: "rag"}}
	if _, _, err := a.Ask(context.Background(), nil, "first question"); err != nil {
		t.Fatalf("first Ask: %v", err)
	}

	stub.block = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := a.(agent.StreamAnswerer).AskStream(ctx, nil, "second question", func(string) {})
		done <- err
	}()
	waitFor(t, "the second run to begin", func() bool {
		_, asks := stub.counts()
		return asks == 2
	})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the cancelled Ask returned %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled Ask did not return within 10 seconds")
	}

	// The user turn is in; there is no assistant turn for a cancelled run.
	want := [][2]string{{"user", "first question"}, {"assistant", "answered"}, {"user", "second question"}}
	if got := turnTexts(sess.Turns()); !reflect.DeepEqual(got, want) {
		t.Errorf("after the cancelled run the session holds %v, want %v", got, want)
	}
	if meta := asMeta.LastMeta(); meta.Intent != "rag" || meta.FactsCount != 0 {
		t.Errorf("after the cancelled run LastMeta() = %+v, want the meta of the answer before: a run cancelled before it answered publishes none", meta)
	}
}

func TestAnswererAlreadyCancelledAsksNothing(t *testing.T) {
	// A context cancelled before the call records no turn, as the runner's
	// own check before it tracked the turn did.
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &runnerStub{sess: sess}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	answer, hits, err := a.Ask(ctx, nil, "a question")
	if !errors.Is(err, context.Canceled) || answer != "" || hits != nil {
		t.Errorf("a cancelled Ask returned %q, %v and %v, want nothing and context.Canceled", answer, hits, err)
	}
	if built, asks := stub.counts(); built != 0 || asks != 0 {
		t.Errorf("the answerer built %d runners and made %d runs for a cancelled Ask, want none", built, asks)
	}
	if turns := sess.Turns(); len(turns) != 0 {
		t.Errorf("a cancelled Ask recorded the turns %v, want none", turnTexts(turns))
	}
}

func TestAnswererPassesTheHooksThrough(t *testing.T) {
	cfg := testConfig(t)
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), nil)
	streamed, ok := a.(agent.HookedStreamAnswerer)
	if !ok {
		t.Fatalf("a %T cannot be asked to stream with hooks", a)
	}

	if _, _, err := a.Ask(context.Background(), nil, "one"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if hooks := stub.ask(t, 0).hooks; hooks.OnDelta != nil || hooks.OnReset != nil {
		t.Errorf("Ask passed an OnDelta %t and an OnReset %t, want none: it is the Invoke path", hooks.OnDelta != nil, hooks.OnReset != nil)
	}

	if _, _, err := a.(agent.StreamAnswerer).AskStream(context.Background(), nil, "two", func(string) {}); err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if hooks := stub.ask(t, 1).hooks; hooks.OnDelta == nil || hooks.OnReset != nil {
		t.Errorf("AskStream passed an OnDelta %t and an OnReset %t, want OnDelta alone", hooks.OnDelta != nil, hooks.OnReset != nil)
	}

	// The hooks the caller passes are the ones the runner is given: what it
	// pushes through them reaches the caller.
	var got []string
	resets := 0
	hooks := agent.StreamHooks{
		OnDelta: func(d string) { got = append(got, d) },
		OnReset: func() { resets++ },
	}
	if _, _, err := streamed.AskStreamHooked(context.Background(), nil, "three", hooks); err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	given := stub.ask(t, 2).hooks
	given.OnDelta("a delta")
	given.OnReset()
	if !reflect.DeepEqual(got, []string{"a delta"}) || resets != 1 {
		t.Errorf("through the hooks it passed the caller got the deltas %q and %d resets, want [a delta] and 1", got, resets)
	}
}

func TestAnswererPassesTheIntentModel(t *testing.T) {
	// Ruling P83. The intent provider's model is passed when the
	// configuration gives it one of its own, and nothing when it inherits the
	// chat model's; the classifier is built either way.
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(testConfig(t), &appRetriever{}, t.TempDir(), agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "one"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if opts := stub.optionsBuilt(t, 0); opts.Model == nil || opts.IntentModel != nil || opts.Classifier == nil {
		t.Errorf("with the intent provider inherited the runner got a model %t, an intent model %t and a classifier %t, want true, false and true", opts.Model != nil, opts.IntentModel != nil, opts.Classifier != nil)
	}

	cfg := testConfig(t)
	cfg.IntentProvider = config.ChatProviderAnthropic
	cfg.IntentModel = "intent-model"
	a = newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "two"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if opts := stub.optionsBuilt(t, 1); opts.Model == nil || opts.IntentModel == nil || opts.Classifier == nil {
		t.Errorf("with an intent provider of its own the runner got a model %t, an intent model %t and a classifier %t, want all three", opts.Model != nil, opts.IntentModel != nil, opts.Classifier != nil)
	}
}

func TestAnswererTakesItsOptionsFromTheConfig(t *testing.T) {
	cfg := testConfig(t)
	cfg.Agent = config.AgentDeep
	cfg.MaxIterations = 7
	cfg.TopK = 3
	cfg.ContextCharBudget = 9000
	cfg.ContextMaxChunkChars = 700
	cfg.TimeoutSeconds = 20
	cfg.Language = config.LangZh
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	root := t.TempDir()
	ret := &appRetriever{}
	sink := agent.NewSink()
	a := newAnswererWith(cfg, ret, root, sink, nil)
	if _, _, err := a.Ask(context.Background(), nil, "q"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	opts := stub.optionsBuilt(t, 0)
	if opts.Agent != "deep" || opts.MaxIterations != 7 || opts.TopK != 3 || opts.ContextCharBudget != 9000 || opts.ContextMaxChunkChars != 700 {
		t.Errorf("the runner was built with Agent %q, MaxIterations %d, TopK %d and budgets %d/%d, want deep, 7, 3 and 9000/700", opts.Agent, opts.MaxIterations, opts.TopK, opts.ContextCharBudget, opts.ContextMaxChunkChars)
	}
	if opts.Timeout != 20*time.Second {
		t.Errorf("the runner was built with Timeout %s, want 20s", opts.Timeout)
	}
	// With the language zh, the first answer carries it as the active one.
	if opts.Lang != "zh" || opts.ActiveLang != "zh" || opts.Root != root {
		t.Errorf("the runner was built with Lang %q, ActiveLang %q and Root %q, want zh, zh and %s", opts.Lang, opts.ActiveLang, opts.Root, root)
	}
	if opts.Retriever != ret || opts.Sink != sink {
		t.Errorf("the runner was built with the retriever %v and the sink %v, want the ones the answerer was given", opts.Retriever == ret, opts.Sink == sink)
	}
	if opts.FSDeny != nil || opts.OnEvidence != nil || opts.OnTool != nil || opts.Context != "" {
		t.Errorf("the runner was built with a deny list %v or hooks the host has not: OnEvidence %t, OnTool %t, Context %q", opts.FSDeny, opts.OnEvidence != nil, opts.OnTool != nil, opts.Context)
	}
}

func TestAnswererStartsTheBackgroundExtraction(t *testing.T) {
	// The fact extraction of the question runs in the background through the
	// session's own model, and what it finds is saved.
	cfg := testConfig(t)
	extracted := make(chan string, 4)
	complete := func(ctx context.Context, system, user string) (string, error) {
		if strings.Contains(user, "ships on Fridays") {
			extracted <- user
			return `{"facts":[{"category":"project_context","content":"ships on Fridays"}]}`, nil
		}
		return "", errors.New("nothing to say")
	}
	sess := testSession(t, complete, session.Options{})
	stub := &runnerStub{sess: sess}
	stubAnswerRunner(t, stub)
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	if _, _, err := a.Ask(context.Background(), nil, "our project ships on Fridays"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	// The meta reports the facts of before the extraction.
	if meta := a.(agent.MetaAnswerer).LastMeta(); meta.FactsCount != 0 {
		t.Errorf("the meta reports %d facts, want the 0 of before the extraction", meta.FactsCount)
	}
	select {
	case <-extracted:
	case <-time.After(10 * time.Second):
		t.Fatal("the question was not handed to the session's model within 10 seconds")
	}
	// The fact the model extracted is in the session, and then in its file.
	waitFor(t, "the extracted fact to be saved", func() bool {
		if facts := sess.ActiveFacts(); len(facts) != 1 || facts[0].Content != "ships on Fridays" {
			return false
		}
		data, err := os.ReadFile(sess.Path())
		return err == nil && strings.Contains(string(data), "ships on Fridays")
	})
}

func TestAnswererWithoutSessionMemoryPassesNoContext(t *testing.T) {
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	cfg := testConfig(t)
	cfg.SessionEnabled = false
	// A store is there, but memory is off in the configuration: nothing is
	// recorded and no context is passed.
	sess := testSession(t, nil, session.Options{})
	stub.sess = sess
	a := newAnswererWith(cfg, &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	if _, _, err := a.Ask(context.Background(), nil, "a question"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if opts := stub.optionsBuilt(t, 0); opts.Context != "" {
		t.Errorf("with memory off the runner was built with the context %q, want none", opts.Context)
	}
	if turns := sess.Turns(); len(turns) != 0 {
		t.Errorf("with memory off the session recorded %v, want nothing", turnTexts(turns))
	}

	// No store at all is the same.
	stub.sess = nil
	a = newAnswererWith(testConfig(t), &appRetriever{}, t.TempDir(), agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "another"); err != nil {
		t.Fatalf("Ask without a session: %v", err)
	}
	if opts := stub.optionsBuilt(t, 1); opts.Context != "" || opts.ActiveLang != "en" {
		t.Errorf("without a session the runner was built with the context %q and ActiveLang %q, want none and the configured language", opts.Context, opts.ActiveLang)
	}
}

func TestAnswererReportsABuilderFailure(t *testing.T) {
	// The runner of an answer is built for that answer. When it cannot be,
	// the Ask says so instead of answering.
	stub := &runnerStub{}
	stubAnswerRunner(t, stub)
	boom := errors.New("agent: create react agent: nope")
	newAnswerRunner = func(agent.AnswerOptions) (agent.AnswerRunner, error) { return nil, boom }
	sess := testSession(t, nil, session.Options{})
	a := newAnswererWith(testConfig(t), &appRetriever{}, t.TempDir(), agent.NewSink(), sess)
	answer, hits, err := a.Ask(context.Background(), nil, "a question")
	if !errors.Is(err, boom) || answer != "" || hits != nil {
		t.Errorf("Ask returned %q, %v and %v, want the builder's error and nothing else", answer, hits, err)
	}
	// The user turn was recorded before the build was attempted; a run that
	// never began writes no assistant turn.
	if turns := turnTexts(sess.Turns()); turns[len(turns)-1][0] == "assistant" {
		t.Errorf("an Ask whose runner could not be built left %v in the session, want no assistant turn", turns)
	}
}
