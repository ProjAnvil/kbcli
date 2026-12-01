package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
)

// TestDeniedFileToolReportsDeniedAndAnErrorResult drives the real agent: the
// tool must report "denied" through OnTool (not "error" or "end"), and the
// model must receive an error message instead of the denied file's content.
func TestDeniedFileToolReportsDeniedAndAnErrorResult(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tool  string
		input string
	}{
		{"ls", "ls", "secret"},
		{"read_file", "read_file", "secret/keys.txt"},
		{"glob", "glob", "secret/*.txt"},
		{"grep", "grep", "SECRET\tsecret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := denyWorkspace(t)
			file := filepath.Join(root, "secret", "keys.txt")
			if err := os.WriteFile(file, []byte("SECRET TOKEN\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ret := &fakeRetriever{hits: makeHits(1)}
			model := &scriptedChatModel{rounds: []modelRound{
				{toolCalls: []messages.ToolCall{toolCall(tc.tool, tc.input)}},
				{text: "done"},
			}}
			var events []recordedToolEvent
			opts := answerOptions(ret)
			opts.Model, opts.Root, opts.FSDeny = model, root, []string{"secret"}
			opts.OnTool = func(name, phase, input string, err error) {
				events = append(events, recordedToolEvent{name: name, phase: phase, input: input, err: err})
			}
			a, err := NewAnswer(opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Run(context.Background(), nil, "what?", StreamHooks{}); err != nil {
				t.Fatal(err)
			}
			if len(events) != 2 {
				t.Fatalf("%s reported %+v, want a start and a denied event", tc.tool, events)
			}
			start, done := events[0], events[1]
			if start.name != tc.tool || start.phase != "start" || start.input != tc.input || start.err != nil {
				t.Errorf("first event is %+v, want the start of %s with input %q", start, tc.tool, tc.input)
			}
			if done.name != tc.tool || done.phase != "denied" || done.input != tc.input || done.err == nil {
				t.Fatalf("second event is %+v, want a denied %s with input %q and an error", done, tc.tool, tc.input)
			}
			if !strings.Contains(done.err.Error(), "denied") {
				t.Errorf("the denied error is %v, want one that says denied", done.err)
			}
			assertModelGotDenial(t, model, tc.tool)
		})
	}
}

// assertModelGotDenial checks the messages of the model round after the tool
// call: an error ToolMessage, with no denied content.
func assertModelGotDenial(t *testing.T, model *scriptedChatModel, tool string) {
	t.Helper()
	if model.callCount() < 2 {
		t.Fatalf("the model was called %d times, want a round after %s", model.callCount(), tool)
	}
	msgs := model.calls[1]
	found := false
	for _, m := range msgs {
		if m.Role != messages.RoleTool {
			continue
		}
		found = true
		if !strings.Contains(m.Content, "Error:") || !strings.Contains(m.Content, "denied") {
			t.Errorf("the tool message is %q, want an error result that says denied", m.Content)
		}
		if strings.Contains(m.Content, "SECRET TOKEN") {
			t.Errorf("the tool message leaked denied content: %q", m.Content)
		}
	}
	if !found {
		t.Fatalf("the second model call has no tool message: %+v", msgs)
	}
}
