package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ProjAnvil/kbcli/internal/config"
)

func demandOpts() Options {
	opts := baseOpts()
	opts.Config = &config.Config{Language: "en"}
	return opts
}

func TestEnsureModelDoesNotOpenBootOnStartup(t *testing.T) {
	opts := demandOpts()
	opts.EnsureModel = func(func(ModelProgress)) error { return nil }
	m := testModel(t, opts)
	if m.booting {
		t.Fatal("startup must not open the boot modal")
	}
}

func TestQuestionTriggersModelDownloadThenReplays(t *testing.T) {
	opts := demandOpts()
	called := 0
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { called++; return nil }
	m := testModel(t, opts)
	m.applySize(120, 40)

	// Submitting a question with a missing model opens the modal instead of
	// starting an answer. The question is held for replay.
	cmd := m.submitWithInput("retry policy")
	if cmd == nil {
		t.Fatal("submit returned no command")
	}
	if !m.booting {
		t.Fatal("submit did not open the boot modal")
	}
	if m.pendingQuestion != "retry policy" {
		t.Fatalf("pendingQuestion = %q, want the question", m.pendingQuestion)
	}
	if len(m.chatLines) != 1 {
		t.Fatalf("chat lines = %d, want only the welcome line before download", len(m.chatLines))
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 3 {
		t.Fatalf("boot batch = %T len=%d", cmd(), len(batch))
	}
	batch[len(batch)-1]()
	if called != 1 {
		t.Fatalf("EnsureModel called %d times, want 1", called)
	}

	next, _ := m.Update(bootDoneMsg{})
	done := next.(*model)
	if done.booting {
		t.Fatal("boot modal stayed open after success")
	}
	if done.pendingQuestion != "" {
		t.Fatal("the question was not consumed by the replay")
	}
	if len(done.chatLines) < 2 {
		t.Fatal("the replayed question was not echoed to chat")
	}
	if !strings.Contains(done.chatLines[1].text, "retry policy") {
		t.Fatalf("replayed line = %q", done.chatLines[1].text)
	}
	if !done.busy {
		t.Fatal("the replay did not start an answer")
	}
}

func TestNoDownloadWhenModelIsPresent(t *testing.T) {
	opts := demandOpts()
	opts.NeedsModel = func() bool { return false }
	called := 0
	opts.EnsureModel = func(func(ModelProgress)) error { called++; return nil }
	m := testModel(t, opts)
	m.applySize(120, 40)

	m.submitWithInput("retry policy")
	if m.booting {
		t.Fatal("boot modal opened although the model is present")
	}
	if called != 0 {
		t.Fatalf("EnsureModel called %d times, want 0", called)
	}
	if m.pendingQuestion != "" {
		t.Fatalf("pendingQuestion = %q, want empty", m.pendingQuestion)
	}
	if !m.busy {
		t.Fatal("the question did not start an answer")
	}
}

func TestDownloadFailureReportsErrorAndDropsQuestion(t *testing.T) {
	opts := demandOpts()
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return errors.New("offline") }
	m := testModel(t, opts)
	m.applySize(120, 40)

	m.submitWithInput("retry policy")
	next, _ := m.Update(bootDoneMsg{err: errors.New("offline")})
	done := next.(*model)
	if done.booting {
		t.Fatal("failed download must clear the progress state")
	}
	if done.pendingQuestion != "" {
		t.Fatal("a failed download must not replay the question")
	}
	if done.bootErr == nil {
		t.Fatal("failed download did not record an error")
	}
	view := done.View()
	if !strings.Contains(view, "offline") {
		t.Fatalf("error not shown in view: %q", view)
	}
}

func TestDownloadFailureCanOpenSettings(t *testing.T) {
	opts := demandOpts()
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return nil }
	m := testModel(t, opts)
	m.applySize(120, 40)

	m.submitWithInput("retry policy")
	next, _ := m.Update(bootDoneMsg{err: errors.New("offline")})
	failed := next.(*model)
	next, _ = failed.Update(tea.KeyMsg{Type: tea.KeyEsc})
	after := next.(*model)

	if after.booting {
		t.Fatal("esc did not close the failed boot modal")
	}
	if after.screen != screenSettings {
		t.Fatalf("screen = %v, want settings", after.screen)
	}
	if after.bootErr != nil {
		t.Fatal("the handled failure stayed in the boot state")
	}
	if !chatHas(after, "offline") {
		t.Fatal("the failure was not recorded in chat")
	}
}

func TestSettingsSaveTriggersDownload(t *testing.T) {
	opts := demandOpts()
	opts.NeedsModel = func() bool { return true }
	called := 0
	opts.EnsureModel = func(func(ModelProgress)) error { called++; return nil }
	opts.SaveSettings = func(*config.Config, string, map[string]bool) (ApplyResult, error) {
		return ApplyResult{Message: "settings saved"}, nil
	}
	m := testModel(t, opts)
	m.applySize(120, 40)
	m.screen = screenSettings
	m.draft = &config.Config{Language: "en"}
	m.info.Mode = "global"

	keyCmd := m.saveSettings()
	saved, ok := keyCmd().(settingsSavedMsg)
	if !ok {
		t.Fatalf("save command = %T", keyCmd())
	}
	next, cmd := m.Update(saved)
	after := next.(*model)
	if !after.booting {
		t.Fatal("settings save did not start the model download")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("post-save command = %T", cmd())
	}
	for _, c := range batch {
		if nested, ok := c().(tea.BatchMsg); ok {
			if len(nested) > 0 {
				nested[len(nested)-1]()
			}
		}
	}
	if called != 1 {
		t.Fatalf("EnsureModel called %d times, want 1", called)
	}
}

func TestSettingsShowsDownloadSizeHint(t *testing.T) {
	opts := demandOpts()
	opts.ModelDownloadBytes = func(_ *config.Config, field string) (int64, bool) {
		if field == "rerank_model" {
			return 91805626, true
		}
		return 0, false
	}
	m := testModel(t, opts)
	m.applySize(120, 40)
	m.screen = screenSettings
	m.Update(settingsLoadedMsg{draft: &config.Config{Language: "en"}, info: SettingsInfo{Mode: "global"}})
	m.pane = paneDetail
	for i, f := range config.Fields() {
		if f.Key == "rerank_model" {
			m.cursor = i
			break
		}
	}
	if !strings.Contains(m.View(), "downloads about 88 MB") {
		t.Fatalf("download size hint missing: %q", m.View())
	}
}

func TestSettingsCommandBypassesModelGate(t *testing.T) {
	opts := demandOpts()
	opts.NeedsModel = func() bool { return true }
	opts.EnsureModel = func(func(ModelProgress)) error { return nil }
	m := testModel(t, opts)
	m.applySize(120, 40)

	m.submitWithInput("settings")
	if m.booting {
		t.Fatal("settings command opened the boot modal")
	}
	if m.screen != screenSettings {
		t.Fatal("settings command did not open settings")
	}
}
