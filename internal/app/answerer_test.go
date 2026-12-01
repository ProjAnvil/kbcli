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

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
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

// sessionSnapshot is what the session held when an engine ask was made.
type sessionSnapshot struct {
	turns []session.Turn
	block string
}

// askRecord is one engine.Ask the answerer made.
type askRecord struct {
	req     engine.AskRequest
	hooks   engine.Hooks
	atStart sessionSnapshot
}

// engineStub stands in for engine.Ask: it records what each answer asked and
// answers as the test says, without a real index, model or download.
type engineStub struct {
	mu      sync.Mutex
	sess    *session.Store
	asks    []askRecord
	outcome engine.Outcome
	err     error
	block   bool
}

func (s *engineStub) ask(ctx context.Context, _ *engine.Engine, req engine.AskRequest, hooks engine.Hooks) (engine.Outcome, error) {
	s.mu.Lock()
	record := askRecord{req: req, hooks: hooks}
	if s.sess != nil {
		record.atStart = sessionSnapshot{turns: s.sess.Turns(), block: s.sess.ContextBlock()}
	}
	s.asks = append(s.asks, record)
	outcome, err, block := s.outcome, s.err, s.block
	s.mu.Unlock()
	if block {
		<-ctx.Done()
		return engine.Outcome{}, ctx.Err()
	}
	return outcome, err
}

func (s *engineStub) record(t *testing.T, i int) askRecord {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.asks) {
		t.Fatalf("the answerer made %d asks, so there is none for answer %d", len(s.asks), i+1)
	}
	return s.asks[i]
}

func (s *engineStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asks)
}

// stubEngine makes every answerer of the test ask this stub. The real engine
// call is put back when the test ends.
func stubEngine(t *testing.T, stub *engineStub) {
	t.Helper()
	old := engineAsk
	engineAsk = stub.ask
	t.Cleanup(func() { engineAsk = old })
}

// testAnswerer builds an answerer over a stubbed engine call. No engine is
// needed: the stub stands in for it.
func testAnswerer(t *testing.T, cfg *config.Config, sink agent.Sink, sess *session.Store) agent.Answerer {
	t.Helper()
	return newAnswerer(cfg, nil, engine.KB{ID: "test", Root: t.TempDir()}, sink, sess, nil)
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
	stub := &engineStub{}
	stubEngine(t, stub)
	a := testAnswerer(t, testConfig(t), agent.NewSink(), nil)
	if _, ok := a.(agent.StreamAnswerer); !ok {
		t.Errorf("a %T is no agent.StreamAnswerer", a)
	}
	if _, ok := a.(agent.HookedStreamAnswerer); !ok {
		t.Errorf("a %T is no agent.HookedStreamAnswerer", a)
	}
	if _, ok := a.(agent.MetaAnswerer); !ok {
		t.Errorf("a %T is no agent.MetaAnswerer", a)
	}
	// Nothing is asked until a question is asked.
	if n := stub.count(); n != 0 {
		t.Errorf("the answerer made %d asks before any question, want none", n)
	}
}

func TestAnswererRecordsTheSessionAroundTheAnswer(t *testing.T) {
	// Ruling P81, in today's order: the user turn, the background extraction
	// and compaction, then the call with the session's context; the assistant
	// turn and the save once it answered.
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	stub.outcome = engine.Outcome{
		Status:     engine.StatusAnswered,
		Answer:     "the answer",
		Hits:       []engine.Hit{{Rank: 1, ChunkID: "id-1", Text: "evidence"}},
		ActiveLang: "en",
	}
	sink := agent.NewSink()
	a := testAnswerer(t, cfg, sink, sess)
	history := []agent.Turn{{Role: "user", Content: "earlier"}}
	answer, hits, err := a.Ask(context.Background(), history, "the question")
	if err != nil || answer != "the answer" || len(hits) != 1 {
		t.Fatalf("Ask returned %q, %d hits and %v, want the engine's answer and hits", answer, len(hits), err)
	}

	if n := stub.count(); n != 1 {
		t.Fatalf("the answerer made %d asks, want 1", n)
	}
	got := stub.record(t, 0)
	if got.req.Question != "the question" || !reflect.DeepEqual(got.req.History, []engine.Turn{{Role: "user", Content: "earlier"}}) {
		t.Errorf("the engine was asked %q with the history %v, want the question and the history as given", got.req.Question, got.req.History)
	}
	if got.hooks.OnDelta != nil || got.hooks.OnReset != nil {
		t.Errorf("Ask passed hooks %v and %v, want none: it is the Invoke path", got.hooks.OnDelta != nil, got.hooks.OnReset != nil)
	}
	if want := [][2]string{{"user", "the question"}}; !reflect.DeepEqual(turnTexts(got.atStart.turns), want) {
		t.Errorf("the session held %v when the call began, want %v", turnTexts(got.atStart.turns), want)
	}
	if got.req.Context == "" || !strings.Contains(got.req.Context, "the question") {
		t.Errorf("the engine was given the context %q, want the session's context block once the user turn is in", got.req.Context)
	}
	if got.req.Context != got.atStart.block {
		t.Errorf("the engine was given the context %q, want the session's block as it stood at the call: %q", got.req.Context, got.atStart.block)
	}
	if got.req.ActiveLang != "en" || got.req.Options.Language != engine.Lang(cfg.Language) || got.req.Model == nil {
		t.Errorf("the request carried ActiveLang %q, Language %q and a model %t, want the configured language at first and a chat model", got.req.ActiveLang, got.req.Options.Language, got.req.Model != nil)
	}
	want := [][2]string{{"user", "the question"}, {"assistant", "the answer"}}
	if g := turnTexts(sess.Turns()); !reflect.DeepEqual(g, want) {
		t.Errorf("after the answer the session holds %v, want %v", g, want)
	}
	if g := savedTurns(t, sess); !reflect.DeepEqual(g, want) {
		t.Errorf("after the answer the file holds %v, want %v: the answer is saved at once", g, want)
	}
}

func TestAnswererCarriesTheLanguageAndPublishesTheMeta(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{CompactAfterTurns: 1, RecentContextTurns: 1})
	if n := sess.ExtractFacts(context.Background(), "we decided to use gRPC for the API"); n != 1 {
		t.Fatalf("the session extracted %d facts, want 1", n)
	}
	sess.AddTurn("user", "first question")
	sess.AddTurn("assistant", "first answer")
	if !sess.Compact(context.Background()) {
		t.Fatal("the session did not compact two turns with a threshold of one")
	}

	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	stub.outcome = engine.Outcome{
		Status:     engine.StatusAnswered,
		Answer:     "第一",
		ActiveLang: "zh",
		Meta:       engine.AnswerMeta{Condensed: true, Method: "llm"},
	}
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	asMeta := a.(agent.MetaAnswerer)

	if _, _, err := a.Ask(context.Background(), nil, "重试策略是什么？"); err != nil {
		t.Fatalf("first Ask: %v", err)
	}
	if meta := asMeta.LastMeta(); !meta.Condensed || meta.Method != "llm" || meta.FactsCount != 1 || !meta.HasSummary {
		t.Errorf("LastMeta() = %+v, want the engine's condense detail with one fact and a summary from the session", meta)
	}

	if _, _, err := a.Ask(context.Background(), nil, "and 123?"); err != nil {
		t.Fatalf("second Ask: %v", err)
	}
	if got := stub.record(t, 1).req.ActiveLang; got != "zh" {
		t.Errorf("the second request carried ActiveLang %q, want zh: the language of the answer before", got)
	}
}

// TestAnswererPublishesTheEngineMeta pins the contract repair of ruling P89:
// every diagnostic the engine reports reaches the TUI and `kbcli ask --json`
// unchanged, while the session's counts remain the host's to fill.
func TestAnswererPublishesTheEngineMeta(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{CompactAfterTurns: 1, RecentContextTurns: 1})
	if n := sess.ExtractFacts(context.Background(), "we decided to use gRPC for the API"); n != 1 {
		t.Fatalf("the session extracted %d facts, want 1", n)
	}
	sess.AddTurn("user", "first question")
	sess.AddTurn("assistant", "first answer")
	if !sess.Compact(context.Background()) {
		t.Fatal("the session did not compact two turns with a threshold of one")
	}

	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	engineMeta := engine.AnswerMeta{
		Intent:        "deep_rag",
		IntentReason:  "complex question",
		IntentEngine:  "llm",
		Condensed:     true,
		Original:      "what about it?",
		Rewritten:     "what is the retry policy?",
		Method:        "llm",
		SearchQuery:   "retry policy 200ms",
		QueryLang:     "zh",
		KBLang:        "en",
		Translated:    true,
		TranslateFrom: "zh",
		TranslateTo:   "en",
		Degraded:      true,
		Reason:        "llm_failed",
	}
	stub.outcome = engine.Outcome{
		Status:     engine.StatusExtractive,
		Answer:     "the fallback",
		ActiveLang: "zh",
		Meta:       engineMeta,
	}
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	if _, _, err := a.Ask(context.Background(), nil, "重试策略是什么？"); err != nil {
		t.Fatalf("Ask: %v", err)
	}

	want := agent.AnswerMeta{
		Intent:        engineMeta.Intent,
		IntentReason:  engineMeta.IntentReason,
		IntentEngine:  engineMeta.IntentEngine,
		Condensed:     engineMeta.Condensed,
		Original:      engineMeta.Original,
		Rewritten:     engineMeta.Rewritten,
		Method:        engineMeta.Method,
		SearchQuery:   engineMeta.SearchQuery,
		QueryLang:     engineMeta.QueryLang,
		KBLang:        engineMeta.KBLang,
		Translated:    engineMeta.Translated,
		TranslateFrom: engineMeta.TranslateFrom,
		TranslateTo:   engineMeta.TranslateTo,
		Degraded:      engineMeta.Degraded,
		Reason:        engineMeta.Reason,
		FactsCount:    1,
		HasSummary:    true,
	}
	if got := a.(agent.MetaAnswerer).LastMeta(); got != want {
		t.Errorf("LastMeta() = %+v, want %+v: the engine's diagnostics and the session's counts", got, want)
	}
}

func TestAnswererCancelledRunWritesNoAssistantTurn(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	asMeta := a.(agent.MetaAnswerer)

	stub.outcome = engine.Outcome{Status: engine.StatusAnswered, Answer: "answered", ActiveLang: "en",
		Meta: engine.AnswerMeta{Condensed: true}}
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
	waitFor(t, "the second ask to begin", func() bool { return stub.count() == 2 })
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the cancelled Ask returned %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled Ask did not return within 10 seconds")
	}

	want := [][2]string{{"user", "first question"}, {"assistant", "answered"}, {"user", "second question"}}
	if got := turnTexts(sess.Turns()); !reflect.DeepEqual(got, want) {
		t.Errorf("after the cancelled run the session holds %v, want %v", got, want)
	}
	if meta := asMeta.LastMeta(); !meta.Condensed || meta.FactsCount != 0 {
		t.Errorf("after the cancelled run LastMeta() = %+v, want the meta of the answer before: a run cancelled before it answered publishes none", meta)
	}
}

func TestAnswererAlreadyCancelledAsksNothing(t *testing.T) {
	cfg := testConfig(t)
	sess := testSession(t, nil, session.Options{})
	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	answer, hits, err := a.Ask(ctx, nil, "a question")
	if !errors.Is(err, context.Canceled) || answer != "" || hits != nil {
		t.Errorf("a cancelled Ask returned %q, %v and %v, want nothing and context.Canceled", answer, hits, err)
	}
	if n := stub.count(); n != 0 {
		t.Errorf("the answerer made %d asks for a cancelled Ask, want none", n)
	}
	if turns := sess.Turns(); len(turns) != 0 {
		t.Errorf("a cancelled Ask recorded the turns %v, want none", turnTexts(turns))
	}
}

func TestAnswererPassesTheHooksThrough(t *testing.T) {
	stub := &engineStub{}
	stubEngine(t, stub)
	a := testAnswerer(t, testConfig(t), agent.NewSink(), nil)

	if _, _, err := a.Ask(context.Background(), nil, "one"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if hooks := stub.record(t, 0).hooks; hooks.OnDelta != nil || hooks.OnReset != nil {
		t.Errorf("Ask passed an OnDelta %t and an OnReset %t, want none: it is the Invoke path", hooks.OnDelta != nil, hooks.OnReset != nil)
	}

	if _, _, err := a.(agent.StreamAnswerer).AskStream(context.Background(), nil, "two", func(string) {}); err != nil {
		t.Fatalf("AskStream: %v", err)
	}
	if hooks := stub.record(t, 1).hooks; hooks.OnDelta == nil || hooks.OnReset != nil {
		t.Errorf("AskStream passed an OnDelta %t and an OnReset %t, want OnDelta alone", hooks.OnDelta != nil, hooks.OnReset != nil)
	}

	var got []string
	resets := 0
	hooks := agent.StreamHooks{
		OnDelta: func(d string) { got = append(got, d) },
		OnReset: func() { resets++ },
	}
	if _, _, err := a.(agent.HookedStreamAnswerer).AskStreamHooked(context.Background(), nil, "three", hooks); err != nil {
		t.Fatalf("AskStreamHooked: %v", err)
	}
	given := stub.record(t, 2).hooks
	given.OnDelta("a delta")
	given.OnReset()
	if !reflect.DeepEqual(got, []string{"a delta"}) || resets != 1 {
		t.Errorf("through the hooks it passed the caller got the deltas %q and %d resets, want [a delta] and 1", got, resets)
	}
}

func TestAnswererAskStreamHookedDeliversDeltasAndReset(t *testing.T) {
	stub := &engineStub{}
	stubEngine(t, stub)
	stub.outcome = engine.Outcome{Status: engine.StatusAnswered, Answer: "streamed"}
	a := testAnswerer(t, testConfig(t), agent.NewSink(), nil)
	var deltas []string
	resets := 0
	answer, _, err := a.(agent.HookedStreamAnswerer).AskStreamHooked(context.Background(), nil, "question", agent.StreamHooks{
		OnDelta: func(d string) { deltas = append(deltas, d) },
		OnReset: func() { resets++ },
	})
	if err != nil || answer != "streamed" {
		t.Fatalf("AskStreamHooked = %q, %v, want the engine's answer", answer, err)
	}
	given := stub.record(t, 0).hooks
	given.OnDelta("first ")
	given.OnDelta("second")
	given.OnReset()
	if !reflect.DeepEqual(deltas, []string{"first ", "second"}) || resets != 1 {
		t.Errorf("the caller got deltas %q and %d resets, want [first  second] and 1", deltas, resets)
	}
}

func TestAnswererFeedsTheSink(t *testing.T) {
	stub := &engineStub{}
	stubEngine(t, stub)
	first := engine.Hit{Rank: 1, ChunkID: "a", Text: "evidence a"}
	second := engine.Hit{Rank: 2, ChunkID: "b", Text: "evidence b"}
	stub.outcome = engine.Outcome{Status: engine.StatusAnswered, Answer: "answer", Hits: []engine.Hit{first, second}}
	sink := agent.NewSink()
	a := testAnswerer(t, testConfig(t), sink, nil)
	_, hits, err := a.Ask(context.Background(), nil, "question")
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	want := hostHits([]engine.Hit{first, second})
	if !reflect.DeepEqual(hits, want) || !reflect.DeepEqual(sink.Get(), want) {
		t.Errorf("the answer and the sink hold %v and %v, want the ledger order %v", hits, sink.Get(), want)
	}
}

func TestAnswererPassesTheIntentModel(t *testing.T) {
	stub := &engineStub{}
	stubEngine(t, stub)
	a := testAnswerer(t, testConfig(t), agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "one"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if got := stub.record(t, 0).req; got.Model == nil || got.IntentModel != nil {
		t.Errorf("with the intent provider inherited the request got a model %t and an intent model %t, want true and false", got.Model != nil, got.IntentModel != nil)
	}

	cfg := testConfig(t)
	cfg.IntentProvider = config.ChatProviderAnthropic
	cfg.IntentModel = "intent-model"
	a = testAnswerer(t, cfg, agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "two"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if got := stub.record(t, 1).req; got.Model == nil || got.IntentModel == nil {
		t.Errorf("with an intent provider of its own the request got a model %t and an intent model %t, want both", got.Model != nil, got.IntentModel != nil)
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
	stub := &engineStub{}
	stubEngine(t, stub)
	root := t.TempDir()
	a := newAnswerer(cfg, nil, engine.KB{ID: "test", Root: root}, agent.NewSink(), nil, nil)
	if _, _, err := a.Ask(context.Background(), nil, "q"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	req := stub.record(t, 0).req
	if req.Options.Agent != "deep" || req.Options.MaxToolRounds != 7 || req.Options.TopK != 3 || req.Options.ContextCharBudget != 9000 || req.Options.ContextMaxChunkChars != 700 {
		t.Errorf("the request carried Agent %q, MaxToolRounds %d, TopK %d and budgets %d/%d, want deep, 7, 3 and 9000/700", req.Options.Agent, req.Options.MaxToolRounds, req.Options.TopK, req.Options.ContextCharBudget, req.Options.ContextMaxChunkChars)
	}
	if req.Options.Timeout != 20*time.Second {
		t.Errorf("the request carried Timeout %s, want 20s", req.Options.Timeout)
	}
	if req.Options.Language != "zh" || req.ActiveLang != "zh" || len(req.KBs) != 1 || req.KBs[0].Root != root {
		t.Errorf("the request carried Language %q, ActiveLang %q and Root %q, want zh, zh and %s", req.Options.Language, req.ActiveLang, req.KBs, root)
	}
	if req.Model == nil || req.Context != "" {
		t.Errorf("the request carried a model %t and the context %q, want a model and no context", req.Model != nil, req.Context)
	}
}

func TestAnswererStartsTheBackgroundExtraction(t *testing.T) {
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
	stub := &engineStub{sess: sess}
	stubEngine(t, stub)
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	if _, _, err := a.Ask(context.Background(), nil, "our project ships on Fridays"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if meta := a.(agent.MetaAnswerer).LastMeta(); meta.FactsCount != 0 {
		t.Errorf("the meta reports %d facts, want the 0 of before the extraction", meta.FactsCount)
	}
	select {
	case <-extracted:
	case <-time.After(10 * time.Second):
		t.Fatal("the question was not handed to the session's model within 10 seconds")
	}
	waitFor(t, "the extracted fact to be saved", func() bool {
		if facts := sess.ActiveFacts(); len(facts) != 1 || facts[0].Content != "ships on Fridays" {
			return false
		}
		data, err := os.ReadFile(sess.Path())
		return err == nil && strings.Contains(string(data), "ships on Fridays")
	})
}

func TestAnswererWithoutSessionMemoryPassesNoContext(t *testing.T) {
	stub := &engineStub{}
	stubEngine(t, stub)
	cfg := testConfig(t)
	cfg.SessionEnabled = false
	sess := testSession(t, nil, session.Options{})
	stub.sess = sess
	a := testAnswerer(t, cfg, agent.NewSink(), sess)
	if _, _, err := a.Ask(context.Background(), nil, "a question"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if got := stub.record(t, 0).req; got.Context != "" {
		t.Errorf("with memory off the request carried the context %q, want none", got.Context)
	}
	if turns := sess.Turns(); len(turns) != 0 {
		t.Errorf("with memory off the session recorded %v, want nothing", turnTexts(turns))
	}

	stub.sess = nil
	a = testAnswerer(t, testConfig(t), agent.NewSink(), nil)
	if _, _, err := a.Ask(context.Background(), nil, "another"); err != nil {
		t.Fatalf("Ask without a session: %v", err)
	}
	if got := stub.record(t, 1).req; got.Context != "" || got.ActiveLang != "en" {
		t.Errorf("without a session the request carried the context %q and ActiveLang %q, want none and the configured language", got.Context, got.ActiveLang)
	}
}

func TestAnswererReportsABuilderFailure(t *testing.T) {
	// A failed engine ask says so instead of answering, and writes no
	// assistant turn: the user turn was recorded before the call.
	stub := &engineStub{}
	stubEngine(t, stub)
	boom := errors.New("engine: STAGE_FAILED in generation")
	stub.err = boom
	sess := testSession(t, nil, session.Options{})
	a := testAnswerer(t, testConfig(t), agent.NewSink(), sess)
	answer, hits, err := a.Ask(context.Background(), nil, "a question")
	if !errors.Is(err, boom) || answer != "" || hits != nil {
		t.Errorf("Ask returned %q, %v and %v, want the engine's error and nothing else", answer, hits, err)
	}
	if turns := turnTexts(sess.Turns()); turns[len(turns)-1][0] == "assistant" {
		t.Errorf("a failed Ask left %v in the session, want no assistant turn", turns)
	}
}
