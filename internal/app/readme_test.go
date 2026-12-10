package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadmePositionsTheEngine pins spec §11 and §17 answer 1: both READMEs
// present kbcli as one public engine with the TUI and the CLI as hosts, and
// the release notes carry the 0.5.0 entry.
func TestReadmePositionsTheEngine(t *testing.T) {
	cases := []struct {
		name      string
		wanted    []string
		forbidden []string
	}{
		{
			name: "README.md",
			wanted: []string{
				"One engine, a TUI and a CLI on top of it.",
				"github.com/ProjAnvil/kbcli/engine",
				"See `go.mod` for other external dependencies.",
				"github.com/projanvil/langchain-golang v0.16.2",
				"github.com/projanvil/woca/engine v0.2.3",
			},
			forbidden: []string{"The TUI is the whole product.", "v0.14.3", "v0.15.0"},
		},
		{
			name: "README.zh-CN.md",
			wanted: []string{
				"一个引擎，上面是 TUI 和 CLI。",
				"github.com/ProjAnvil/kbcli/engine",
				"其他外部依赖见 `go.mod`。",
				"github.com/projanvil/langchain-golang v0.16.2",
				"github.com/projanvil/woca/engine v0.2.3",
			},
			forbidden: []string{"TUI 就是整个产品。", "v0.14.3", "v0.15.0"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", tc.name))
			if err != nil {
				t.Fatal(err)
			}
			readme := string(data)
			for _, want := range tc.wanted {
				if !strings.Contains(readme, want) {
					t.Errorf("%s does not mention %q", tc.name, want)
				}
			}
			for _, stale := range tc.forbidden {
				if strings.Contains(readme, stale) {
					t.Errorf("%s still contains stale wording %q", tc.name, stale)
				}
			}
		})
	}

	data, err := os.ReadFile(filepath.Join("..", "..", "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	changelog := string(data)
	v050 := strings.Index(changelog, "## [0.5.0]")
	v041 := strings.Index(changelog, "## [0.4.1]")
	if v050 < 0 {
		t.Fatal("CHANGELOG.md has no [0.5.0] section")
	}
	if v041 < 0 || v050 > v041 {
		t.Errorf("[0.5.0] must be above [0.4.1]: positions %d and %d", v050, v041)
	}
	for _, section := range []string{"### Added", "### Changed", "### Fixed"} {
		if !strings.Contains(changelog[v050:v041], section) {
			t.Errorf("the [0.5.0] section has no %s heading", section)
		}
	}
}
