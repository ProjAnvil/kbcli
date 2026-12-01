package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/i18n"
)

// The digests below pin systemPrompt(lang, "") as it reads today.
const (
	// systemPromptEnSHA256 is the SHA-256 of the English system prompt. Its
	// first line is:
	//
	//	You are kbcli, a read-only research assistant for a local knowledge base rooted at the current workspace. Answer questions from workspace evidence. Do not edit files or run state-changing commands.
	systemPromptEnSHA256 = "12ee0a737ceea72f90ee6b45a7842ccb513c6ed10872c3045cd955d8cf7ad598"

	// systemPromptZhSHA256 is the SHA-256 of the Simplified Chinese system
	// prompt. Its first line says kbcli is a read-only research assistant for
	// the local knowledge base and must answer from workspace evidence only.
	// The prompt catalog holds the pinned text itself.
	systemPromptZhSHA256 = "e61fb4de4b6a6784e78b1f1b6b91e8b8b30aa8d428de6142de5050d47c404d74"
)

// TestSystemPromptIsStable is a characterization anchor. It pins the text of
// the agent's system prompt in both languages, so later work on the engine API
// can prove the prompt the model receives did not move: not a word, not a
// punctuation mark, not a line break.
//
// The digest covers the whole prompt with an empty directive, which is the
// stable prefix every turn sends. The answer-language directive that
// systemPrompt appends per turn is deliberately outside it. Any edit to the
// text changes the digest; when a change is intended, recompute the constant
// and say so in the commit that does it.
func TestSystemPromptIsStable(t *testing.T) {
	cases := []struct {
		name string
		lang i18n.Lang
		want string
	}{
		{name: "English", lang: i18n.LangEn, want: systemPromptEnSHA256},
		{name: "Simplified Chinese", lang: i18n.LangZh, want: systemPromptZhSHA256},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prompt := systemPrompt(c.lang, "")
			sum := sha256.Sum256([]byte(prompt))
			got := hex.EncodeToString(sum[:])
			if got != c.want {
				t.Fatalf("the %s system prompt changed: sha256 = %s, want %s (%d bytes).\n"+
					"If the change is intended, recompute the constant and say so in the commit.",
					c.name, got, c.want, len(prompt))
			}
		})
	}
}
