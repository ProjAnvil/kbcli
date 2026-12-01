package engine

import (
	"strings"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
)

// TestAskReportsToolDenied pins the engine's public ToolDenied phase: a denied
// file tool is reported through OnTool with its name and input, and the model
// gets an error result instead of the denied file's content.
func TestAskReportsToolDenied(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	kb := askDocs(t, e)
	model := &askModel{rounds: []askRound{
		callTool(ToolReadFile, "retry.md"),
		say("done"),
	}}
	req := askRequest(kb, model)
	req.Options.FSDeny = []string{"retry.md"}
	var events []ToolEvent
	hooks := Hooks{OnTool: func(ev ToolEvent) { events = append(events, ev) }}

	mustAsk(t, e, req, hooks)

	if len(events) != 2 {
		t.Fatalf("OnTool reported %+v, want a start and a denied event", events)
	}
	start, denied := events[0], events[1]
	if start.Name != ToolReadFile || start.Phase != ToolStart || start.Input != "retry.md" || start.Err != nil {
		t.Errorf("first event is %+v, want the start of read_file for %q", start, "retry.md")
	}
	if denied.Name != ToolReadFile || denied.Phase != ToolDenied || denied.Input != "retry.md" {
		t.Fatalf("second event is %+v, want a denied read_file for %q", denied, "retry.md")
	}
	if denied.Err == nil || !strings.Contains(denied.Err.Error(), "denied") {
		t.Errorf("the denied event carries %v, want an error that says denied", denied.Err)
	}

	call := model.call(t, 1)
	found := false
	for _, m := range call.msgs {
		if m.Role != messages.RoleTool {
			continue
		}
		found = true
		if !strings.Contains(m.Content, "Error:") || !strings.Contains(m.Content, "denied") {
			t.Errorf("the tool message is %q, want an error result that says denied", m.Content)
		}
		if strings.Contains(m.Content, "200 milliseconds") {
			t.Errorf("the tool message leaked the denied file: %q", m.Content)
		}
	}
	if !found {
		t.Fatalf("the model round after the tool call has no tool message: %+v", call.msgs)
	}
}
