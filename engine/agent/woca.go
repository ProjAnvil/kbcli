package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	graphtypes "github.com/projanvil/langchain-golang/langgraph/types"
	woca "github.com/projanvil/woca/engine"
	wtools "github.com/projanvil/woca/engine/tools"
)

// wocaBackend is the generation agent of one answer. It is built once per
// answer, like the langchain agent it replaces. The host owns the model, the
// tools and the complete message slice; woca supplies the graph, the stream
// events and the tool lifecycle.
type wocaBackend struct {
	model  language.ChatModel
	tools  []coretools.Tool
	rounds int
}

func newWocaBackend(opts AnswerOptions, tools []coretools.Tool) *wocaBackend {
	return &wocaBackend{model: opts.Model, tools: tools, rounds: opts.MaxIterations}
}

// answer runs one turn. msgs[0] is the host's system message and the last
// message is the turn prompt; RunWithMessages seeds the rest as history.
func (w *wocaBackend) answer(ctx context.Context, msgs []messages.Message, hooks StreamHooks, deliver func()) (string, error) {
	if len(msgs) < 2 || msgs[0].Role != messages.RoleSystem {
		return "", errors.New("agent: woca answer requires a system message first")
	}
	seed := msgs[:len(msgs)-1]
	prompt := msgs[len(msgs)-1].Content

	decls := make([]woca.ToolDecl, 0, len(w.tools))
	for _, t := range w.tools {
		decls = append(decls, woca.HostTool(t, wtools.CatRead))
	}
	opts := []woca.Option{
		woca.WithChatModel(w.model),
		woca.WithoutBuiltinTools(),
		woca.WithTools(decls...),
		woca.WithoutMemory(),
		woca.WithoutHostImports(),
		woca.WithStreamDeltas(),
		woca.WithoutAutoCompact(),
		woca.WithMaxToolRounds(w.rounds),
		woca.WithWorkdir(os.TempDir()),
	}
	s, err := woca.RunWithMessages(ctx, seed, opts...)
	if err != nil {
		return "", fmt.Errorf("agent: woca session: %w", err)
	}
	defer s.Close()
	evs, err := s.Ask(ctx, prompt)
	if err != nil {
		return "", err
	}

	var streamed strings.Builder
	var final string
	delivered := false
	var runErr error
	for ev := range evs {
		switch ev.Type {
		case woca.EventModelDelta:
			if ev.Delta == nil || ev.Delta.BlockType != woca.BlockText || ev.Delta.Text == "" {
				continue
			}
			streamed.WriteString(ev.Delta.Text)
			if hooks.OnDelta != nil {
				hooks.OnDelta(ev.Delta.Text)
				delivered = true
			}
		case woca.EventToolStart:
			// A tool round makes the text already delivered a preamble.
			if delivered && hooks.OnReset != nil {
				hooks.OnReset()
			}
			streamed.Reset()
			delivered = false
			if deliver != nil {
				deliver()
			}
		case woca.EventToolEnd:
			if deliver != nil {
				deliver()
			}
		case woca.EventAssistant:
			if deliver != nil {
				deliver()
			}
		case woca.EventResult:
			if ev.Result == nil {
				continue
			}
			final = ev.Result.Text
			if ev.Result.IsError {
				if ev.Result.Subtype == "max_rounds_reached" {
					runErr = &graphtypes.GraphRecursionError{Limit: w.rounds}
				} else {
					runErr = errors.New(ev.Result.ErrorText)
				}
			}
		}
	}
	if runErr != nil {
		return "", runErr
	}
	if strings.TrimSpace(final) == "" {
		final = streamed.String()
	}
	if strings.TrimSpace(final) == "" {
		return "", errors.New("agent: empty answer stream")
	}
	return final, nil
}
