package enginetest

import (
	"context"
	"strings"
	"testing"

	"github.com/projanvil/langchain-golang/core/messages"
)

// stagePrompts are the system prompts kbcli sends for each fault stage. The
// strings are copied from the sources named by faults.go, so this test fails
// when a prompt changes and the injector's matcher no longer names it.
var stagePrompts = []struct {
	stage  string
	prompt string
}{
	{FaultIntent, "Classify the user message by intent. Output only a JSON object."},                    // engine/i18n/strings_en.go, intent.task
	{FaultCondense, "Judge whether the current question can stand alone for knowledge-base retrieval."}, // engine/i18n/strings_en.go, condense.system_en
	{FaultTranslation, "Translate the retrieval query into English."},                                   // engine/retrieval/translation.go
	{FaultTransform, "Write a short passage that would answer the question."},                           // engine/retrieval/transform.go (hyde)
	{FaultRerank, "Rank the numbered passages by relevance to the question."},                           // engine/retrieval/rerank.go
	{FaultGeneration, "You are kbcli, a read-only research assistant for a local knowledge base."},      // engine/agent/prompt.go, personaEn
}

func invokePrompt(t *testing.T, m *Model, prompt string) (string, error) {
	t.Helper()
	out, err := m.Invoke(context.Background(), []messages.Message{messages.System(prompt), messages.Human("question")})
	return out.Content, err
}

func streamPrompt(t *testing.T, m *Model, prompt string) (string, error) {
	t.Helper()
	stream, err := m.Stream(context.Background(), []messages.Message{messages.System(prompt), messages.Human("question")})
	if err != nil {
		return "", err
	}
	defer stream.Close()
	var got string
	for {
		chunk, ok, err := stream.Next(context.Background())
		if err != nil {
			return got, err
		}
		if !ok {
			return got, nil
		}
		got += chunk.Content
	}
}

// TestFailingMatchesItsOwnStageOnly pins that each injector fails the prompt
// of its own stage and answers every other stage with "ok", so a host can
// isolate one stage under PolicyStrict without a second failure in the way.
func TestFailingMatchesItsOwnStageOnly(t *testing.T) {
	for _, own := range stagePrompts {
		t.Run(own.stage, func(t *testing.T) {
			m := Failing(own.stage)
			wantErr := "enginetest: injected " + own.stage + " fault"

			got, err := invokePrompt(t, m, own.prompt)
			if err == nil {
				t.Fatalf("Invoke with the %s prompt succeeded with %q, want the injected fault", own.stage, got)
			}
			if !strings.Contains(err.Error(), wantErr) {
				t.Errorf("Invoke with the %s prompt failed with %v, want it to contain %q", own.stage, err, wantErr)
			}

			for _, other := range stagePrompts {
				if other.stage == own.stage {
					continue
				}
				got, err := invokePrompt(t, m, other.prompt)
				if err != nil {
					t.Errorf("Invoke with the %s prompt failed with %v, want the reply ok", other.stage, err)
				} else if got != "ok" {
					t.Errorf("Invoke with the %s prompt answered %q, want ok", other.stage, got)
				}
			}
		})
	}

	t.Run(FaultGenStream, func(t *testing.T) {
		m := Failing(FaultGenStream)
		if _, err := streamPrompt(t, m, stagePrompts[len(stagePrompts)-1].prompt); err == nil {
			t.Error("Stream with the agent prompt succeeded, want the injected generation_stream fault")
		} else if !strings.Contains(err.Error(), "enginetest: injected "+FaultGenStream+" fault") {
			t.Errorf("Stream failed with %v, want the injected generation_stream fault", err)
		}
		for _, other := range stagePrompts[:len(stagePrompts)-1] {
			got, err := streamPrompt(t, m, other.prompt)
			if err != nil {
				t.Errorf("Stream with the %s prompt failed with %v, want ok", other.stage, err)
			} else if got != "ok" {
				t.Errorf("Stream with the %s prompt delivered %q, want ok", other.stage, got)
			}
		}
	})
}

// TestFailingNamesItsStage pins the wording of the injected error: a host
// reads the stage out of the message when an engine call fails.
func TestFailingNamesItsStage(t *testing.T) {
	m := Failing(FaultIntent)
	_, err := invokePrompt(t, m, stagePrompts[0].prompt)
	if err == nil || !strings.Contains(err.Error(), "enginetest: injected intent fault") {
		t.Fatalf("the injected error is %v, want the intent fault", err)
	}
}
