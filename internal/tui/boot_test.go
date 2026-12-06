package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

func TestProgressLineShowsByteProgress(t *testing.T) {
	opts := baseOpts()
	opts.Config = &config.Config{Language: "en"}
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return nil }
	m := testModel(t, opts)
	m.submitWithInput("retry policy")
	if !m.booting {
		t.Fatal("a question did not open the boot modal")
	}

	m.bootProgress = ModelProgress{
		Phase: "downloading", File: "model.safetensors",
		Downloaded: 50 << 20, Total: 100 << 20, FilesDone: 3, FilesTotal: 5,
	}
	view := m.View()
	for _, want := range []string{
		"EVIDENCE", "downloading", "3/5 files", "50.0/100.0 MB",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("boot view missing %q: %q", want, view)
		}
	}
	bar := bootBar(m.bootProgress)
	if strings.Count(bar, "=") != bootBarWidth/2 {
		t.Fatalf("bar filled = %d, want %d: %q", strings.Count(bar, "="), bootBarWidth/2, bar)
	}
	if got := bootPercent(m.bootProgress); got != 50 {
		t.Fatalf("bootPercent = %d, want 50", got)
	}
}

func TestProgressBlocksQuestionsButAllowsSettings(t *testing.T) {
	opts := baseOpts()
	opts.Config = &config.Config{Language: "en"}
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return nil }
	m := testModel(t, opts)
	m.applySize(120, 40)
	m.submitWithInput("retry policy")

	if cmd := m.submitWithInput("another question"); cmd != nil {
		t.Fatal("question submitted while a model download runs")
	}
	if m.booting {
		if cmd := m.submitWithInput("settings"); cmd == nil {
			t.Fatal("settings command blocked during a model download")
		}
	}
	if m.screen != screenSettings {
		t.Fatalf("screen = %v, want settings", m.screen)
	}
	next, c := m.Update(bootDoneMsg{})
	if next.(*model).booting {
		t.Fatal("bootDoneMsg did not clear progress")
	}
	if c == nil {
		t.Fatal("successful boot must refocus the chat input")
	}
}

func TestBootFailureDropsQuestionAndShowsError(t *testing.T) {
	opts := baseOpts()
	opts.Config = &config.Config{Language: "en"}
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return errors.New("offline") }
	m := testModel(t, opts)
	m.applySize(120, 40)
	m.submitWithInput("retry policy")

	next, _ := m.Update(bootDoneMsg{err: errors.New("offline")})
	m = next.(*model)
	if m.booting {
		t.Fatal("a failed download must clear the progress state")
	}
	view := m.View()
	if !strings.Contains(view, "model setup failed: offline") {
		t.Fatalf("boot failure view missing error: %q", view)
	}
	if !chatHas(m, "model setup failed: offline") {
		t.Fatal("the failure was not recorded in chat")
	}
}

func TestBootPhaseLabelsAreBilingual(t *testing.T) {
	if got := bootPhaseLabel(i18n.LangEn, "downloading"); got != "downloading" {
		t.Fatalf("en label = %q", got)
	}
	if got := bootPhaseLabel(i18n.LangZh, "downloading"); got != "下载中" {
		t.Fatalf("zh label = %q", got)
	}
	if got := bootPhaseLabel(i18n.LangEn, "unknown"); got != "unknown" {
		t.Fatalf("fallback = %q", got)
	}
}
