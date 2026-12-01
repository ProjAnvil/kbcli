package agent

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/core/schema"
	"github.com/projanvil/langchain-golang/core/tools"
)

// fakeRetriever is a minimal retrieval.TracedRetriever for agent tests. It
// returns canned hits/errors and records the arguments of the last call so
// tests can assert how the answer and the tool drive the optimized pipeline.
// One fake may serve several answers at once.
type fakeRetriever struct {
	mu   sync.Mutex
	hits []index.Hit
	err  error
	// perCall, when set, is what each call in turn returns: call i answers
	// with perCall[min(i, len-1)]. It lets a test give the kb_search tool other
	// hits than the answer's own retrieval.
	perCall [][]index.Hit
	// errs, when set, is the error of each call in turn, the same way.
	errs []error
	// byQuery, when set, gives the hits of a call from its query, so answers
	// that share the fake can each retrieve their own evidence. It replaces
	// hits and perCall.
	byQuery map[string][]index.Hit

	searchCalls      int
	quickCalls       int
	withHistoryCalls int
	gotQuery         string
	gotK             int
	gotHistory       []retrieval.Turn
}

func (f *fakeRetriever) Search(ctx context.Context, query string, k int) ([]index.Hit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searchCalls++
	f.gotQuery, f.gotK = query, k
	return f.answer(query), f.failure()
}

func (f *fakeRetriever) SearchQuick(ctx context.Context, query string, k int) ([]index.Hit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quickCalls++
	f.gotQuery, f.gotK = query, k
	return f.answer(query), f.failure()
}

func (f *fakeRetriever) SearchWithHistory(ctx context.Context, query string, k int, history []retrieval.Turn) ([]index.Hit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.withHistoryCalls++
	f.gotQuery, f.gotK, f.gotHistory = query, k, history
	return f.answer(query), f.failure()
}

// Run is the traced entry point; the answer does not call it, but the
// retriever is a TracedRetriever only with it.
func (f *fakeRetriever) Run(ctx context.Context, s retrieval.Settings, in retrieval.Input) (retrieval.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return retrieval.Result{Hits: f.answer(in.Query)}, f.failure()
}

// stubInvoker records the messages it received and returns canned output.
type stubInvoker struct {
	msgs []messages.Message
	err  error
	got  []messages.Message
}

func (s *stubInvoker) Invoke(ctx context.Context, msgs []messages.Message) ([]messages.Message, error) {
	s.got = msgs
	return s.msgs, s.err
}

// answer is the hits of the call being served for query, which holds f.mu.
func (f *fakeRetriever) answer(query string) []index.Hit {
	if f.byQuery != nil {
		return f.byQuery[query]
	}
	if len(f.perCall) == 0 {
		return f.hits
	}
	return f.perCall[f.at(len(f.perCall))]
}

// failure is the error of the call being served, which holds f.mu.
func (f *fakeRetriever) failure() error {
	if len(f.errs) == 0 {
		return f.err
	}
	return f.errs[f.at(len(f.errs))]
}

// at is the index of the call being served in a per-call list of n entries:
// the first call is 0, and a call past the list's end takes its last entry.
// It holds f.mu.
func (f *fakeRetriever) at(n int) int {
	i := f.searchCalls + f.quickCalls + f.withHistoryCalls - 1
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// makeHits builds n predictable hits for assertions.
func makeHits(n int) []index.Hit {
	hits := make([]index.Hit, n)
	for i := range hits {
		hits[i] = index.Hit{
			Rank:  i + 1,
			Score: 0.9 - float64(i)*0.1,
			Dist:  float64(i) * 0.1,
			Chunk: index.Chunk{
				ID:       fmt.Sprintf("id-%d", i+1),
				Source:   fmt.Sprintf("doc%d.md", i+1),
				Body:     fmt.Sprintf("body %d", i+1),
				Text:     fmt.Sprintf("text %d", i+1),
				Vector:   []float32{float32(i)},
				Metadata: map[string]string{"k": "v"},
			},
		}
	}
	return hits
}

// testTopK is the top_k of the agent tests' answers.
const testTopK = 5

// answerOptions returns the options of an answer in the agent tests. The
// numbers mirror config.Default's for them, so TrimToBudget and the citation
// formatter run without trimming the tiny test evidence.
func answerOptions(ret retrieval.TracedRetriever) AnswerOptions {
	return AnswerOptions{
		Retriever:            ret,
		RetryStream:          true, // lenient hosts keep today's stream fallback
		Agent:                "react",
		MaxIterations:        3,
		TopK:                 testTopK,
		ContextCharBudget:    16000,
		ContextMaxChunkChars: 800,
		Lang:                 "en",
	}
}

// chatSystemAndUser splits a message list the way a completion reads it: the
// first message is the system prompt and the last the user text.
func chatSystemAndUser(input []messages.Message) (string, string) {
	var system, user string
	if len(input) > 0 {
		system, user = input[0].Content, input[len(input)-1].Content
	}
	return system, user
}

// completionModel is the language.ChatModel over one completion function: the
// model CompleteWith and the intent classifier call. calls holds the system
// prompt of every call, in order.
type completionModel struct {
	mu       sync.Mutex
	complete func(ctx context.Context, system, user string) (string, error)
	calls    [][2]string // the system prompt and the user text of each call
}

func newCompletionModel(complete func(ctx context.Context, system, user string) (string, error)) *completionModel {
	return &completionModel{complete: complete}
}

func (m *completionModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	system, user := chatSystemAndUser(input)
	m.mu.Lock()
	m.calls = append(m.calls, [2]string{system, user})
	m.mu.Unlock()
	out, err := m.complete(ctx, system, user)
	if err != nil {
		return messages.Message{}, err
	}
	return messages.AI(out), nil
}

func (m *completionModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *completionModel) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
	return nil, errors.New("completionModel: Batch is not used by these tests")
}

func (m *completionModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	return nil, errors.New("completionModel: Stream is not used by these tests")
}

func (m *completionModel) BindTools([]tools.Tool) (language.ChatModel, error) { return m, nil }

func (m *completionModel) Capabilities() language.ChatModelCapabilities {
	return language.ChatModelCapabilities{}
}

func (m *completionModel) InputSchema() schema.Schema {
	return schema.Schema{"type": "array", "description": "chat messages"}
}

func (m *completionModel) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{"role": schema.String("message role"), "content": schema.String("message content")})
}

// modelRound is one scripted round of scriptedChatModel: the text the model
// says, the tool calls it asks for, or the error it fails with.
type modelRound struct {
	text      string
	toolCalls []messages.ToolCall
	// stream is what Stream delivers: the deltas, then the tool calls. nil
	// means the round cannot be streamed and Stream fails without consuming
	// it, so an Invoke that follows sees the same round.
	stream []string
	err    error
}

// scriptedChatModel is a language.ChatModel that answers each call with the
// next round, so a test can drive the real agent through a tool round. It
// records the messages of every call.
type scriptedChatModel struct {
	mu     sync.Mutex
	rounds []modelRound
	calls  [][]messages.Message
	bound  []tools.Tool // the tools of the last BindTools
}

func (m *scriptedChatModel) Invoke(ctx context.Context, input []messages.Message, opts ...runnables.Option) (messages.Message, error) {
	round, err := m.take(input)
	if err != nil {
		return messages.Message{}, err
	}
	msg := messages.AI(round.text)
	msg.ToolCalls = round.toolCalls
	return msg, nil
}

func (m *scriptedChatModel) Stream(ctx context.Context, input []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	m.mu.Lock()
	next := len(m.calls)
	m.mu.Unlock()
	if next >= len(m.rounds) {
		return nil, fmt.Errorf("scriptedChatModel: call %d has no round", next+1)
	}
	if m.rounds[next].stream == nil {
		return nil, errors.New("scriptedChatModel: this round cannot be streamed")
	}
	round, err := m.take(input)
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

// take records a call and consumes its round.
func (m *scriptedChatModel) take(input []messages.Message) (modelRound, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := len(m.calls)
	m.calls = append(m.calls, input)
	if i >= len(m.rounds) {
		return modelRound{}, fmt.Errorf("scriptedChatModel: call %d has no round", i+1)
	}
	round := m.rounds[i]
	if round.err != nil {
		return modelRound{}, round.err
	}
	return round, nil
}

func (m *scriptedChatModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// BoundTools returns the names of the tools the agent bound for its last
// model call.
func (m *scriptedChatModel) BoundTools() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, len(m.bound))
	for i, t := range m.bound {
		names[i] = t.Name()
	}
	return names
}

func (m *scriptedChatModel) Batch(ctx context.Context, inputs [][]messages.Message, opts ...runnables.Option) ([]messages.Message, error) {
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

// BindTools records the tools and returns the same model: an agent binds its
// tools before each model call and talks to the model that comes back.
func (m *scriptedChatModel) BindTools(bound []tools.Tool) (language.ChatModel, error) {
	m.mu.Lock()
	m.bound = bound
	m.mu.Unlock()
	return m, nil
}

func (m *scriptedChatModel) Capabilities() language.ChatModelCapabilities {
	return language.ChatModelCapabilities{ToolCalling: true, Streaming: true}
}

func (m *scriptedChatModel) InputSchema() schema.Schema {
	return schema.Schema{"type": "array", "description": "chat messages"}
}

func (m *scriptedChatModel) OutputSchema() schema.Schema {
	return schema.Object(map[string]schema.Schema{"role": schema.String("message role"), "content": schema.String("message content")})
}

// toolCall is a model's request to call a simple tool with one string input.
func toolCall(name, input string) messages.ToolCall {
	return messages.ToolCall{ID: "call-" + name, Name: name, Args: map[string]any{"tool_input": input}}
}

// goroutineID is the id of the calling goroutine, as runtime.Stack names it.
func goroutineID() string {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	// "goroutine 123 [running]:" -> "123"
	fields := strings.Fields(strings.TrimPrefix(string(buf[:n]), "goroutine"))
	return fields[0]
}
