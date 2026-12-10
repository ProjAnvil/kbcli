package engine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
)

func multiAsk(kbs []KB, model *askModel) AskRequest {
	return AskRequest{
		KBs: kbs, Question: "retry policy", Model: model, Policy: PolicyLenient,
		Options: QueryOptions{Agent: AgentReact, IntentMode: IntentOff},
	}
}

func TestAskSeveralKnowledgeBasesReturnsOneEvidenceList(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	model := &askModel{rounds: []askRound{say("Both say retry.")}}
	out := mustAsk(t, e, multiAsk([]KB{docs, code}, model), Hooks{})
	if out.Status != StatusAnswered {
		t.Fatalf("Ask over two knowledge bases returned %s: %s", out.Status, out.Answer)
	}
	seen := map[string]bool{}
	for i, h := range out.Hits {
		if h.Rank != i+1 {
			t.Errorf("hit %d has rank %d, want %d", i, h.Rank, i+1)
		}
		seen[h.KB] = true
	}
	if !seen["docs"] || !seen["code"] {
		t.Fatalf("the one evidence list named %v, want both knowledge bases", seen)
	}
}

func TestAskEvidenceLinesAreKBPrefixed(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	model := &askModel{rounds: []askRound{say("ok")}}
	mustAsk(t, e, multiAsk([]KB{docs, code}, model), Hooks{})
	if got := model.call(t, 0).msgs[1].Content; !strings.Contains(got, "[1] code/README.md") || !strings.Contains(got, "[2] docs/README.md") {
		t.Errorf("the multi-KB prompt is %q, want KB-prefixed evidence lines", got)
	}

	one := &askModel{rounds: []askRound{say("ok")}}
	mustAsk(t, e, multiAsk([]KB{docs}, one), Hooks{})
	if got := one.call(t, 0).msgs[1].Content; !strings.Contains(got, "[1] README.md") || strings.Contains(got, "docs/README.md") {
		t.Errorf("the single-KB prompt is %q, want bare source names", got)
	}
}

func TestAskMixedEmbedders(t *testing.T) {
	stubNeuralLoader(t)
	builder := mustOpen(t, Options{})
	local := multiIndex(t, builder, "local", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy waits 200 milliseconds.\n",
	}), IndexOptions{Embedder: embed.ProviderLocal, SourceTag: "v1"})
	neural := multiIndex(t, builder, "neural", docsDir(t, t.TempDir(), map[string]string{
		"README.md": "# Retry\n\nThe retry policy backs off exponentially.\n",
	}), IndexOptions{Profile: ProfileCustom, Embedder: embed.ProviderRembed, EmbedModel: "org/domain", SourceTag: "v1"})
	e := mustOpen(t, Options{})
	out := mustAsk(t, e, multiAsk([]KB{local, neural}, &askModel{rounds: []askRound{say("ok")}}), Hooks{})
	seen := map[string]bool{}
	for _, h := range out.Hits {
		seen[h.KB] = true
	}
	if !seen["local"] || !seen["neural"] {
		t.Fatalf("the ask evidence named %v, want both recorded embedders searched", seen)
	}
}

func TestAskRejectsOverlapAndDuplicateIDs(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	parent := t.TempDir()
	child := docsDir(t, filepath.Join(parent, "child"), map[string]string{"a.md": oneSection})
	_, err := e.Ask(context.Background(), multiAsk([]KB{{ID: "parent", Root: parent}, {ID: "child", Root: child}}, &askModel{}), Hooks{})
	assertError(t, err, CodeKBOverlap, "child")

	first, second := docsDir(t, t.TempDir(), map[string]string{"a.md": oneSection}), docsDir(t, t.TempDir(), map[string]string{"b.md": oneSection})
	_, err = e.Ask(context.Background(), multiAsk([]KB{{ID: "same", Root: first}, {ID: "same", Root: second}}, &askModel{}), Hooks{})
	assertError(t, err, CodeKBDuplicateID, "same")
}

func TestOutcomeKBsAreInRequestOrder(t *testing.T) {
	stubLoader(t, nil)
	e := mustOpen(t, Options{})
	docs, code := readmeKBs(t, e)
	out := mustAsk(t, e, multiAsk([]KB{code, docs}, &askModel{rounds: []askRound{say("ok")}}), Hooks{})
	if len(out.KBs) != 2 || out.KBs[0].KB != "code" || out.KBs[1].KB != "docs" {
		t.Fatalf("Outcome.KBs = %+v, want code then docs in request order", out.KBs)
	}
}
