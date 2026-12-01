package enginetest

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/ProjAnvil/kbcli/engine"
)

// Fixture writes one short English document and one longer Chinese document
// to dir. The Chinese document spans more chunks, so the corpus language the
// engine infers is zh and an English question takes the translation stage.
func Fixture(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	english := "# Retry policy\n\nThe retry policy waits two hundred milliseconds between attempts.\n"
	if err := os.WriteFile(filepath.Join(dir, "retry.md"), []byte(english), 0o644); err != nil {
		return err
	}
	// At 18 runes a line, 500 lines span several default 4000-rune chunks.
	chinese := strings.Repeat("重试策略在两次尝试之间等待二百毫秒。\n", 500)
	return os.WriteFile(filepath.Join(dir, "重试策略.md"), []byte(chinese), 0o644)
}

// History is a two-turn history that triggers the condense gate: the second
// turn leaves an entity to anchor when the question uses a pronoun.
func History() []engine.Turn {
	return []engine.Turn{
		{Role: "user", Content: "What is the retry policy for the payments service?"},
		{Role: "assistant", Content: "The retry policy waits two hundred milliseconds between attempts."},
	}
}
