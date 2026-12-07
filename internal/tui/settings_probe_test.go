package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

func settingsModelWithRemote(t *testing.T, capture *[]string) (*model, Options) {
	t.Helper()
	opts, _ := settingsOpts()
	opts.TestRemote = func(kind string) (string, error) {
		*capture = append(*capture, kind)
		return kind + ": ok", nil
	}
	m := settingsModel(t, opts)
	m.draft.Embedder = config.ProviderRemote
	m.draft.RerankBaseURL = "http://127.0.0.1:1"
	return m, opts
}

func TestSettingsTKeyProbesEveryConfiguredRemoteComponent(t *testing.T) {
	var kinds []string
	m, _ := settingsModelWithRemote(t, &kinds)

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd == nil {
		t.Fatal("t key returned no async probe command")
	}
	mm := got.(*model)
	if mm.status != "testing remote models..." {
		t.Fatalf("status = %q, want a testing status", mm.status)
	}
	msg, ok := cmd().(settingsTestedMsg)
	if !ok {
		t.Fatal("t cmd did not yield settingsTestedMsg")
	}
	if msg.err != nil {
		t.Fatalf("probe: %v", msg.err)
	}
	if !strings.Contains(msg.status, "embed: ok") || !strings.Contains(msg.status, "rerank: ok") {
		t.Fatalf("probe status = %q, want both components", msg.status)
	}
	if strings.Join(kinds, ",") != "embed,rerank" {
		t.Fatalf("probe kinds = %v, want [embed rerank]", kinds)
	}
	final, _ := mm.Update(msg)
	if final.(*model).status != msg.status {
		t.Fatal("probe result was not shown in the settings footer")
	}
}

func TestSettingsTKeyWithoutRemoteShowsHint(t *testing.T) {
	var kinds []string
	m, _ := settingsModelWithRemote(t, &kinds)
	m.draft.Embedder = config.ProviderLocal
	m.draft.RerankBaseURL = ""

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd != nil {
		t.Fatal("t key started a probe with no remote endpoint")
	}
	if len(kinds) != 0 {
		t.Fatalf("probe called for %v with no remote endpoint", kinds)
	}
	if got.(*model).status != "no remote endpoint configured" {
		t.Fatalf("status = %q, want a no-endpoint hint", got.(*model).status)
	}
}

func TestSettingsNarrowTKeyAlsoProbes(t *testing.T) {
	var kinds []string
	m, _ := settingsModelWithRemote(t, &kinds)
	m.narrow = true

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd == nil {
		t.Fatal("t key returned no probe command in narrow mode")
	}
	if _, ok := cmd().(settingsTestedMsg); !ok {
		t.Fatal("narrow t cmd did not yield settingsTestedMsg")
	}
	if len(kinds) != 2 {
		t.Fatalf("probe kinds = %v, want both components", kinds)
	}
}

func TestSettingsProbeErrorShownAsStatus(t *testing.T) {
	opts, _ := settingsOpts()
	opts.TestRemote = func(string) (string, error) {
		return "", errors.New("endpoint refused the request")
	}
	m := settingsModel(t, opts)
	m.draft.Embedder = config.ProviderRemote

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd == nil {
		t.Fatal("t key returned no probe command")
	}
	msg := cmd().(settingsTestedMsg)
	final, _ := got.(*model).Update(msg)
	mm := final.(*model)
	if mm.statusErr == nil || !strings.Contains(mm.statusErr.Error(), "endpoint refused") {
		t.Fatalf("statusErr = %v, want the probe error", mm.statusErr)
	}
}

func TestSettingsHelpLineMentionsTestKey(t *testing.T) {
	if !strings.Contains(settingsHelpLine, "t test remote") {
		t.Fatalf("help line = %q, want the t key", settingsHelpLine)
	}
}

// When one kind succeeds and the next fails, the footer must keep the
// successful result so the user knows which endpoint is actually broken.
func TestSettingsProbeErrorKeepsPartialStatus(t *testing.T) {
	opts, _ := settingsOpts()
	opts.TestRemote = func(kind string) (string, error) {
		if kind == "embed" {
			return "embed: ok", nil
		}
		return "", errors.New("endpoint refused the request")
	}
	m := settingsModel(t, opts)
	m.draft.Embedder = config.ProviderRemote
	m.draft.RerankBaseURL = "http://127.0.0.1:1"

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd == nil {
		t.Fatal("t key returned no probe command")
	}
	msg := cmd().(settingsTestedMsg)
	final, _ := got.(*model).Update(msg)
	mm := final.(*model)
	if mm.statusErr == nil {
		t.Fatal("a failing probe produced no status error")
	}
	text := mm.statusErr.Error()
	for _, want := range []string{"embed: ok", "remote test failed", "endpoint refused"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status error = %q, want %q", text, want)
		}
	}
	if mm.status != "" {
		t.Fatalf("status = %q, want an empty status on failure", mm.status)
	}
}

// The probing status and the no-endpoint hint are user-facing strings and
// must follow the selected language like the rest of the settings screen.
func TestSettingsProbeStatusIsLocalized(t *testing.T) {
	var kinds []string
	m, _ := settingsModelWithRemote(t, &kinds)
	m.lang = i18n.LangZh

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd == nil {
		t.Fatal("t key returned no probe command")
	}
	if got.(*model).status != "正在测试远程模型…" {
		t.Fatalf("status = %q, want the localized testing status", got.(*model).status)
	}
}

func TestSettingsNoEndpointHintIsLocalized(t *testing.T) {
	var kinds []string
	m, _ := settingsModelWithRemote(t, &kinds)
	m.draft.Embedder = config.ProviderLocal
	m.draft.RerankBaseURL = ""
	m.lang = i18n.LangZh

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	if cmd != nil {
		t.Fatal("t key started a probe with no remote endpoint")
	}
	if got.(*model).status != "未配置远程端点" {
		t.Fatalf("status = %q, want the localized no-endpoint hint", got.(*model).status)
	}
}

// A probe failure gets a localized summary in front of the engine error.
func TestSettingsProbeFailureHasLocalizedSummary(t *testing.T) {
	opts, _ := settingsOpts()
	opts.TestRemote = func(string) (string, error) {
		return "", errors.New("endpoint refused the request")
	}
	m := settingsModel(t, opts)
	m.draft.Embedder = config.ProviderRemote
	m.lang = i18n.LangZh

	got, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("t")})
	msg := cmd().(settingsTestedMsg)
	final, _ := got.(*model).Update(msg)
	mm := final.(*model)
	if mm.statusErr == nil || !strings.Contains(mm.statusErr.Error(), "远程测试失败") {
		t.Fatalf("status error = %v, want a localized failure summary", mm.statusErr)
	}
}
