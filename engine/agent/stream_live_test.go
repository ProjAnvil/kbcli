package agent

// These tests drive a real chat model from the OpenAI Chat Completions adapter
// (github.com/projanvil/langchain-golang/partners/openai, WithChatCompletions)
// over a server-sent-events stream, through the real answer built by
// NewAnswer, as the app's adapter builds it. Nothing between the HTTP response
// and the hooks is stubbed.
// The only fake is the endpoint: an httptest server that answers
// POST /chat/completions with scripted streams.
//
// The stream format below is the one the adapter's decoder accepts
// (partners/openai/chat_completions_stream.go, and its own tests in
// chat_completions_stream_test.go):
//
//   - The body is scanned line by line. Only lines that start with "data:"
//     are read; a blank line and any other line are skipped.
//   - A data line carries one JSON event: {"choices":[{"delta":{...}}]}. A
//     "content" delta becomes one text chunk. A "tool_calls" delta carries
//     {index, id, function:{name, arguments}}; the adapter accumulates each
//     call by index (id and name are kept from the first slice, argument
//     strings are concatenated) and emits the assembled call only when the
//     stream ends.
//   - A choice may carry "finish_reason"; the adapter remembers it for the end.
//   - A choices-less event with a "usage" object (the API sends one because
//     the adapter requests stream_options.include_usage) becomes an empty
//     chunk that carries only the usage.
//   - The stream ends with the line "data: [DONE]". On it the adapter emits
//     the tool calls it assembled itself. The scripted streams end with that
//     line because the real API does, and because the adapter's own tests do.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine/embed"
	"github.com/ProjAnvil/kbcli/engine/index"
	"github.com/ProjAnvil/kbcli/engine/intent"
	"github.com/ProjAnvil/kbcli/engine/retrieval"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	"github.com/projanvil/langchain-golang/partners/openai"
)

// streamDone ends every scripted stream.
const streamDone = "data: [DONE]\n\n"

// streamRole is the first event of a stream: the API announces the role with
// an empty content delta, which the adapter emits nothing for.
const streamRole = `{"choices":[{"delta":{"role":"assistant","content":""}}]}`

func TestAskStreamHookedLiveAdapterPlainAnswer(t *testing.T) {
	wantDeltas := []string{"Retry uses ", "exponential backoff ", "with jitter."}
	fake := newStreamFake(t, textRound(wantDeltas...))
	a := newLiveAnswer(t, fake)
	log := &streamLog{}

	res, err := a.Run(t.Context(), nil, "retry backoff", log.hooks())
	if err != nil {
		t.Fatalf("the streamed answer: %v", err)
	}
	answer, hits := res.Answer, res.Hits
	if len(hits) == 0 {
		t.Fatal("retrieval found no evidence; the answer only calls the model when the real store returns hits")
	}

	// The deltas arrive one per content event, in order, and make up the answer.
	if !slices.Equal(log.deltas, wantDeltas) {
		t.Fatalf("deltas = %q, want %q", log.deltas, wantDeltas)
	}
	if got := strings.Join(log.deltas, ""); got != answer {
		t.Fatalf("the deltas concatenate to %q but the answer is %q", got, answer)
	}
	if answer != strings.Join(wantDeltas, "") {
		t.Fatalf("answer = %q, want the streamed text %q", answer, strings.Join(wantDeltas, ""))
	}
	if len(log.atReset) != 0 {
		t.Fatalf("OnReset was called %d times on a plain answer, want 0", len(log.atReset))
	}

	requests := fake.wantRequests(t, 1)
	for i, req := range requests {
		if req.Model != liveModel {
			t.Fatalf("request %d sent model %q, want %q", i+1, req.Model, liveModel)
		}
	}
}

func TestAskStreamHookedLiveAdapterToolRoundThenAnswer(t *testing.T) {
	preamble := []string{"Let me search ", "the knowledge base."}
	wantDeltas := []string{"Retry doubles ", "the backoff delay ", "with jitter."}
	fake := newStreamFake(t, toolRound(preamble...), textRound(wantDeltas...))
	a := newLiveAnswer(t, fake)
	log := &streamLog{}

	res, err := a.Run(t.Context(), nil, "retry backoff", log.hooks())
	if err != nil {
		t.Fatalf("the streamed answer: %v", err)
	}
	answer := res.Answer

	// The first round ends in a tool call after delivering its preamble, so
	// the consumer is told exactly once to discard what it has shown.
	if len(log.atReset) != 1 {
		t.Fatalf("OnReset was called %d times, want 1 (deltas so far: %q)", len(log.atReset), log.deltas)
	}
	if !slices.Equal(log.atReset[0], preamble) {
		t.Fatalf("deltas delivered before the reset = %q, want the tool round's preamble %q", log.atReset[0], preamble)
	}
	if !slices.Equal(log.deltas, append(slices.Clone(preamble), wantDeltas...)) {
		t.Fatalf("deltas = %q, want the preamble followed by the answer %q", log.deltas, append(slices.Clone(preamble), wantDeltas...))
	}

	// The answer is the second round's text only.
	for _, d := range preamble {
		if strings.Contains(answer, d) {
			t.Fatalf("the answer contains the discarded preamble %q: %q", d, answer)
		}
	}
	if want := strings.Join(wantDeltas, ""); answer != want {
		t.Fatalf("answer = %q, want the second round's text %q", answer, want)
	}

	// Two requests, both streaming: the tool round and the answer round. A
	// third request, or one that is not a streaming request, would mean the
	// answer re-ran the model through the non-streaming Invoke path.
	requests := fake.wantRequests(t, 2)

	// The second request replays the tool call and carries the tool's result,
	// which is only possible if the streamed tool call reached kb_search.
	messages := requests[1].Messages
	if len(messages) < 2 {
		t.Fatalf("request 2 carries %d messages, want at least the tool call and its result", len(messages))
	}
	first, last := messages[len(messages)-2], messages[len(messages)-1]
	if first.Role != "assistant" || len(first.ToolCalls) != 1 {
		t.Fatalf("the second-last message of request 2 is not the assistant's tool call: %+v", first)
	}
	call := first.ToolCalls[0]
	if call.ID != "call_1" || call.Type != "function" || call.Function.Name != "kb_search" {
		t.Fatalf("the replayed tool call = %+v, want call_1 function kb_search", call)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		t.Fatalf("the replayed tool call's arguments %q do not decode: %v", call.Function.Arguments, err)
	}
	if args["tool_input"] != "retry backoff" {
		t.Fatalf("kb_search was called with %q, want %q", call.Function.Arguments, `{"tool_input":"retry backoff"}`)
	}
	if last.Role != "tool" || last.ToolCallID != "call_1" || strings.TrimSpace(last.Content) == "" {
		t.Fatalf("the last message of request 2 is not the kb_search result: %+v", last)
	}
}

// --- scripted endpoint ---

const liveModel = "kbcli-stream-test"

// streamRequest is the part of a Chat Completions request body the tests read.
type streamRequest struct {
	Model    string          `json:"model"`
	Stream   bool            `json:"stream"`
	Messages []streamMessage `json:"messages"`
}

// streamMessage is one entry of a request's "messages" array.
type streamMessage struct {
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	ToolCallID string           `json:"tool_call_id"`
	ToolCalls  []streamToolCall `json:"tool_calls"`
}

// streamToolCall is a function call an assistant message replays.
type streamToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// streamFake is an endpoint that answers POST /chat/completions with one
// scripted server-sent-events stream per request: the first request gets the
// first round, and so on. It records every request it receives. A request
// that arrives after the scripted rounds are used up gets a server error, so
// an unexpected extra model call fails instead of quietly succeeding.
type streamFake struct {
	URL string

	mu         sync.Mutex
	rounds     [][]string
	requests   []streamRequest
	unexpected []string
}

func newStreamFake(t *testing.T, rounds ...[]string) *streamFake {
	t.Helper()
	f := &streamFake{rounds: rounds}
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	f.URL = server.URL
	return f
}

func (f *streamFake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
		f.mu.Lock()
		f.unexpected = append(f.unexpected, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	var req streamRequest
	decodeErr := json.NewDecoder(r.Body).Decode(&req)

	f.mu.Lock()
	n := len(f.requests)
	f.requests = append(f.requests, req)
	f.mu.Unlock()

	if decodeErr != nil {
		http.Error(w, decodeErr.Error(), http.StatusBadRequest)
		return
	}
	if n >= len(f.rounds) {
		http.Error(w, "no scripted round left", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	for _, frame := range f.rounds[n] {
		fmt.Fprint(w, frame)
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// wantRequests returns the recorded requests and fails unless there are
// exactly n, every one addressed to /chat/completions and every one a
// streaming request.
func (f *streamFake) wantRequests(t *testing.T, n int) []streamRequest {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.unexpected) > 0 {
		t.Fatalf("requests to something other than POST /chat/completions: %q", f.unexpected)
	}
	if len(f.requests) != n {
		t.Fatalf("the endpoint saw %d requests, want %d:\n%+v", len(f.requests), n, f.requests)
	}
	for i, req := range f.requests {
		if !req.Stream {
			t.Fatalf("request %d is not a streaming request (stream=false): the model was re-run through the non-streaming path", i+1)
		}
	}
	return slices.Clone(f.requests)
}

// --- stream frames ---

// streamFrame wraps one JSON event in the framing the adapter scans: a
// "data:" line ended by a blank line.
func streamFrame(event string) string {
	return "data: " + event + "\n\n"
}

// streamContent is one content delta.
func streamContent(text string) string {
	encoded, err := json.Marshal(text) // a string always marshals
	if err != nil {
		panic(err)
	}
	return streamFrame(`{"choices":[{"delta":{"content":` + string(encoded) + `}}]}`)
}

// streamFinish is the choice that only carries the finish reason.
func streamFinish(reason string) string {
	return streamFrame(`{"choices":[{"delta":{},"finish_reason":"` + reason + `"}]}`)
}

// streamUsage is the choices-less tail event with the token usage.
func streamUsage() string {
	return streamFrame(`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":7,"total_tokens":19}}`)
}

// textRound is a stream that answers in text: role, one content delta per
// part, the stop reason, the usage tail and [DONE].
func textRound(parts ...string) []string {
	frames := []string{streamFrame(streamRole)}
	for _, p := range parts {
		frames = append(frames, streamContent(p))
	}
	return append(frames, streamFinish("stop"), streamUsage(), streamDone)
}

// toolRound is a stream that speaks a preamble and then calls kb_search. The
// call arrives in two slices, the way the API splits one: the first carries
// the index, the id and the name, the second only the rest of the arguments.
// tool_input is the single argument the kb_search tool declares.
func toolRound(preamble ...string) []string {
	frames := []string{streamFrame(streamRole)}
	for _, p := range preamble {
		frames = append(frames, streamContent(p))
	}
	return append(frames,
		streamFrame(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"kb_search","arguments":"{\"tool_input\":"}}]}}]}`),
		streamFrame(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"retry backoff\"}"}}]}}]}`),
		streamFinish("tool_calls"),
		streamDone,
	)
}

// --- the real answer ---

// newLiveAnswer builds the answer as the app's adapter does, NewAnswer over a
// small real index, with the real adapter's chat model pointed at the fake
// endpoint.
func newLiveAnswer(t *testing.T, fake *streamFake) AnswerRunner {
	t.Helper()
	// The adapter reads a per-chunk deadline from the environment when the
	// model is built. Clear it so nothing ambient can cut the stream short.
	t.Setenv("LANGCHAIN_OPENAI_STREAM_CHUNK_TIMEOUT_S", "")

	emb, err := embed.Load(context.Background(), embed.ProviderLocal, "", embed.LoadOptions{AllowDownload: true}, nil)
	if err != nil {
		t.Fatalf("build the local hash embedder: %v", err)
	}
	store := index.New(emb, t.TempDir())
	err = store.Add([]index.Chunk{
		{ID: "retry-1", Source: "retry.md", Heading: "Retry", Body: "Retry uses exponential backoff with jitter.", Text: "retry.md Retry uses exponential backoff with jitter."},
		{ID: "deploy-1", Source: "deploy.md", Heading: "Deploy", Body: "Deploy runs on Fridays.", Text: "deploy.md Deploy runs on Fridays."},
	})
	if err != nil {
		t.Fatalf("index the live chunks: %v", err)
	}

	// The chat model is the one buildModel makes in internal/app for the
	// OpenAI-compatible provider, written out here because this package
	// cannot import the app: the fake endpoint is the only base URL. Its
	// settings are those of config.Default().
	model := openai.NewChatModel(
		modelconfig.WithModel(liveModel),
		modelconfig.WithBaseURL(fake.URL),
		modelconfig.WithAPIKey(""),
		modelconfig.WithTimeout(120*time.Second),
	).WithChatCompletions()

	// Every model call in these tests has to be a streaming answer round, so
	// the calls the answer would otherwise make before it are switched off:
	// intent classification, query condensing and query translation.
	ret, err := retrieval.New(retrieval.Options{
		Settings: retrieval.Settings{QueryTranslation: retrieval.QueryTranslationOff, CondenseEnabled: false},
		Sources:  []retrieval.Source{retrieval.Single(store)},
		Complete: CompleteWith(model),
		Embedder: emb,
	})
	if err != nil {
		t.Fatalf("build the retriever: %v", err)
	}
	built, err := NewAnswer(AnswerOptions{
		Model:                model,
		Retriever:            ret,
		Classifier:           intent.New(intent.ModeOff, "en", nil),
		Root:                 store.Root(),
		Agent:                "react",
		MaxIterations:        50,
		TopK:                 6,
		ContextCharBudget:    16000,
		ContextMaxChunkChars: 1600,
		Lang:                 "en",
		Sink:                 NewSink(),
	})
	if err != nil {
		t.Fatalf("build the answer: %v", err)
	}
	return built
}

// --- hook log ---

// streamLog records what the streaming hooks deliver.
type streamLog struct {
	// deltas holds every OnDelta text in arrival order.
	deltas []string
	// atReset holds, for each OnReset call, the deltas delivered so far.
	atReset [][]string
}

func (l *streamLog) hooks() StreamHooks {
	return StreamHooks{
		OnDelta: func(d string) { l.deltas = append(l.deltas, d) },
		OnReset: func() { l.atReset = append(l.atReset, slices.Clone(l.deltas)) },
	}
}
