package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/projanvil/langchain-golang/core/messages"
)

// hookLine is one call of a hook of an answer: what it said, and the
// goroutine it came from.
type hookLine struct {
	text      string
	goroutine string
}

// hookLog records the calls of every hook of one answer, in the order they
// came. The tools of an answer run on the agent's own goroutines, so the log
// is locked.
type hookLog struct {
	mu    sync.Mutex
	lines []hookLine
}

func (l *hookLog) add(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, hookLine{text: text, goroutine: goroutineID()})
}

// hooks are the AnswerOptions callbacks that log into l.
func (l *hookLog) options() func(*AnswerOptions) {
	return func(o *AnswerOptions) {
		o.OnEvidence = func(hits []index.Hit) { l.add("evidence " + strings.Join(hitSources(hits), ",")) }
		o.OnTool = func(name, phase, input string, err error) {
			l.add("tool " + name + " " + phase)
		}
	}
}

// streamHooks are the StreamHooks that log into l.
func (l *hookLog) streamHooks() StreamHooks {
	return StreamHooks{
		OnDelta: func(delta string) { l.add("delta " + delta) },
		OnReset: func() { l.add("reset") },
	}
}

// texts returns what the hooks said, in order.
func (l *hookLog) texts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.lines))
	for i, line := range l.lines {
		out[i] = line.text
	}
	return out
}

// assertFrom fails unless every line came from goroutine.
func (l *hookLog) assertFrom(t *testing.T, goroutine string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, line := range l.lines {
		if line.goroutine != goroutine {
			t.Errorf("hook call %d (%q) came from %s, want %s: the goroutine that called Run", i+1, line.text, line.goroutine, goroutine)
		}
	}
}

// workspace is a folder with one file, for the file tools to read.
func workspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("alpha\n"), 0o600); err != nil {
		t.Fatalf("write the document: %v", err)
	}
	return root
}

// streamed returns rounds as a model streams them when streaming is set:
// every round gets a stream, the text of a round being its deltas.
func streamed(rounds []modelRound, streaming bool) []modelRound {
	if !streaming {
		return rounds
	}
	out := append([]modelRound(nil), rounds...)
	for i := range out {
		if out[i].stream == nil {
			out[i].stream = []string{}
		}
	}
	return out
}

func TestToolEventsAreReported(t *testing.T) {
	// The answer's own agent runs the tools: a kb_search, then a read_file
	// of a path outside the root. The main retrieval finds doc1 and doc2; the
	// kb_search finds doc3 as well.
	for _, streaming := range []bool{false, true} {
		name := "through Invoke"
		if streaming {
			name = "through Stream"
		}
		t.Run(name, func(t *testing.T) {
			root := workspace(t)
			ret := &fakeRetriever{perCall: [][]index.Hit{makeHits(2), {makeHits(3)[2], makeHits(2)[0]}}}
			model := &scriptedChatModel{rounds: streamed([]modelRound{
				{text: "Let me look.", toolCalls: []messages.ToolCall{toolCall("kb_search", "retry policy")}, stream: []string{"Let me look."}},
				{toolCalls: []messages.ToolCall{toolCall("read_file", "../outside.txt")}},
				{text: "The policy is in a.md [1].", stream: []string{"The policy ", "is in a.md [1]."}},
			}, streaming)}
			log := &hookLog{}
			opts := answerOptions(ret)
			opts.Model, opts.Root = model, root
			// The real agent counts every model round and every tools round
			// as a step: two tool rounds need more than the tests' three.
			opts.MaxIterations = 10
			log.options()(&opts)
			a, err := NewAnswer(opts)
			if err != nil {
				t.Fatalf("NewAnswer: %v", err)
			}

			// The tools: kb_search start and end; read_file start, then
			// error because fsResolve rejects the path.
			tools := []string{
				"tool kb_search start",
				"evidence doc1.md,doc2.md,doc3.md",
				"tool kb_search end",
				"tool read_file start",
				"tool read_file error",
			}
			var want []string
			if streaming {
				want = []string{"evidence doc1.md,doc2.md", "delta Let me look.", "reset"}
			} else {
				want = []string{"evidence doc1.md,doc2.md"}
			}
			want = append(want, tools...)
			if streaming {
				want = append(want, "delta The policy ", "delta is in a.md [1].")
			}

			caller := goroutineID()
			var hooks StreamHooks
			if streaming {
				hooks = log.streamHooks()
			}
			res, err := a.Run(context.Background(), nil, "what is the retry policy?", hooks)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got := log.texts(); !reflect.DeepEqual(got, want) {
				t.Errorf("the hooks were called as %q,\nwant %q", got, want)
			}
			// Every hook, the tools' included, ran on the goroutine that
			// called Run and never at the same time as another.
			log.assertFrom(t, caller)
			if res.Answer != "The policy is in a.md [1]." {
				t.Errorf("the answer is %q, want the last model round", res.Answer)
			}
		})
	}
}

func TestFileToolsReportAnEndOrAnError(t *testing.T) {
	cases := []struct {
		name    string
		tool    string
		input   string
		phase   string
		errText string // a fragment of the error of an "error" event
	}{
		{"ls of the root ends", "ls", "", "end", ""},
		{"read_file of a file in the root ends", "read_file", "a.md", "end", ""},
		{"ls of a folder that is not there is an error", "ls", "missing", "error", "missing"},
		{"read_file of a path outside the root is an error", "read_file", "../outside.md", "error", "path escapes the workspace"},
		{"read_file of an absolute path is an error", "read_file", "/etc/hosts", "error", "absolute paths are not allowed"},
		{"glob with an empty pattern is an error", "glob", "   ", "error", "pattern is empty"},
		{"grep with an empty pattern is an error", "grep", "", "error", "pattern is empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ret := &fakeRetriever{hits: makeHits(1)}
			model := &scriptedChatModel{rounds: []modelRound{
				{toolCalls: []messages.ToolCall{toolCall(c.tool, c.input)}},
				{text: "done"},
			}}
			var events []recordedToolEvent
			opts := answerOptions(ret)
			opts.Model, opts.Root = model, workspace(t)
			opts.OnTool = func(name, phase, input string, err error) {
				events = append(events, recordedToolEvent{name: name, phase: phase, input: input, err: err})
			}
			a, err := NewAnswer(opts)
			if err != nil {
				t.Fatalf("NewAnswer: %v", err)
			}
			if _, err := a.Run(context.Background(), nil, "what?", StreamHooks{}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			if len(events) != 2 {
				t.Fatalf("%s reported %+v, want a start and then %s", c.tool, events, c.phase)
			}
			start, done := events[0], events[1]
			if start.phase != "start" || start.name != c.tool || start.input != c.input || start.err != nil {
				t.Errorf("the first event is %+v, want the start of %s with the input %q and no error", start, c.tool, c.input)
			}
			if done.phase != c.phase || done.name != c.tool || done.input != c.input {
				t.Errorf("the second event is %+v, want %s of %s with the input %q", done, c.phase, c.tool, c.input)
			}
			if c.phase == "error" && (done.err == nil || !strings.Contains(done.err.Error(), c.errText)) {
				t.Errorf("the error of the second event is %v, want one that says %q", done.err, c.errText)
			}
			if c.phase == "end" && done.err != nil {
				t.Errorf("an ended %s carried the error %v, want none", c.tool, done.err)
			}
		})
	}
}

// recordedToolEvent is what OnTool was told, once.
type recordedToolEvent struct {
	name, phase, input string
	err                error
}

func TestKbSearchReportsAnErrorWhenRetrievalFails(t *testing.T) {
	boom := errors.New("the store is down")
	// The answer's own retrieval succeeds; the kb_search tool's fails.
	ret := &fakeRetriever{perCall: [][]index.Hit{makeHits(1), nil}, errs: []error{nil, boom}}
	model := &scriptedChatModel{rounds: []modelRound{
		{toolCalls: []messages.ToolCall{toolCall("kb_search", "anything")}},
		{text: "done"},
	}}
	var events []recordedToolEvent
	opts := answerOptions(ret)
	opts.Model = model
	opts.OnTool = func(name, phase, input string, err error) {
		events = append(events, recordedToolEvent{name: name, phase: phase, input: input, err: err})
	}
	a, err := NewAnswer(opts)
	if err != nil {
		t.Fatalf("NewAnswer: %v", err)
	}
	if _, err := a.Run(context.Background(), nil, "what?", StreamHooks{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []string{"start", "error"}
	if len(events) != len(want) {
		t.Fatalf("kb_search reported %+v, want a start and an error", events)
	}
	for i, phase := range want {
		if events[i].name != "kb_search" || events[i].phase != phase || events[i].input != "anything" {
			t.Errorf("event %d is %+v, want kb_search %s for %q", i+1, events[i], phase, "anything")
		}
	}
	if err := events[1].err; err == nil || !errors.Is(err, boom) {
		t.Errorf("the error event carries %v, want one that wraps the retrieval's", err)
	}
}
