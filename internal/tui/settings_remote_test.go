package tui

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

// remoteSettingsModel loads a settings draft through the real load path, so
// the tests exercise onSettingsLoaded and Update rather than poking fields.
// The remote transport fields are filled because config.Validate requires
// them; mutate decides which combination the draft starts with.
func remoteSettingsModel(t *testing.T, mutate func(*config.Config)) (*model, *settingsCapture) {
	t.Helper()
	opts, capture := settingsOpts()
	baseLoad := opts.LoadSettings
	opts.LoadSettings = func() (*config.Config, SettingsInfo, error) {
		draft, info, err := baseLoad()
		if draft != nil {
			draft.EmbedModel = "qwen3-embedding:0.6b"
			draft.EmbedBaseURL = "http://127.0.0.1:11434"
			draft.EmbedAPIKey = "ollama"
			draft.EmbedDim = 1024
			mutate(draft)
		}
		return draft, info, err
	}
	return settingsModel(t, opts), capture
}

func proDraft(d *config.Config) {
	d.Profile = config.ProfilePro
	d.Embedder = config.ProviderRembed
	d.RerankEnabled = true
	d.RerankType = config.RerankLocalMaxSim
}

func remoteDraft(d *config.Config) {
	d.Embedder = config.ProviderRemote
}

func hasPolicyNote(notes []config.PolicyNote, field, next string) bool {
	for _, n := range notes {
		if n.Field == field && n.New == next {
			return true
		}
	}
	return false
}

func fieldIndex(t *testing.T, m *model, key string) int {
	t.Helper()
	for i, f := range m.flat {
		if f.Key == key {
			return i
		}
	}
	t.Fatalf("field %q is not in flat rows", key)
	return -1
}

// Selecting remote must move a pro draft to custom, drop local_maxsim, and
// show that everywhere the profile is displayed. Config.Normalize would
// otherwise silently force the embedder back to rembed on save.
func TestSelectingRemoteEmbedderShowsCustomProfile(t *testing.T) {
	m, _ := remoteSettingsModel(t, proDraft)
	selectField(t, m, "embedder")
	got, _ := pressKey(m, "enter") // rembed -> remote
	m = got.(*model)

	if m.draft.Embedder != config.ProviderRemote {
		t.Fatalf("embedder = %q, want remote", m.draft.Embedder)
	}
	if m.draft.Profile != config.ProfileCustom {
		t.Fatalf("profile = %q, want custom", m.draft.Profile)
	}
	if m.draft.RerankType == config.RerankLocalMaxSim {
		t.Fatal("local_maxsim survived the switch to a remote embedder")
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("draft is not saveable: %v", err)
	}
	if !hasPolicyNote(m.draft.PolicyNotes, "profile", config.ProfileCustom) {
		t.Fatalf("no policy note for the forced profile: %+v", m.draft.PolicyNotes)
	}
	if !hasPolicyNote(m.draft.PolicyNotes, "rerank_type", config.RerankAikit) {
		t.Fatalf("no policy note for the forced rerank: %+v", m.draft.PolicyNotes)
	}
	if !m.overrideMark["profile"] || !m.overrideMark["rerank_type"] {
		t.Fatal("forced fields were not marked as workspace overrides")
	}
	if !strings.Contains(m.status, "forced") {
		t.Fatalf("status = %q, want a forced-change explanation", m.status)
	}

	m.height = 100
	view := m.View()
	if !strings.Contains(view, "Effective: custom") {
		t.Fatal("settings view did not show the custom profile")
	}
	if strings.Contains(view, "Effective: pro") {
		t.Fatal("settings view still shows pro next to a remote embedder")
	}
	if !strings.Contains(m.renderDetail(30), "custom") {
		t.Fatal("profile row did not show custom")
	}
}

// The chat header reads Options.Config. A remote embedder must never be
// labelled pro there, even before a save has refreshed the live config.
func TestProfileSummaryShowsCustomForRemote(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m.opts.Config = &config.Config{
		Profile:  config.ProfilePro,
		Embedder: config.ProviderRemote,
	}
	summary := m.profileSummary()
	if !strings.Contains(summary, "custom") || strings.Contains(summary, "profile pro") {
		t.Fatalf("profile summary = %q, want custom", summary)
	}

	m.opts.Config.Embedder = config.ProviderLocal
	if got := m.profileSummary(); !strings.Contains(got, "profile pro") {
		t.Fatalf("non-remote profile summary = %q, want pro preserved", got)
	}
}

// A loaded remote draft that still names pro / local_maxsim (hand-edited
// config, older workspace override) is normalized before it is rendered.
func TestLoadedRemoteDraftIsNormalized(t *testing.T) {
	m, _ := remoteSettingsModel(t, func(d *config.Config) {
		d.Profile = config.ProfilePro
		d.Embedder = config.ProviderRemote
		d.RerankEnabled = true
		d.RerankType = config.RerankLocalMaxSim
	})
	if m.draft.Profile != config.ProfileCustom {
		t.Fatalf("loaded profile = %q, want custom", m.draft.Profile)
	}
	if m.draft.RerankType != config.RerankAikit {
		t.Fatalf("loaded rerank = %q, want aikit", m.draft.RerankType)
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("loaded draft is not saveable: %v", err)
	}
	if m.dirty {
		t.Fatal("a display-only load normalization must not arm the exit guard")
	}
	m.height = 100
	view := m.View()
	if !strings.Contains(view, "Effective: custom") || strings.Contains(view, "Effective: pro") {
		t.Fatal("loaded draft did not display the custom profile")
	}
	if !m.overrideMark["profile"] || !m.overrideMark["rerank_type"] {
		t.Fatal("loaded normalization did not mark forced workspace overrides")
	}
}

// The enter-key cycle must never land on the disabled rerank backend.
func TestRemoteRerankCycleSkipsLocalMaxSim(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "rerank_type")
	seen := map[string]bool{}
	for i := 0; i < 9; i++ {
		seen[m.draft.RerankType] = true
		got, _ := pressKey(m, "enter")
		m = got.(*model)
	}
	if seen[config.RerankLocalMaxSim] {
		t.Fatal("the cycle selected local_maxsim for a remote embedder")
	}
	for _, want := range []string{config.RerankAikit, config.RerankCrossEncoder, config.RerankLLM} {
		if !seen[want] {
			t.Fatalf("the cycle never reached %q", want)
		}
	}
}

// Disabled options are rendered in the greyed-out style, in both the wide
// detail pane and the narrow single-list fallback.
func TestRemoteRerankOptionIsGreyedOut(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "rerank_type")
	grey := settingsEnumDisabledStyle.Render(config.RerankLocalMaxSim)
	detail := m.renderDetail(20)
	if !strings.Contains(detail, grey) {
		t.Fatal("wide detail pane did not grey out local_maxsim")
	}
	for _, opt := range []string{config.RerankAikit, config.RerankCrossEncoder, config.RerankLLM} {
		if !strings.Contains(detail, settingsFocusHelpStyle.Render(opt)) {
			t.Fatalf("wide detail pane lost the selectable option %q", opt)
		}
	}
	if !strings.Contains(detail, m.lang.T("settings.unavailable")) {
		t.Fatal("wide detail pane did not label the greyed option")
	}

	m.narrow = true
	idx := fieldIndex(t, m, "rerank_type")
	if row := m.renderFieldRow(idx, m.flat[idx]); !strings.Contains(row, grey) {
		t.Fatal("narrow row did not grey out local_maxsim")
	}

	local, _ := remoteSettingsModel(t, func(d *config.Config) {
		d.Embedder = config.ProviderLocal
	})
	selectField(t, local, "rerank_type")
	// The help text itself mentions local_maxsim, so assert the chooser
	// marker rather than the bare option name.
	if strings.Contains(local.renderDetail(20), local.lang.T("settings.unavailable")) {
		t.Fatal("local embedder must not grey out any rerank option")
	}
}

func TestRemoteRerankGreyLabelIsLocalized(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m.lang = i18n.LangZh
	selectField(t, m, "rerank_type")
	if got := m.renderDetail(20); !strings.Contains(got, i18n.LangZh.T("settings.unavailable")) {
		t.Fatal("zh settings screen did not use the localized unavailable label")
	}
}

// Typing the value into the inline editor must not bypass the rule.
func TestRemoteInlineEditRejectsLocalMaxSim(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "rerank_type")
	before := m.draft.RerankType
	got, _ := pressKey(m, "e")
	m = got.(*model)
	if !m.editMode || m.editKey != "rerank_type" {
		t.Fatal("inline editor did not open on rerank_type")
	}
	m.editInput.SetValue(config.RerankLocalMaxSim)
	m.commitEdit()
	if m.statusErr == nil || !strings.Contains(m.statusErr.Error(), "unavailable") {
		t.Fatalf("statusErr = %v, want an unavailable error", m.statusErr)
	}
	if m.draft.RerankType != before {
		t.Fatalf("rerank changed to %q through a rejected edit", m.draft.RerankType)
	}
}

func TestLocalEmbedderKeepsEveryRerankOption(t *testing.T) {
	m, _ := remoteSettingsModel(t, func(d *config.Config) {
		d.Embedder = config.ProviderLocal
	})
	selectField(t, m, "rerank_type")
	found := false
	for i := 0; i < 5; i++ {
		got, _ := pressKey(m, "enter")
		m = got.(*model)
		if m.draft.RerankType == config.RerankLocalMaxSim {
			found = true
		}
	}
	if !found {
		t.Fatal("local_maxsim must stay selectable for a non-remote embedder")
	}
}

// The managed profiles are greyed out too, and cycling profile cannot leave
// custom while a remote embedder is selected.
func TestRemoteProfileCannotCycleBackToPro(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "profile")
	for i := 0; i < 4; i++ {
		got, _ := pressKey(m, "enter")
		m = got.(*model)
		if m.draft.Profile != config.ProfileCustom {
			t.Fatalf("profile cycled to %q with a remote embedder", m.draft.Profile)
		}
	}
	selectField(t, m, "profile")
	detail := m.renderDetail(20)
	for _, opt := range []string{config.ProfileLite, config.ProfilePro} {
		if !strings.Contains(detail, settingsEnumDisabledStyle.Render(opt)) {
			t.Fatalf("profile option %q was not greyed out", opt)
		}
	}
}

// Saving must carry the forced combination, including the workspace
// overrides, and the chat header must pick up the new profile.
func TestSavePersistsForcedRemoteCombination(t *testing.T) {
	m, capture := remoteSettingsModel(t, proDraft)
	selectField(t, m, "embedder")
	got, _ := pressKey(m, "enter")
	m = got.(*model)
	got, saveCmd := pressKey(m, "s")
	m = got.(*model)
	if saveCmd == nil {
		t.Fatal("s did not start an async save")
	}
	saved, ok := saveCmd().(settingsSavedMsg)
	if !ok || saved.err != nil {
		t.Fatalf("save cmd = %+v, err %v", saved, saved.err)
	}
	if capture.savedDraft == nil {
		t.Fatal("SaveSettings received no draft")
	}
	if capture.savedDraft.Profile != config.ProfileCustom {
		t.Fatalf("saved profile = %q, want custom", capture.savedDraft.Profile)
	}
	if capture.savedDraft.RerankType == config.RerankLocalMaxSim {
		t.Fatal("saved draft still names local_maxsim")
	}
	if !capture.savedOverrides["profile"] || !capture.savedOverrides["rerank_type"] {
		t.Fatalf("saved overrides = %v, want profile and rerank_type", capture.savedOverrides)
	}
	final, _ := m.Update(saved)
	fm := final.(*model)
	if fm.opts.Config == nil || fm.opts.Config.Profile != config.ProfileCustom {
		t.Fatal("chat header config was not refreshed after the save")
	}
	if !strings.Contains(fm.profileSummary(), "custom") {
		t.Fatalf("chat header = %q, want custom", fm.profileSummary())
	}
}

// Clearing an override restores the inherited global value. A stale global
// must not reintroduce a managed profile next to a remote embedder.
func TestClearOverrideReappliesRemoteRules(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m.info.Global = config.Default()
	m.info.Global.Profile = config.ProfilePro
	m.info.Global.Embedder = config.ProviderLocal
	selectField(t, m, "profile")
	got, _ := pressKey(m, "x")
	m = got.(*model)
	if m.draft.Profile != config.ProfileCustom {
		t.Fatalf("cleared override restored profile %q, want custom", m.draft.Profile)
	}
}

// A stale async reload must not overwrite a draft the user is editing; this
// still holds when the remote rules are applied on load.
func TestRemoteRulesRespectStaleReloadGuard(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m.draft.Profile = config.ProfileCustom
	m.dirty = true
	changed := config.Default()
	changed.Embedder = config.ProviderLocal
	got, _ := m.Update(settingsLoadedMsg{
		draft: changed,
		info:  m.info,
		gen:   m.loadGen + 99,
	})
	if got.(*model).draft.Embedder != config.ProviderRemote {
		t.Fatal("stale reload overwrote the remote draft")
	}
}
