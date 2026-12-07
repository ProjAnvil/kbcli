package tui

import (
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/embed"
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

// A managed pro profile has a fixed embed model. The config keeps
// embed_model empty so older indexes stay compatible, but both settings
// layouts must show the model the engine loads.
func TestProEmbedModelDisplaysBuiltInRef(t *testing.T) {
	m, _ := remoteSettingsModel(t, proDraft)
	m.draft.Normalize()
	idx := fieldIndex(t, m, "embed_model")
	if row := m.renderFieldRow(idx, m.flat[idx]); !strings.Contains(row, embed.DefaultRembedRef) {
		t.Fatalf("narrow row = %q, want %q", row, embed.DefaultRembedRef)
	}
	if row := m.renderFieldRowCompact(idx, m.flat[idx], 80); !strings.Contains(row, embed.DefaultRembedRef) {
		t.Fatalf("wide row = %q, want %q", row, embed.DefaultRembedRef)
	}
	if m.draft.EmbedModel != "" {
		t.Fatalf("pro EmbedModel = %q, want empty", m.draft.EmbedModel)
	}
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

// Managed profiles are the way out of a remote combination. Choosing one
// applies the profile rules, which replace the remote embedder with a built-in
// one. They must stay selectable and must not be greyed out.
func TestRemoteProfileCanCycleBackToManagedTier(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "profile")
	seen := map[string]bool{}
	reachedBuiltin := false
	for i := 0; i < 6; i++ {
		seen[m.draft.Profile] = true
		if m.draft.Profile == config.ProfilePro || m.draft.Profile == config.ProfileLite {
			if m.draft.Embedder == config.ProviderRemote {
				t.Fatalf("profile %q still has a remote embedder", m.draft.Profile)
			}
			reachedBuiltin = true
		}
		got, _ := pressKey(m, "enter")
		m = got.(*model)
	}
	for _, want := range []string{config.ProfileLite, config.ProfilePro, config.ProfileCustom} {
		if !seen[want] {
			t.Fatalf("profile cycle never reached %q, saw %v", want, seen)
		}
	}
	if !reachedBuiltin {
		t.Fatal("profile cycle never restored a built-in embedder")
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("draft is not saveable: %v", err)
	}
	remote, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, remote, "profile")
	f, ok := config.FieldByKey("profile")
	if !ok {
		t.Fatal("profile is not in the catalog")
	}
	if got := disabledEnumOptions(remote.draft, f); len(got) != 0 {
		t.Fatalf("profile options are disabled for a remote embedder: %v", got)
	}
	if got := selectableEnumOptions(f, remote.draft); len(got) != len(f.Options) {
		t.Fatalf("selectable profile options = %v, want all %v", got, f.Options)
	}
	if got := remote.enumChoiceHint(f); got != "" {
		t.Fatalf("profile chooser = %q, want no greyed options", got)
	}
	if strings.Contains(remote.renderDetail(20), remote.lang.T("settings.unavailable")) {
		t.Fatal("profile chooser must not grey out managed tiers")
	}
}

// Typing a managed tier into the inline editor must also leave remote, and
// the status line must explain the forced embedder switch.
func TestRemoteInlineEditCanRestorePro(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "profile")
	got, _ := pressKey(m, "e")
	m = got.(*model)
	if !m.editMode || m.editKey != "profile" {
		t.Fatal("inline editor did not open on profile")
	}
	m.editInput.SetValue(config.ProfilePro)
	m.commitEdit()
	if m.statusErr != nil {
		t.Fatalf("profile edit was rejected: %v", m.statusErr)
	}
	if m.draft.Profile != config.ProfilePro {
		t.Fatalf("profile = %q, want pro", m.draft.Profile)
	}
	if m.draft.Embedder == config.ProviderRemote {
		t.Fatal("pro still has a remote embedder")
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("draft is not saveable: %v", err)
	}
	if !strings.Contains(m.status, "embedder") {
		t.Fatalf("status = %q, want an explanation of the embedder switch", m.status)
	}
}

// The saved combination must be legal on disk: pro plus a built-in embedder,
// not pro plus the inherited remote embedder.
func TestSwitchingBackToProPersistsLegalCombination(t *testing.T) {
	m, capture := remoteSettingsModel(t, remoteDraft)
	selectField(t, m, "profile")
	for i := 0; i < 4 && m.draft.Profile != config.ProfilePro; i++ {
		got, _ := pressKey(m, "enter")
		m = got.(*model)
	}
	if m.draft.Profile != config.ProfilePro {
		t.Fatalf("profile = %q, want pro", m.draft.Profile)
	}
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
	if capture.savedDraft.Profile != config.ProfilePro {
		t.Fatalf("saved profile = %q, want pro", capture.savedDraft.Profile)
	}
	if capture.savedDraft.Embedder == config.ProviderRemote {
		t.Fatal("saved draft kept a remote embedder under pro")
	}
	if err := capture.savedDraft.Validate(); err != nil {
		t.Fatalf("saved draft is not valid: %v", err)
	}
	if !capture.savedOverrides["profile"] {
		t.Fatal("profile edit was not persisted as an override")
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

// Clearing an override restores the inherited global profile. The profile
// rules then replace the remote embedder, so the restored combination stays
// legal and is not rewritten back to custom on save.
func TestClearOverrideRestoresManagedProfileWithoutRemoteEmbedder(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m.info.Global = config.Default()
	m.info.Global.Profile = config.ProfilePro
	m.info.Global.Embedder = config.ProviderLocal
	selectField(t, m, "profile")
	got, _ := pressKey(m, "x")
	m = got.(*model)
	if m.draft.Profile != config.ProfilePro {
		t.Fatalf("cleared override restored profile %q, want the global pro", m.draft.Profile)
	}
	if m.draft.Embedder == config.ProviderRemote {
		t.Fatal("restoring pro kept a remote embedder, which the rules would rewrite on save")
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("draft is not saveable: %v", err)
	}
}

func switchToProfile(t *testing.T, m *model, want string) *model {
	t.Helper()
	selectField(t, m, "profile")
	for i := 0; i < 4 && m.draft.Profile != want; i++ {
		got, _ := pressKey(m, "enter")
		m = got.(*model)
	}
	if m.draft.Profile != want {
		t.Fatalf("profile = %q, want %q", m.draft.Profile, want)
	}
	return m
}

// A managed tier runs built-in embedders and rerankers. Remote endpoints,
// keys and model attributes must not survive the switch.
func TestSwitchingToManagedTierClearsRemoteFields(t *testing.T) {
	m, _ := remoteSettingsModel(t, func(d *config.Config) {
		d.Embedder = config.ProviderRemote
		d.EmbedModel = "qwen3-embedding:0.6b"
		d.EmbedBaseURL = "http://127.0.0.1:11434"
		d.EmbedAPIKey = "secret-embed-key"
		d.EmbedDim = 1024
		d.RerankBaseURL = "http://127.0.0.1:11435"
		d.RerankAPIKey = "secret-rerank-key"
	})
	m = switchToProfile(t, m, config.ProfilePro)
	for _, tc := range []struct {
		name, got string
	}{
		{"embed_base_url", m.draft.EmbedBaseURL},
		{"embed_api_key", m.draft.EmbedAPIKey},
		{"embed_model", m.draft.EmbedModel},
		{"rerank_base_url", m.draft.RerankBaseURL},
		{"rerank_api_key", m.draft.RerankAPIKey},
	} {
		if tc.got != "" {
			t.Errorf("%s = %q, want empty", tc.name, tc.got)
		}
	}
	if m.draft.EmbedDim != 0 {
		t.Errorf("embed_dim = %d, want 0", m.draft.EmbedDim)
	}
	if err := m.draft.Validate(); err != nil {
		t.Fatalf("draft is not saveable: %v", err)
	}
}

// Filling a remote-only field under a managed tier would be wiped by the
// next Normalize. Refuse the edit, and allow it again under custom.
func TestManagedTierRefusesRemoteFieldEdits(t *testing.T) {
	m, _ := remoteSettingsModel(t, remoteDraft)
	m = switchToProfile(t, m, config.ProfilePro)

	selectField(t, m, "embed_base_url")
	got, _ := pressKey(m, "e")
	m = got.(*model)
	if !m.editMode || m.editKey != "embed_base_url" {
		t.Fatal("inline editor did not open on embed_base_url")
	}
	m.editInput.SetValue("http://127.0.0.1:9999")
	m.commitEdit()
	if m.statusErr == nil {
		t.Fatal("a managed tier accepted a remote endpoint edit")
	}
	if m.draft.EmbedBaseURL != "" {
		t.Fatalf("embed_base_url = %q, want empty", m.draft.EmbedBaseURL)
	}

	m = switchToProfile(t, m, config.ProfileCustom)
	selectField(t, m, "embed_base_url")
	got, _ = pressKey(m, "e")
	m = got.(*model)
	m.editInput.SetValue("http://127.0.0.1:9999")
	m.commitEdit()
	if m.statusErr != nil {
		t.Fatalf("custom profile refused the edit: %v", m.statusErr)
	}
	if m.draft.EmbedBaseURL != "http://127.0.0.1:9999" {
		t.Fatalf("embed_base_url = %q, want the edited value", m.draft.EmbedBaseURL)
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
