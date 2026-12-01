package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadmeDescribesModelManagement(t *testing.T) {
	cases := []struct {
		name      string
		wanted    []string
		forbidden []string
	}{
		{
			name: "README.md",
			wanted: []string{
				"kbcli model download",
				"kbcli status",
				"~/.kbcli/model/",
				"installed",
				"missing",
				"downloading",
				"incomplete",
				"--json",
				"never downloads a model because a question was asked",
				"Apache-2.0",
				"GOOS=windows GOARCH=amd64",
				"GOOS=darwin  GOARCH=arm64",
				"GOOS=linux   GOARCH=amd64",
			},
			forbidden: []string{
				"downloads the multilingual embedding model once",
				"first use may download weights",
				"REMBED_CACHE",
			},
		},
		{
			name: "README.zh-CN.md",
			wanted: []string{
				"kbcli model download",
				"kbcli status",
				"~/.kbcli/model/",
				"installed",
				"missing",
				"downloading",
				"incomplete",
				"--json",
				"不会因为提问而下载模型",
				"Apache-2.0",
				"GOOS=windows GOARCH=amd64",
				"GOOS=darwin  GOARCH=arm64",
				"GOOS=linux   GOARCH=amd64",
			},
			forbidden: []string{
				"首次使用时下载权重",
				"REMBED_CACHE",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", tc.name))
			if err != nil {
				t.Fatalf("read %s: %v", tc.name, err)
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
}
