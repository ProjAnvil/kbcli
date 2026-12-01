package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/agent"
	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/enginetest"
	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/core/schema"
	"github.com/projanvil/langchain-golang/core/tools"
)

// askRound is one scripted round of askModel.
type askRound struct {
	text      string              // what the model says
	toolCalls []messages.ToolCall // what the model asks to have run instead
	stream    []string            // the deltas of the round; nil = it cannot be streamed
	err       error               // the round fails with it
	block     bool                // Invoke waits until ctx is done, then fails with err
}

// askCall is one call the engine made on an askModel.
type askCall struct {
	system, user string
	msgs         []messages.Message
	streamed     bool
}

// askModel is a language.ChatModel that answers each call with the next round,
// so a test can drive the engine's answer through a tool round, and records
// every call. It is the double the engine's own tests use where a host uses
// enginetest.Model, which carries no tool call.
type askModel struct {
	mu     sync.Mutex
	rounds []askRound
	calls  []askCall
	// repeat makes the last round answer every call after it.
	repeat bool
}

var _ language.ChatModel = (*askModel)(nil)

// askToolCall is the model's request to run a simple tool with one input.
func askToolCall(name, input string) messages.ToolCall {
	return messages.ToolCall{ID: "call-" + name, Name: name, Args: map[string]any{"tool_input": input}}
}

// say is a round that answers text.
func say(text string) askRound { return askRound{text: text} }

// fail is a round that fails with err.
func fail(err error) askRound { return askRound{err: err} }

// callTool is a round that asks for one tool and says nothing.
func callTool(name, input string) askRound {
	return askRound{toolCalls: []messages.ToolCall{askToolCall(name, input)}}
}

// streamSay is a round that says text and streams it as the deltas.
func streamSay(text string, deltas ...string) askRound {
	return askRound{text: text, stream: deltas}
}

// call is the call at index i, and fails the test when the model got fewer.
func (m *askModel) call(t *testing.T, i int) askCall {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if i >= len(m.calls) {
		t.Fatalf("the model was called %d times, so there is no call %d", len(m.calls), i+1)
	}
	return m.calls[i]
}

func (m *askModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// asked records a call and returns its round. A round that blocks leaves the
// recording to Invoke, which waits.
func (m *askModel) take(input []messages.Message, streamed bool) (askRound, askCall, error) {
	m.mu.Lock()
	i := len(m.calls)
	m.calls = append(m.calls, askCall{msgs: input, streamed: streamed})
	m.mu.Unlock()
	if len(input) > 0 {
		m.mu.Lock()
		m.calls[i].system, m.calls[i].user = input[0].Content, input[len(input)-1].Content
		m.mu.Unlock()
	}
	if i >= len(m.rounds) {
		if !m.repeat || len(m.rounds) == 0 {
			return askRound{}, askCall{}, errors.New("askModel: the test scripted no round for this call")
		}
		i = len(m.rounds) - 1
	}
	round := m.rounds[i]
	if round.err != nil && !round.block {
		return round, askCall{}, round.err
	}
	return round, askCall{}, nil
}

func (m *askModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	round, _, err := m.take(input, false)
	if err != nil {
		return messages.Message{}, err
	}
	if round.block {
		<-ctx.Done()
		if round.err == nil {
			return messages.Message{}, ctx.Err()
		}
		return messages.Message{}, round.err
	}
	msg := messages.AI(round.text)
	msg.ToolCalls = round.toolCalls
	return msg, nil
}

func (m *askModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	m.mu.Lock()
	next := len(m.calls)
	m.mu.Unlock()
	if next >= len(m.rounds) {
		if !m.repeat || len(m.rounds) == 0 {
			return nil, errors.New("askModel: the test scripted no round for this call")
		}
		next = len(m.rounds) - 1
	}
	if m.rounds[next].stream == nil {
		// Nothing is recorded, so the Invoke that follows sees this round.
		return nil, errors.New("askModel: this round cannot be streamed")
	}
	round, _, err := m.take(input, true)
	if err != nil {
		return nil, err
	}
	chunks := make([]messages.Message, 0, len(round.stream)+1)
	for _, delta := range round.stream {
		chunks = append(chunks, messages.AI(delta))
	}
	if len(round.toolCalls) > 0 {
		chunks = append(chunks, messages.Message{Role: messages.RoleAI, ToolCalls: round.toolCalls})
	}
	return runnables.NewSliceStream(chunks), nil
}

func (m *askModel) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
	out := make([]messages.Message, len(inputs))
	for i, input := range inputs {
		msg, err := m.Invoke(ctx, input, opts...)
		if err != nil {
			return nil, err
		}
		out[i] = msg
	}
	return out, nil
}

// BindTools returns the same model: the engine's agent binds its tools before
// each call and talks to the model that comes back.
func (m *askModel) BindTools([]tools.Tool) (language.ChatModel, error) { return m, nil }

func (m *askModel) Capabilities() language.ChatModelCapabilities {
	return language.ChatModelCapabilities{ToolCalling: true, Streaming: true}
}

func (m *askModel) InputSchema() schema.Schema {
	return schema.Schema{"type": "array", "description": "chat messages"}
}

func (m *askModel) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{"role": schema.String("message role"), "content": schema.String("message content")})
}

// askRequest is a request over kb whose question is about retry.md, under the
// lenient policy, with the classifier off so that the model is asked for the
// answer alone (IntentMode defaults to adaptive, which asks it first).
func askRequest(kb KB, model language.ChatModel) AskRequest {
	return AskRequest{
		KBs:      []KB{kb},
		Question: "what is the retry policy?",
		Model:    model,
		Policy:   PolicyLenient,
		Options:  QueryOptions{IntentMode: IntentOff},
	}
}

// mustAsk runs req and fails the test when Ask returns an error.
func mustAsk(t *testing.T, e *Engine, req AskRequest, hooks Hooks) Outcome {
	t.Helper()
	out, err := e.Ask(context.Background(), req, hooks)
	if err != nil {
		t.Fatalf("Ask(%+v): %v", req, err)
	}
	return out
}

// askDocs is a knowledge base of the three search documents, indexed as v1.
func askDocs(t *testing.T, e *Engine) KB {
	t.Helper()
	kb := KB{ID: kbID, Root: searchDocs(t)}
	indexed(t, e, kb.Root, "v1")
	return kb
}

// noOutcome fails unless an Ask that returned err brought nothing back.
func assertNoOutcome(t *testing.T, out Outcome, err error) {
	t.Helper()
	if out.Status != "" || out.Answer != "" || out.Hits != nil || out.Stages != nil || out.KBs != nil || out.Warnings != nil || out.ActiveLang != "" || out.Meta != (AnswerMeta{}) {
		t.Errorf("Ask returned %+v with its error, want no outcome", out)
	}
	if err == nil {
		t.Fatal("Ask returned no error")
	}
}

// askLine is one call of a hook of an Ask: what it said and from which
// goroutine.
type askLine struct {
	text      string
	goroutine string
}

// askHookLog records the calls of every hook of one Ask, in order.
type askHookLog struct {
	mu    sync.Mutex
	lines []askLine
}

func (l *askHookLog) add(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var stack [64]byte
	n := runtime.Stack(stack[:], false)
	l.lines = append(l.lines, askLine{text: text, goroutine: strings.Fields(strings.TrimPrefix(string(stack[:n]), "goroutine"))[0]})
}

func (l *askHookLog) texts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.lines))
	for i, line := range l.lines {
		out[i] = line.text
	}
	return out
}

// hooks are the Hooks that log into l; withStreams says whether OnDelta and
// OnReset are passed.
func (l *askHookLog) hooks(withStreams bool) Hooks {
	h := Hooks{
		OnStage: func(r StageReport) { l.add("stage " + string(r.Name)) },
		OnEvidence: func(hits []Hit) {
			l.add("evidence " + strings.Join(hitNames(hits), ","))
		},
		OnTool: func(ev ToolEvent) { l.add("tool " + ev.Name + " " + ev.Phase) },
	}
	if withStreams {
		h.OnDelta = func(delta string) { l.add("delta " + delta) }
		h.OnReset = func() { l.add("reset") }
	}
	return h
}

// goroutine is the id of the calling goroutine, as the log records it.
func currentGoroutine() string {
	var stack [64]byte
	n := runtime.Stack(stack[:], false)
	return strings.Fields(strings.TrimPrefix(string(stack[:n]), "goroutine"))[0]
}

func TestAskAnswered(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	const answer = "The retry policy waits 200 milliseconds between two attempts [1]."
	// The classifier is on, as it is by default: it asks the model first.
	model := &askModel{rounds: []askRound{
		say(`{"intent":"deep_rag","reason":"test"}`),
		say(answer),
	}}
	req := askRequest(kb, model)
	req.Options = QueryOptions{}
	out := mustAsk(t, e, req, Hooks{})

	if out.Status != StatusAnswered || out.Answer != answer {
		t.Errorf("Ask returned status %s with the answer %q, want %s with the model's answer", out.Status, out.Answer, StatusAnswered)
	}
	// The answer cites [1]. The passage the model was shown as [1] is the
	// first hit of the outcome.
	if len(out.Hits) == 0 || len(out.Hits) > 6 {
		t.Fatalf("Ask returned %d hits, want 1 to 6: the default top_k", len(out.Hits))
	}
	if out.Hits[0].Source != "retry.md" || out.Hits[0].Rank != 1 || out.Hits[0].KB != kbID {
		t.Errorf("the first hit is %+v, want retry.md, rank 1, of %s", out.Hits[0], kbID)
	}
	shown := model.call(t, 1).msgs
	if len(shown) < 2 || !strings.Contains(shown[1].Content, "[1] retry.md score=") {
		t.Errorf("the model was shown %#v, want the first passage numbered [1] to be retry.md, as the outcome's first hit is", shown)
	}
	for i, hit := range out.Hits {
		if hit.Rank != i+1 {
			t.Errorf("hit %d has Rank %d, want %d", i+1, hit.Rank, i+1)
		}
	}
	if got := model.callCount(); got != 2 {
		t.Errorf("the model was called %d times, want 2: the classification, then the answer", got)
	}
	if !strings.Contains(model.call(t, 0).system, "Classify the user message") {
		t.Errorf("the first call's system prompt is %q, want the classification of the question", model.call(t, 0).system)
	}
	// The knowledge base searched, at the revision of the index in memory.
	if len(out.KBs) != 1 || out.KBs[0].KB != kbID || out.KBs[0].Revision < 1 {
		t.Errorf("KBs = %+v, want the one knowledge base at the revision of its live index", out.KBs)
	}
	if out.ActiveLang != LangEn {
		t.Errorf("ActiveLang = %q, want en: the question is English", out.ActiveLang)
	}
	if out.Warnings != nil {
		t.Errorf("Warnings = %+v, want none until task 2.1 gives an Ask a stale warning", out.Warnings)
	}
}

func TestAskBlankQuestionIsInvalid(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	for _, question := range []string{"", "   ", "\n\t"} {
		req := askRequest(kb, &askModel{})
		req.Question = question
		out, err := e.Ask(context.Background(), req, Hooks{})
		assertNoOutcome(t, out, err)
		got := assertError(t, err, CodeInvalidArgument, "")
		if got.Stage != "" {
			t.Errorf("Ask(%q) returned %v, want no stage on it: nothing ran", question, err)
		}
	}
	if got := loader.count(); got != 0 {
		t.Errorf("the loader was called %d times for blank questions, want 0: nothing is embedded", got)
	}
}

func TestAskNilModelIsModelRequired(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	loads := loader.count()

	req := askRequest(kb, nil)
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeModelRequired, "")
	if got.Stage != "" || got.Cause == nil {
		t.Errorf("Ask without a Model returned %v, want MODEL_REQUIRED with no stage, nothing having run, and a cause", err)
	}
	if n := loader.count() - loads; n != 0 {
		t.Errorf("the loader was called %d times, want 0: a request without its model loads nothing", n)
	}
}

// The system prompts an intent model is asked with: the classification of the
// question, and the direct answer to a greeting or smalltalk.
const (
	classifyPrompt = "Classify the user message"
	directPrompt   = "Reply directly, briefly and friendly"
)

// TestAskIntentModelServesTheIntentStages pins ruling 13: a request may name,
// apart from the model that writes the answer, the model that classifies its
// question and answers a greeting. When it does, that model and no other is
// asked for them; when it does not, the answer's model serves them as it always
// has.
func TestAskIntentModelServesTheIntentStages(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	const answer = "The retry policy waits 200 milliseconds between two attempts [1]."
	const greeting = "Hello! How can I help?"

	// calledWith fails unless model was called once per prompt, in order and
	// no more, each call made with a system prompt holding its prompt.
	calledWith := func(t *testing.T, model *enginetest.Model, name string, prompts ...string) []enginetest.Call {
		t.Helper()
		calls := model.Calls()
		if len(calls) != len(prompts) {
			t.Fatalf("the %s model was called %d times, want %d", name, len(calls), len(prompts))
		}
		for i, prompt := range prompts {
			if !strings.Contains(calls[i].System, prompt) {
				t.Errorf("call %d of the %s model was made with the system prompt %q, want one holding %q", i+1, name, calls[i].System, prompt)
			}
		}
		return calls
	}

	t.Run("the intent prompt reaches the intent model alone", func(t *testing.T) {
		chat := enginetest.NewModel().Default(answer)
		intent := enginetest.NewModel().On(classifyPrompt, enginetest.Script{Content: `{"intent":"deep_rag","reason":"test"}`})
		req := askRequest(kb, chat)
		req.IntentModel, req.Options = intent, QueryOptions{} // the classifier on, as it is by default
		out := mustAsk(t, e, req, Hooks{})
		if out.Status != StatusAnswered || out.Answer != answer {
			t.Errorf("Ask returned status %s with the answer %q, want %s with the chat model's answer", out.Status, out.Answer, StatusAnswered)
		}
		if calls := calledWith(t, intent, "intent", classifyPrompt); !strings.Contains(calls[0].User, req.Question) {
			t.Errorf("the intent model was asked about %q, want the question %q", calls[0].User, req.Question)
		}
		// The chat model writes the answer and nothing else.
		calls := chat.Calls()
		if len(calls) != 1 {
			t.Fatalf("the chat model was called %d times, want once: for the answer alone", len(calls))
		}
		if strings.Contains(calls[0].System, classifyPrompt) {
			t.Errorf("the chat model was asked with the classification prompt %q, want the answer's", calls[0].System)
		}
	})

	t.Run("a greeting is answered by the intent model", func(t *testing.T) {
		chat := enginetest.NewModel().Default(answer)
		intent := enginetest.NewModel().
			On(classifyPrompt, enginetest.Script{Content: `{"intent":"direct","reason":"test"}`}).
			On(directPrompt, enginetest.Script{Content: greeting})
		req := askRequest(kb, chat)
		req.IntentModel, req.Options, req.Question = intent, QueryOptions{}, "hello"
		out := mustAsk(t, e, req, Hooks{})
		if out.Status != StatusAnswered || out.Answer != greeting {
			t.Errorf("Ask returned status %s with the answer %q, want %s with the intent model's greeting %q", out.Status, out.Answer, StatusAnswered, greeting)
		}
		// The intent model classifies the greeting and then answers it.
		if calls := calledWith(t, intent, "intent", classifyPrompt, directPrompt); calls[1].User != "hello" {
			t.Errorf("the intent model was asked to answer %q, want the greeting %q", calls[1].User, "hello")
		}
		if calls := chat.Calls(); len(calls) != 0 {
			t.Errorf("the chat model was called %d times for a greeting, want none: the intent model answers it", len(calls))
		}
	})

	t.Run("with no intent model the chat model classifies and answers a greeting", func(t *testing.T) {
		chat := &askModel{rounds: []askRound{
			say(`{"intent":"direct","reason":"test"}`),
			say(greeting),
		}}
		req := askRequest(kb, chat)
		req.Options, req.Question = QueryOptions{}, "hello"
		out := mustAsk(t, e, req, Hooks{})
		if out.Status != StatusAnswered || out.Answer != greeting {
			t.Errorf("Ask returned status %s with the answer %q, want %s with the model's greeting %q", out.Status, out.Answer, StatusAnswered, greeting)
		}
		if got := chat.callCount(); got != 2 {
			t.Fatalf("the model was called %d times, want 2: the classification, then the direct answer", got)
		}
		if system := chat.call(t, 0).system; !strings.Contains(system, classifyPrompt) {
			t.Errorf("the first call's system prompt is %q, want the classification of the question", system)
		}
		if system := chat.call(t, 1).system; !strings.Contains(system, directPrompt) {
			t.Errorf("the second call's system prompt is %q, want the direct answer to the greeting", system)
		}
		if len(out.Hits) != 0 {
			t.Errorf("Ask returned %d hits for a greeting, want none: the knowledge base is not searched", len(out.Hits))
		}
	})
}

// TestAskIntentModelNeedsAModel pins that an intent model stands in for the
// answer's model in no case: a request without a Model is MODEL_REQUIRED
// whatever else it names, and nothing is asked of the intent model.
func TestAskIntentModelNeedsAModel(t *testing.T) {
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	loads := loader.count()

	intent := enginetest.NewModel().Default("unused")
	req := askRequest(kb, nil)
	req.IntentModel = intent
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeModelRequired, "")
	if got.Stage != "" || got.Cause == nil {
		t.Errorf("Ask without a Model returned %v, want MODEL_REQUIRED with no stage, nothing having run, and a cause", err)
	}
	if n := loader.count() - loads; n != 0 {
		t.Errorf("the loader was called %d times, want 0: a request without its model loads nothing", n)
	}
	if calls := intent.Calls(); len(calls) != 0 {
		t.Errorf("the intent model was called %d times, want none: nothing runs", len(calls))
	}
}

func TestAskRefusedWithoutEvidence(t *testing.T) {
	// A zero-chunk index: one document was indexed, then removed, and the
	// Update that dropped it left a file with nothing in it.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	indexed(t, e, kb.Root, "v1")
	if err := os.Remove(filepath.Join(kb.Root, "a.md")); err != nil {
		t.Fatalf("remove the document: %v", err)
	}
	info, err := e.Update(context.Background(), kb, "", "v2", nil)
	if err != nil || info.Chunks != 0 {
		t.Fatalf("Update after the document was removed returned %+v, %v, want an index of zero chunks", info, err)
	}

	model := &askModel{rounds: []askRound{say("hallucinated [1]")}}
	out := mustAsk(t, e, askRequest(kb, model), Hooks{})
	if out.Status != StatusRefused {
		t.Errorf("Ask over an index with no evidence returned status %s, want %s", out.Status, StatusRefused)
	}
	if want := "I don't know. No relevant passages were found in the knowledge base."; out.Answer != want {
		t.Errorf("the answer is %q, want the refusal %q", out.Answer, want)
	}
	if len(out.Hits) != 0 {
		t.Errorf("Ask returned %d hits with the refusal, want none", len(out.Hits))
	}
	if got := model.callCount(); got != 0 {
		t.Errorf("the model was called %d times for a refusal, want 0: an ungrounded model is never asked", got)
	}
	if len(out.KBs) != 1 || out.KBs[0].Chunks != 0 {
		t.Errorf("KBs = %+v, want the one knowledge base with zero chunks", out.KBs)
	}
}

func TestAskExtractiveUnderLenient(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	model := &askModel{rounds: []askRound{fail(errors.New("the endpoint is down"))}}
	out := mustAsk(t, e, askRequest(kb, model), Hooks{})
	if out.Status != StatusExtractive {
		t.Errorf("Ask whose model failed returned status %s, want %s", out.Status, StatusExtractive)
	}
	if !strings.Contains(out.Answer, "[1]") || !strings.Contains(out.Answer, "LLM unavailable") {
		t.Errorf("the answer is %q, want the extractive fallback with its citations", out.Answer)
	}
	if len(out.Hits) == 0 {
		t.Fatal("Ask returned no hits with the fallback, want the evidence the answer is built from")
	}
	if !strings.HasPrefix(out.Answer, "LLM unavailable (the endpoint is down); showing retrieved evidence instead.\n\n[1] retry.md score=") {
		t.Errorf("the answer does not open with the cause and the first hit:\n%s", out.Answer)
	}
	if len(out.KBs) != 1 || out.KBs[0].KB != kbID {
		t.Errorf("KBs = %+v, want the knowledge base that was asked", out.KBs)
	}
}

func TestAskExtractiveWhenRetrievalFails(t *testing.T) {
	// The answer's own retrieval fails, and the answer falls back as it does
	// when the model fails: the answer reports retrieval_failed, and the
	// outcome is the extractive fallback. Nothing was retrieved, so the model
	// is not asked and no passage is shown.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	stubRetriever(t, func(retrieval.TracedRetriever) (retrieval.TracedRetriever, error) {
		return failingRetriever{err: errors.New("the index is unreadable")}, nil
	})
	model := &askModel{rounds: []askRound{say("must not be asked")}}
	out := mustAsk(t, e, askRequest(kb, model), Hooks{})
	if out.Status != StatusExtractive {
		t.Errorf("Ask whose retrieval failed returned status %s, want %s", out.Status, StatusExtractive)
	}
	if want := "LLM unavailable (agent: retrieve evidence: the index is unreadable); showing retrieved evidence instead."; !strings.HasPrefix(out.Answer, want) {
		t.Errorf("the answer is %q, want the fallback that names the cause of the failed retrieval", out.Answer)
	}
	if len(out.Hits) != 0 {
		t.Errorf("Ask returned %d hits with the fallback, want none: nothing was retrieved", len(out.Hits))
	}
	if got := model.callCount(); got != 0 {
		t.Errorf("the model was called %d times, want 0: there is no evidence to answer from", got)
	}
	if len(out.KBs) != 1 || out.KBs[0].KB != kbID {
		t.Errorf("KBs = %+v, want the knowledge base that was asked", out.KBs)
	}
}

func TestAskHooksRunOnTheCallerGoroutine(t *testing.T) {
	// Every hook runs on the goroutine that called Ask, one at a time, in
	// this order: the stages, the evidence, the deltas, a reset when a tool
	// round starts, then the deltas of the answer. The tools themselves run
	// on the agent's goroutines, so their events are handed over.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{
		{text: "Let me look.", toolCalls: []messages.ToolCall{askToolCall("kb_search", "what is the retry policy?")}, stream: []string{"Let me ", "look."}},
		streamSay("The retry policy waits 200 milliseconds between two attempts [1].", "The retry policy ", "waits 200 milliseconds between two attempts [1]."),
	}}
	log := &askHookLog{}
	caller := currentGoroutine()
	out := mustAsk(t, e, askRequest(kb, model), log.hooks(true))

	var want []string
	for _, name := range []StageName{StageIndex, StageCondense, StageTranslation, StageTransform, StageRetrieval, StageRerank} {
		want = append(want, "stage "+string(name))
	}
	// kb_search is asked the question itself, so it finds what the answer's
	// own retrieval found and publishes the same list.
	evidence := "evidence " + strings.Join(hitNames(out.Hits), ",")
	want = append(want,
		evidence,
		"delta Let me ", "delta look.",
		"reset",
		"tool kb_search start",
		evidence,
		"tool kb_search end",
		"delta The retry policy ", "delta waits 200 milliseconds between two attempts [1].",
	)
	if got := log.texts(); !reflect.DeepEqual(got, want) {
		t.Errorf("the hooks were called as %q,\nwant %q", got, want)
	}
	log.mu.Lock()
	for i, line := range log.lines {
		if line.goroutine != caller {
			t.Errorf("hook call %d (%q) came from goroutine %s, want %s: the one that called Ask", i+1, line.text, line.goroutine, caller)
		}
	}
	log.mu.Unlock()
	if out.Status != StatusAnswered || out.Answer != "The retry policy waits 200 milliseconds between two attempts [1]." {
		t.Errorf("Ask returned %+v, want the streamed answer of the last round", out)
	}
}

func TestAskMatchesTheOldRunner(t *testing.T) {
	// The cases of internal/agent's runner_test.go, citations_test.go and
	// stream_test.go that ran through a config, each through the engine.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	t.Run("the agent's answer comes back with its evidence", func(t *testing.T) {
		model := &askModel{rounds: []askRound{say("grounded [1]")}}
		var evidence []Hit
		out := mustAsk(t, e, askRequest(kb, model), Hooks{OnEvidence: func(hits []Hit) { evidence = hits }})
		if out.Answer != "grounded [1]" || out.Status != StatusAnswered {
			t.Errorf("Ask returned %q as %s, want the model's answer as %s", out.Answer, out.Status, StatusAnswered)
		}
		if len(out.Hits) == 0 || len(evidence) != len(out.Hits) {
			t.Errorf("Ask returned %d hits and published %d, want the same non-zero count", len(out.Hits), len(evidence))
		}
		// The model received the system prompt first.
		if msgs := model.call(t, 0).msgs; len(msgs) < 2 || msgs[0].Role != messages.RoleSystem {
			t.Errorf("the model received %#v, want the system prompt first", msgs)
		}
	})

	t.Run("the evidence stands before the history", func(t *testing.T) {
		// TestAskInjectsEvidenceBeforeHistory.
		model := &askModel{rounds: []askRound{say("ok")}}
		req := askRequest(kb, model)
		req.History = []Turn{{Role: "user", Content: "earlier"}}
		req.Options.CondenseEnabled = Bool(false)
		mustAsk(t, e, req, Hooks{})
		msgs := model.call(t, 0).msgs
		if len(msgs) < 4 {
			t.Fatalf("the model received %#v, want system, evidence, history and question", msgs)
		}
		if msgs[0].Role != messages.RoleSystem {
			t.Errorf("the first message has role %q, want system", msgs[0].Role)
		}
		if msgs[1].Role != messages.RoleHuman || !strings.Contains(msgs[1].Content, "Question:\nwhat is the retry policy?") || !strings.Contains(msgs[1].Content, "Evidence:\n") {
			t.Errorf("the second message is %#v, want the question and then the evidence", msgs[1])
		}
		if msgs[2].Content != "earlier" {
			t.Errorf("the third message is %#v, want the history turn after the evidence", msgs[2])
		}
		last := msgs[len(msgs)-1]
		if want := "what is the retry policy?\n\nAnswer in English."; last.Role != messages.RoleHuman || last.Content != want {
			t.Errorf("the last message is %#v, want the question with the answer directive %q", last, want)
		}
	})

	t.Run("an empty model answer is the extractive fallback", func(t *testing.T) {
		// TestAskFallbackOnEmptyAnswer.
		model := &askModel{rounds: []askRound{say("")}}
		out := mustAsk(t, e, askRequest(kb, model), Hooks{})
		if out.Status != StatusExtractive || !strings.Contains(out.Answer, "LLM unavailable") {
			t.Errorf("Ask returned %q as %s, want the extractive fallback", out.Answer, out.Status)
		}
		if len(out.Hits) == 0 {
			t.Error("Ask returned no hits with the fallback, want the evidence")
		}
	})

	t.Run("a model error is the fallback that names the cause", func(t *testing.T) {
		// TestAskFallbackOnInvokeError.
		model := &askModel{rounds: []askRound{fail(errors.New("offline"))}}
		out := mustAsk(t, e, askRequest(kb, model), Hooks{})
		if out.Status != StatusExtractive || !strings.Contains(out.Answer, "LLM unavailable (offline)") {
			t.Errorf("Ask returned %q as %s, want the fallback naming the cause", out.Answer, out.Status)
		}
	})

	t.Run("a streamed answer drops the preamble of a tool round", func(t *testing.T) {
		// TestAskStreamHookedDropsToolRoundPreamble.
		model := &askModel{rounds: []askRound{
			{text: "Let me look that up.", toolCalls: []messages.ToolCall{askToolCall("kb_search", "x")}, stream: []string{"Let me look", " that up."}},
			streamSay("The answer is 42.", "The answer ", "is 42."),
		}}
		var deltas []string
		resets := 0
		out := mustAsk(t, e, askRequest(kb, model), Hooks{
			OnDelta: func(d string) { deltas = append(deltas, d) },
			OnReset: func() { resets++ },
		})
		if out.Answer != "The answer is 42." || out.Status != StatusAnswered {
			t.Errorf("Ask returned %q as %s, want only the final round", out.Answer, out.Status)
		}
		if want := []string{"Let me look", " that up.", "The answer ", "is 42."}; !reflect.DeepEqual(deltas, want) {
			t.Errorf("the deltas were %q, want %q", deltas, want)
		}
		if resets != 1 {
			t.Errorf("OnReset was called %d times, want 1", resets)
		}
	})

	t.Run("a failed stream is re-run through Invoke", func(t *testing.T) {
		// TestAskStreamFallsBackOnStreamStartError.
		model := &askModel{rounds: []askRound{say("the answer by invoke")}}
		var deltas int
		out := mustAsk(t, e, askRequest(kb, model), Hooks{OnDelta: func(string) { deltas++ }})
		if out.Answer != "the answer by invoke" || out.Status != StatusAnswered {
			t.Errorf("Ask returned %q as %s, want the Invoke answer as %s", out.Answer, out.Status, StatusAnswered)
		}
		if deltas != 0 || model.callCount() != 1 || model.call(t, 0).streamed {
			t.Errorf("deltas = %d and the calls are %+v, want none and one unstreamed call: a stream that cannot start fails open to Invoke", deltas, model.calls)
		}
	})

	t.Run("the carried language answers an ambiguous question", func(t *testing.T) {
		// TestRunnerLanguageSticksUntilSwitch, by way of ActiveLang.
		model := &askModel{rounds: []askRound{say("好的")}}
		req := askRequest(kb, model)
		req.Question, req.ActiveLang = "123?", LangZh
		out := mustAsk(t, e, req, Hooks{})
		if out.ActiveLang != LangZh {
			t.Errorf("ActiveLang = %q, want zh: the language carried in holds for an ambiguous question", out.ActiveLang)
		}
		if msgs := model.call(t, 0).msgs; msgs[len(msgs)-1].Content != "123?\n\n请用中文回答。" {
			t.Errorf("the last message is %q, want the question with the Chinese directive", msgs[len(msgs)-1].Content)
		}
	})

	t.Run("a cancelled Ask returns no outcome", func(t *testing.T) {
		// TestAskStreamPropagatesCallerCancellation.
		model := &askModel{rounds: []askRound{say("must not be asked")}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		out, err := e.Ask(ctx, askRequest(kb, model), Hooks{})
		assertNoOutcome(t, out, err)
		assertError(t, err, CodeCanceled, kbID)
		if !errors.Is(err, ErrCanceled) {
			t.Errorf("errors.Is(err, ErrCanceled) = false for %v, want true", err)
		}
		if got := model.callCount(); got != 0 {
			t.Errorf("the model was called %d times on a cancelled Ask, want 0", got)
		}
	})
}

// waitUntilCalled fails the test unless the model has been called n times
// within a few seconds.
func waitUntilCalled(t *testing.T, model *askModel, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for model.callCount() < n {
		if time.Now().After(deadline) {
			t.Fatalf("the model was called %d times, want %d", model.callCount(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAskCanceledWhileTheModelAnswers(t *testing.T) {
	// A cancel that lands while the model is answering ends the Ask with
	// CANCELED and no outcome, as a cancelled ask never produced an answer.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{{block: true}}}

	// What Ask returns is checked on the test's goroutine. An assertion that
	// fails in the goroutine that called Ask ends that one alone, so nothing
	// would reach the channel and the test would fail on its timeout, with a
	// message about the wait instead of the outcome.
	type returned struct {
		out Outcome
		err error
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan returned, 1)
	go func() {
		out, err := e.Ask(ctx, askRequest(kb, model), Hooks{})
		done <- returned{out, err}
	}()
	waitUntilCalled(t, model, 1)
	cancel()
	select {
	case got := <-done:
		assertNoOutcome(t, got.out, got.err)
		assertError(t, got.err, CodeCanceled, kbID)
		if !errors.Is(got.err, ErrCanceled) {
			t.Errorf("errors.Is(err, ErrCanceled) = false for %v, want true", got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ask did not return within 10 seconds of the cancel")
	}
}

func TestAskSeveralKBsWaitForPhase4(t *testing.T) {
	// AskRequest carries every knowledge base of a request. Asking over
	// several arrives with task 4.4; until then the engine refuses more than
	// one (ruling P78), and this test goes.
	loader := stubLoader(t, nil)
	e := mustOpen(t, Options{})
	first := KB{ID: "first", Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	second := KB{ID: "second", Root: docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})}
	indexed(t, e, first.Root, "v1")
	indexed(t, e, second.Root, "v1")
	loads := loader.count()

	req := askRequest(first, &askModel{rounds: []askRound{say("ok")}})
	req.KBs = []KB{first, second}
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	assertError(t, err, CodeInvalidArgument, "")
	if got := loader.count(); got != loads {
		t.Errorf("the loader was called %d times in all, want the %d of the builds: nothing was asked", got, loads)
	}
}

func TestAskRefusesWhatItCannotTake(t *testing.T) {
	// Every Search rule about the request holds for an Ask: nothing is
	// resolved or loaded for a request the engine refuses.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := KB{ID: kbID, Root: docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection})}
	cases := []struct {
		name string
		edit func(r *AskRequest, t *testing.T)
		code Code
		kb   string
	}{
		{"no knowledge base", func(r *AskRequest, _ *testing.T) { r.KBs = nil }, CodeInvalidArgument, ""},
		{"an unknown retrieval method", func(r *AskRequest, _ *testing.T) { r.Options.RetrievalMethod = "fuzzy" }, CodeInvalidArgument, ""},
		{"an unknown agent", func(r *AskRequest, _ *testing.T) { r.Options.Agent = "fancy" }, CodeInvalidArgument, ""},
		{"an unknown policy", func(r *AskRequest, _ *testing.T) { r.Policy = "fuzzy" }, CodeInvalidArgument, ""},
		{"a root that is not there", func(r *AskRequest, t *testing.T) {
			r.KBs = []KB{{ID: kbID, Root: filepath.Join(t.TempDir(), "nowhere")}}
		}, CodeKBRootInvalid, kbID},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loader := stubLoader(t, nil)
			req := askRequest(kb, &askModel{rounds: []askRound{say("ok")}})
			c.edit(&req, t)
			out, err := e.Ask(context.Background(), req, Hooks{})
			assertNoOutcome(t, out, err)
			assertError(t, err, c.code, c.kb)
			if got := loader.count(); got != 0 {
				t.Errorf("the loader was called %d times, want 0: a refused request loads nothing", got)
			}
		})
	}
}

func TestStrictAskIsRejectedUntilPhase2(t *testing.T) {
	// Ruling P80. Remove in phase 2: task 2.1 opens the strict policy for a
	// search, and task 2.3 is the one that brings strict asking.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{say("ok")}}

	req := askRequest(kb, model)
	req.Policy = PolicyStrict
	out, err := e.Ask(context.Background(), req, Hooks{})
	assertNoOutcome(t, out, err)
	got := assertError(t, err, CodeInvalidArgument, "")
	if got.Cause == nil || !strings.Contains(got.Cause.Error(), "strict") {
		t.Errorf("the cause is %v, want one that says the strict policy is not served yet", got.Cause)
	}
	if model.callCount() != 0 {
		t.Errorf("the model was called %d times under strict, want 0", model.callCount())
	}
}

func TestAskPassesTheOptionsToTheRetrieval(t *testing.T) {
	// The knowledge base keeps one retriever, built with no settings of its
	// own; an Ask's options must reach it all the same, in the answer's own
	// retrieval and in a kb_search call's.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	t.Run("top_k bounds the hits", func(t *testing.T) {
		req := askRequest(kb, &askModel{rounds: []askRound{say("ok")}})
		req.Options.TopK = 1
		if out := mustAsk(t, e, req, Hooks{}); len(out.Hits) != 1 {
			t.Errorf("Ask with top_k 1 returned %d hits, want 1", len(out.Hits))
		}
		// The default top_k is 6 and the knowledge base holds three passages.
		all := mustAsk(t, e, askRequest(kb, &askModel{rounds: []askRound{say("ok")}}), Hooks{})
		if len(all.Hits) != 3 {
			t.Errorf("Ask with the default top_k returned %d hits, want the 3 passages of the knowledge base", len(all.Hits))
		}
	})

	t.Run("the retrieval method", func(t *testing.T) {
		req := askRequest(kb, &askModel{rounds: []askRound{say("ok")}})
		req.Options.RetrievalMethod = RetrievalBM25
		st := stageNamed(t, mustAsk(t, e, req, Hooks{}).Stages, StageRetrieval)
		if st.Configured != "bm25" || st.Ran != "bm25" {
			t.Errorf("the retrieval stage is configured %q and ran %q, want bm25 and bm25", st.Configured, st.Ran)
		}
	})

	t.Run("condense off", func(t *testing.T) {
		req := askRequest(kb, &askModel{rounds: []askRound{say("ok")}})
		req.History, req.Options.CondenseEnabled = searchHistory, Bool(false)
		st := stageNamed(t, mustAsk(t, e, req, Hooks{}).Stages, StageCondense)
		if st.Configured != "off" || st.Ran != "not_needed" {
			t.Errorf("the condense stage is configured %q and ran %q, want off and not_needed", st.Configured, st.Ran)
		}
	})

	t.Run("llm reranking is asked once per retrieval", func(t *testing.T) {
		// Custom leaves reranking to the host. The model ranks the answer's
		// evidence, asks for a kb_search, ranks what it found, and answers.
		model := &askModel{rounds: []askRound{
			say("2, 1, 3"),
			callTool("kb_search", "retry policy"),
			say("2, 1, 3"),
			say("done [1]"),
		}}
		req := askRequest(kb, model)
		req.Profile, req.Options.RerankEnabled, req.Options.RerankType = ProfileCustom, true, RerankLLM
		out := mustAsk(t, e, req, Hooks{})
		if st := stageNamed(t, out.Stages, StageRerank); st.Configured != "llm" || st.Ran != "llm" || st.Err != nil {
			t.Errorf("the rerank stage is %+v, want llm, llm and no error", st)
		}
		var ranks int
		for i := range model.callCount() {
			if strings.Contains(model.call(t, i).system, "Rank the numbered passages") {
				ranks++
			}
		}
		if ranks != 2 {
			t.Errorf("the model was asked to rank %d times, want 2: the answer's retrieval and the kb_search call's (calls: %+v)", ranks, model.calls)
		}
		if out.Answer != "done [1]" || out.Status != StatusAnswered {
			t.Errorf("Ask returned %q as %s, want the model's last round as %s", out.Answer, out.Status, StatusAnswered)
		}
	})
}

func TestAskReportsStages(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	// An Ask reports the index and every retrieval stage of its own
	// retrieval, as a Search does. Intent arrives with task 2.2 and the
	// generation stage with task 2.3; there is no memory stage (ruling 9).
	want := []StageReport{
		{Name: StageIndex, Configured: "host-managed", Ran: "ready"},
		{Name: StageCondense, Configured: "on", Ran: "not_needed"},
		{Name: StageTranslation, Configured: "auto", Ran: "same_language"},
		{Name: StageTransform, Configured: "none", Ran: "none"},
		{Name: StageRetrieval, Configured: "hybrid", Ran: "hybrid"},
		{Name: StageRerank, Configured: "off", Ran: "off"},
	}
	model := &askModel{rounds: []askRound{callTool("kb_search", "retry policy"), say("ok")}}
	out := mustAsk(t, e, askRequest(kb, model), Hooks{})
	assertStages(t, out.Stages, want)

	// A kb_search call is a tool's own retrieval: it changes no report.
	var reported []StageReport
	mustAsk(t, e, askRequest(kb, &askModel{rounds: []askRound{say("ok")}}), Hooks{
		OnStage: func(st StageReport) { reported = append(reported, st) },
	})
	assertStages(t, reported, want)
}

func TestAskIsReadOnly(t *testing.T) {
	// An Ask embeds nothing and writes nothing, tools included.
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{
		callTool("read_file", "retry.md"),
		callTool("kb_search", "retry policy"),
		say("done [1]"),
	}}
	before := stampTree(t, kb.Root)
	mustAsk(t, e, askRequest(kb, model), Hooks{})
	if after := stampTree(t, kb.Root); !reflect.DeepEqual(before, after) {
		t.Errorf("an Ask changed the knowledge base: before %v, after %v", before, after)
	}
}

func TestAskMissingRecordedModelIsUnavailable(t *testing.T) {
	// Spec §19 ruling 4 holds for an ask as for a search: nothing is
	// downloaded to satisfy a question.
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

	gone = true
	e := mustOpen(t, Options{AllowDownload: true})
	loads := loader.count()
	model := &askModel{rounds: []askRound{say("ok")}}
	out, err := e.Ask(context.Background(), askRequest(kb, model), Hooks{})
	assertNoOutcome(t, out, err)
	if call := loader.call(t, loads); call.provider != embed.ProviderRembed || call.model != "org/gone" || call.opts.AllowDownload {
		t.Errorf("the loader was asked for %+v, want rembed org/gone with AllowDownload false: an ask never downloads", call)
	}
	if n := loader.count() - loads; n != 1 {
		t.Errorf("the loader was called %d times, want 1: the recorded model, and nothing put in its place", n)
	}
	got := assertError(t, err, CodeModelUnavailable, kbID)
	if got.Stage != StageIndex {
		t.Errorf("Ask returned %v, want the index stage named", err)
	}
	if model.callCount() != 0 {
		t.Errorf("the model was called %d times without the index, want 0", model.callCount())
	}
}

func TestAskHitsAreTheEvidenceInCitationOrder(t *testing.T) {
	// The answer's own retrieval is asked for one passage, and a kb_search
	// call finds another. Outcome.Hits is the evidence in citation order: the
	// passage the answer cites as [1] is first, whoever found the second, and
	// [2] is the one the tool's result showed the model as [2].
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{
		callTool("kb_search", "chunk splitting"),
		say("Retry waits [1]; chunks are split [2]."),
	}}
	req := askRequest(kb, model)
	req.Options.TopK = 1
	var published []int         // how many hits each publication carried
	var publishedOrder []string // the sources of each, in the order published
	out := mustAsk(t, e, req, Hooks{OnEvidence: func(hits []Hit) {
		published = append(published, len(hits))
		publishedOrder = append(publishedOrder, strings.Join(hitNames(hits), ","))
		// What a hook is handed is its own: changing it must not reach the
		// outcome.
		for i := range hits {
			hits[i].Source = "changed by the hook"
		}
	}})

	if out.Status != StatusAnswered || out.Answer != "Retry waits [1]; chunks are split [2]." {
		t.Errorf("Ask returned %q as %s, want the model's answer as %s", out.Answer, out.Status, StatusAnswered)
	}
	if len(out.Hits) != 2 || out.Hits[0].Source != "retry.md" {
		t.Fatalf("the hits are %v, want the answer's own passage retry.md first and the tool's second", hitNames(out.Hits))
	}
	if second := out.Hits[1]; second.Source == out.Hits[0].Source || second.KB != kbID {
		t.Errorf("the second hit is %+v, want another passage of %s, found by kb_search", second, kbID)
	}
	// The evidence was published twice: the answer's own retrieval, then
	// with what the tool found. Both were handed to the hook in order.
	if want := []int{1, 2}; !slices.Equal(published, want) {
		t.Errorf("OnEvidence was handed %d hits a time, want %v: the retrieval's passage, then the two in citation order", published, want)
	}
	if want := []string{hitNames(out.Hits[:1])[0], strings.Join(hitNames(out.Hits), ",")}; !slices.Equal(publishedOrder, want) {
		t.Errorf("OnEvidence was handed the sources %q, want %q: the answer's own passage first both times", publishedOrder, want)
	}
	// The tool's result numbered its find [2].
	var results []string
	for _, msg := range model.call(t, 1).msgs {
		if msg.Role == messages.RoleTool {
			results = append(results, msg.Content)
		}
	}
	if len(results) != 1 || !strings.Contains(results[0], "[2] "+out.Hits[1].Source) {
		t.Errorf("the tool results the model saw are %q, want one that numbers %s as [2]", results, out.Hits[1].Source)
	}
}

// TestAskOutcomeCarriesTheAnswerMeta pins that Ask hands the host the
// diagnostics the agent made: the CLI and the TUI have always shown them, and
// Task 1.11 dropped them at the engine boundary (ruling P89).
func TestAskOutcomeCarriesTheAnswerMeta(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)

	const answer = "The retry policy waits 200 milliseconds between two attempts [1]."
	// The classifier is on, as it is by default: the scripted model routes
	// the question and then answers it.
	model := &askModel{rounds: []askRound{
		say(`{"intent":"deep_rag","reason":"the question is complex"}`),
		say(answer),
	}}
	req := askRequest(kb, model)
	req.Options = QueryOptions{}
	out := mustAsk(t, e, req, Hooks{})

	const wantReason = "the question is complex"
	if out.Meta.Intent != intent.DeepRAG || out.Meta.IntentReason != wantReason || out.Meta.IntentEngine != intent.EngineLLM {
		t.Errorf("Outcome.Meta = %+v, want intent %q, reason %q and engine %q from the classifier", out.Meta, intent.DeepRAG, wantReason, intent.EngineLLM)
	}
	if out.Meta.Degraded || out.Meta.Reason != "" {
		t.Errorf("Outcome.Meta = %+v, want the diagnostics of a grounded answer", out.Meta)
	}
	if out.ActiveLang != LangEn {
		t.Errorf("ActiveLang = %q, want en: the language of the answer is carried with its meta", out.ActiveLang)
	}
}

// TestAskOutcomeMetaMapsAgentDiagnostics covers every field of the mapping:
// losing one of them silently changes `kbcli ask --json`.
func TestAskOutcomeMetaMapsAgentDiagnostics(t *testing.T) {
	in := agent.AnswerMeta{
		Intent:        intent.DeepRAG,
		IntentReason:  "complex question",
		IntentEngine:  intent.EngineLLM,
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
	want := AnswerMeta{
		Intent:        in.Intent,
		IntentReason:  in.IntentReason,
		IntentEngine:  in.IntentEngine,
		Condensed:     in.Condensed,
		Original:      in.Original,
		Rewritten:     in.Rewritten,
		Method:        in.Method,
		SearchQuery:   in.SearchQuery,
		QueryLang:     in.QueryLang,
		KBLang:        in.KBLang,
		Translated:    in.Translated,
		TranslateFrom: in.TranslateFrom,
		TranslateTo:   in.TranslateTo,
		Degraded:      in.Degraded,
		Reason:        in.Reason,
	}
	if got := answerMetaFrom(in); got != want {
		t.Errorf("answerMetaFrom(%+v) = %+v, want %+v", in, got, want)
	}
}
