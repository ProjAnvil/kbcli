package tui

import (
	"fmt"
	"strings"

	"github.com/ProjAnvil/kbcli/internal/config"
)

// A remote embedder is a new combination the managed tiers were never built
// for: lite and pro force a built-in embedder, and local_maxsim needs token
// vectors an embeddings endpoint never returns. The settings screen must show
// the combination it can actually save, not one Config.Normalize would
// silently rewrite on save.
//
// The managed profiles stay selectable. Choosing one is the way out of the
// remote combination: ApplyProfile replaces the remote embedder with a
// built-in one, so the rules below stop applying. Only local_maxsim is
// disabled, because no profile rule replaces a rerank backend on its own.

const (
	// remoteProfile is the only profile a remote embedder can keep.
	remoteProfile = config.ProfileCustom
	// remoteRerankFallback replaces local_maxsim when remote is selected.
	remoteRerankFallback = config.RerankAikit
	// remoteRerankExcluded is rejected by config.Validate for remote.
	remoteRerankExcluded = config.RerankLocalMaxSim
)

// displayProfile is the profile the UI shows. It reads the same effective
// profile the app uses when it detects a change on save.
func displayProfile(cfg *config.Config) string {
	return config.EffectiveProfile(cfg)
}

// fieldUnavailable names settings lite and pro cannot use. Both tiers force
// built-in embedders and rerankers, and ApplyProfile clears these fields on
// every normalize, so accepting an edit would silently lose it.
func fieldUnavailable(draft *config.Config, key string) bool {
	return config.UnavailableField(draft, key)
}

// disabledEnumOptions returns the catalog options the current draft cannot
// select. Only local_maxsim is disabled, and only for a remote embedder. The
// managed profiles must stay available: selecting one applies its rules and
// removes the remote embedder that causes the incompatibility.
func disabledEnumOptions(draft *config.Config, f config.Field) map[string]bool {
	if draft == nil || draft.Embedder != config.ProviderRemote {
		return nil
	}
	if f.Key == "rerank_type" {
		return map[string]bool{remoteRerankExcluded: true}
	}
	return nil
}

// selectableEnumOptions drops disabled options from the enter-key cycle. The
// catalog itself stays intact so the golden catalog contract does not move.
func selectableEnumOptions(f config.Field, draft *config.Config) []string {
	disabled := disabledEnumOptions(draft, f)
	if len(disabled) == 0 {
		return f.Options
	}
	out := make([]string, 0, len(f.Options))
	for _, opt := range f.Options {
		if !disabled[opt] {
			out = append(out, opt)
		}
	}
	return out
}

// setDraftField applies one settings edit. Config.SetField ends with
// ApplyProfile, so selecting a remote embedder under a managed tier needs the
// profile moved to custom first. Choosing a managed tier does the reverse:
// ApplyProfile replaces the remote embedder with a built-in one. Both SetField
// calls reset PolicyNotes, so the explanation is appended last.
func (m *model) setDraftField(key, value string) error {
	if m.draft == nil {
		return fmt.Errorf("tui: no settings draft loaded")
	}
	if fieldUnavailable(m.draft, key) {
		return fmt.Errorf("tui: %s is unavailable for the %s profile", key, config.EffectiveProfile(m.draft))
	}
	if err := m.rejectDisabledEnumEdit(key, value); err != nil {
		return err
	}
	leavingRemote := key == "profile" && value != remoteProfile &&
		m.draft.Embedder == config.ProviderRemote
	forcedProfile := ""
	if key == "embedder" && value == config.ProviderRemote && m.draft.Profile != remoteProfile {
		forcedProfile = m.draft.Profile
		if err := m.draft.SetField("profile", remoteProfile); err != nil {
			return err
		}
	}
	if err := m.draft.SetField(key, value); err != nil {
		return err
	}
	if leavingRemote {
		m.noteRemoteForced("embedder", config.ProviderRemote, m.draft.Embedder,
			m.lang.T("settings.profile_restores_embedder"))
	}
	if forcedProfile != "" {
		m.markOverride("profile")
		m.noteRemoteForced("profile", forcedProfile, remoteProfile, m.lang.T("settings.remote_profile_note"))
	}
	return nil
}

// enforceRemoteDraft applies the two rules to the draft after every edit and
// when a draft is loaded. explain adds a policy note for the forced change,
// so the user sees why pro or local_maxsim disappeared. Forced fields are
// marked as workspace overrides: otherwise a workspace save would inherit
// the old global value back and undo the rule on disk.
func (m *model) enforceRemoteDraft(explain bool) {
	if m.draft == nil || m.draft.Embedder != config.ProviderRemote {
		return
	}
	if m.draft.Profile != remoteProfile {
		old := m.draft.Profile
		m.draft.Profile = remoteProfile
		m.markOverride("profile")
		if explain {
			m.noteRemoteForced("profile", old, remoteProfile, m.lang.T("settings.remote_profile_note"))
		}
	}
	if m.draft.RerankType == remoteRerankExcluded {
		old := m.draft.RerankType
		m.draft.RerankType = remoteRerankFallback
		m.markOverride("rerank_type")
		if explain {
			m.noteRemoteForced("rerank_type", old, remoteRerankFallback, m.lang.T("settings.remote_rerank_note"))
		}
	}
}

func (m *model) noteRemoteForced(field, old, next, reason string) {
	m.draft.PolicyNotes = append(m.draft.PolicyNotes, config.PolicyNote{
		Field: field, Old: old, New: next, Reason: reason,
	})
}

// rejectDisabledEnumEdit refuses an inline-edit value the current draft
// cannot select. SetField validates only catalog membership, so the remote
// rule has to be enforced here too.
func (m *model) rejectDisabledEnumEdit(key, value string) error {
	f, ok := config.FieldByKey(key)
	if !ok || f.Kind != config.FieldEnum {
		return nil
	}
	if disabledEnumOptions(m.draft, f)[value] {
		return fmt.Errorf("tui: %s is unavailable for a remote embedder", value)
	}
	return nil
}

// enumChoiceHint renders the enum options of the focused field, with the
// unavailable ones struck through in the muted colour. It reads as greyed
// out rather than silently missing from the catalog.
func (m *model) enumChoiceHint(f config.Field) string {
	if fieldUnavailable(m.draft, f.Key) {
		return settingsFocusHelpStyle.Render("  [" + m.lang.T("settings.unavailable") + "]")
	}
	disabled := disabledEnumOptions(m.draft, f)
	if len(disabled) == 0 || f.Kind != config.FieldEnum {
		return ""
	}
	var b strings.Builder
	b.WriteString(settingsFocusHelpStyle.Render("  ["))
	for i, opt := range f.Options {
		if i > 0 {
			b.WriteString(settingsFocusHelpStyle.Render(" · "))
		}
		if disabled[opt] {
			b.WriteString(settingsEnumDisabledStyle.Render(opt))
		} else {
			b.WriteString(settingsFocusHelpStyle.Render(opt))
		}
	}
	b.WriteString(settingsFocusHelpStyle.Render("] " + m.lang.T("settings.unavailable")))
	return b.String()
}

// enumHintPlainWidth is the cell width the chooser needs, so the help text
// is truncated before the greyed options are appended.
func (m *model) enumHintPlainWidth(f config.Field) int {
	if fieldUnavailable(m.draft, f.Key) {
		return len([]rune("  [" + m.lang.T("settings.unavailable") + "]"))
	}
	return len([]rune("  [" + strings.Join(f.Options, " · ") + "] " + m.lang.T("settings.unavailable")))
}

// disabledOptionTag is the narrow-mode marker: the focused row names the
// option that cannot be selected, rendered in the same grey style.
func (m *model) disabledOptionTag(f config.Field) string {
	if fieldUnavailable(m.draft, f.Key) {
		return settingsFocusHelpStyle.Render(" [" + m.lang.T("settings.unavailable") + "]")
	}
	disabled := disabledEnumOptions(m.draft, f)
	if len(disabled) == 0 {
		return ""
	}
	names := make([]string, 0, len(disabled))
	for _, opt := range f.Options {
		if disabled[opt] {
			names = append(names, opt)
		}
	}
	var b strings.Builder
	b.WriteString(settingsFocusHelpStyle.Render(" ["))
	for i, name := range names {
		if i > 0 {
			b.WriteString(settingsFocusHelpStyle.Render(" "))
		}
		b.WriteString(settingsEnumDisabledStyle.Render(name))
	}
	b.WriteString(settingsFocusHelpStyle.Render(" " + m.lang.T("settings.unavailable") + "]"))
	return b.String()
}

// profileValue is the profile value a row shows, normalized for remote.
func (m *model) profileValue(f config.Field) string {
	if m.draft == nil {
		return ""
	}
	if f.Key == "profile" {
		return displayProfile(m.draft)
	}
	return m.draft.DisplayString(f.Key)
}
