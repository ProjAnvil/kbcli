// Package tui renders the two-pane knowledge-base chat interface and its
// settings screen.
package tui

import (
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/index"
	"github.com/ProjAnvil/kbcli/internal/scan"
)

// CommandFunc handles slash-style commands typed into the chat input, such as
// "reindex" and "update <path>". It returns a status line for the chat pane.
type CommandFunc func(line string) (string, error)

// SettingsInfo describes the workspace whose settings are being edited.
type SettingsInfo struct {
	Root        string
	Mode        string
	Overrides   map[string]bool
	Global      *config.Config
	FilePath    string
	IndexStale  bool
	StaleFields []string
}

// ApplyResult is returned after settings are saved.
type ApplyResult struct {
	ReindexRequired bool
	ChangedFields   []string
	Message         string
}

// SettingsLoadFunc returns the effective config draft plus workspace metadata.
type SettingsLoadFunc func() (*config.Config, SettingsInfo, error)

// SettingsSaveFunc persists the draft. overrides marks which fields the
// workspace keeps as its own; unmarked fields stay inherited from global.
type SettingsSaveFunc func(draft *config.Config, mode string, overrides map[string]bool) (ApplyResult, error)

// IndexProgress is one checkpoint emitted while the first index is built.
type IndexProgress struct {
	Phase      string
	FilesDone  int
	FilesTotal int
	Chunks     int
	Current    string
}

// ModelProgress is one checkpoint emitted while a question's models are
// downloaded or copied. It mirrors model.Progress without coupling the TUI
// to that package.
type ModelProgress struct {
	Phase      string
	File       string
	Downloaded int64
	Total      int64
	FilesDone  int
	FilesTotal int
}

// IndexFunc builds an index for root. It runs inside a tea.Cmd goroutine; the
// progress callback must be non-blocking.
type IndexFunc func(root string, progress func(IndexProgress)) (int, error)

// ReindexFunc rebuilds the index for the current workspace. It runs inside a
// tea.Cmd goroutine; the progress callback must be non-blocking. rembed
// exposes no byte-level progress, so only phase-level checkpoints are emitted.
type ReindexFunc func(progress func(IndexProgress)) (int, error)

// PreflightFunc re-scans a directory when the user chooses a different root.
type PreflightFunc func(root string) (scan.Report, error)

// SetupApplyFunc persists the first-run wizard draft and rebuilds the live
// agent so the new API key takes effect without restarting kbcli. skipCheck
// bypasses the short endpoint probe (used by the skip action). The returned
// status is shown in the chat pane; a non-nil error keeps the wizard open.
type SetupApplyFunc func(draft *config.Config, skipCheck bool) (string, error)

// Options configures a TUI session.
type Options struct {
	Config    *config.Config
	Store     index.Store
	Runner    agent.Answerer
	Sink      agent.Sink
	IndexPath string
	OnCommand CommandFunc
	// SetupNeeded opens the full-screen first-run API key wizard before any
	// other screen. It is true when no API key is configured and setup has
	// not been dismissed. SetupApply must be non-nil whenever SetupNeeded is.
	SetupNeeded bool
	SetupApply  SetupApplyFunc
	// Refresh returns the live store and answerer. The TUI calls it after a
	// command rebuilds the index so later questions use the new vectors.
	Refresh func() (index.Store, agent.Answerer)
	// LoadSettings and SaveSettings drive the settings screen. When nil the
	// :settings command reports that settings are unavailable.
	LoadSettings SettingsLoadFunc
	SaveSettings SettingsSaveFunc
	// TestRemote probes one configured remote component, "embed" or "rerank".
	// It returns one short status line and writes no index or setting. When
	// nil the settings "t" key reports that the probe is unavailable.
	TestRemote func(kind string) (string, error)
	// IndexReport is non-nil only when the session started without a vector
	// file. The confirmation screen is shown before any indexing happens.
	IndexReport *scan.Report
	Preflight   PreflightFunc
	RunIndex    IndexFunc
	// ReindexWithProgress rebuilds the live index and reports phase-level
	// progress. While it runs the TUI is modal and chat input is blocked.
	ReindexWithProgress ReindexFunc
	// NeedsModel reports whether the current settings need a model that is
	// not on disk. It is checked when a question is submitted, never at
	// startup, so a host can still reach settings without a download.
	NeedsModel func() bool
	// EnsureModel provisions the models the current settings need. It runs
	// after a settings save and, as a fallback, when a question is submitted
	// with a model still missing. The TUI shows byte-level progress in both
	// the settings and chat views.
	EnsureModel func(progress func(ModelProgress)) error
	// ModelDownloadBytes reports the size of the missing model selected by a
	// settings field. The settings view shows it as a small hint.
	ModelDownloadBytes func(draft *config.Config, field string) (int64, bool)
	// NewWindow builds a fresh runner and evidence sink for a new window.
	// Each window needs its own session memory; sharing one runner makes
	// conversations overwrite each other. When nil, the first runner is reused.
	NewWindow func(id int) (agent.Answerer, agent.Sink)
	// WorkspaceRoot is the directory the session was opened for. The :index
	// command defaults to it, not to the process working directory.
	WorkspaceRoot string
	Version       string
}

// Run starts the bubbletea program and blocks until the user quits.
// Implemented in app.go.
func Run(opts Options) error {
	return run(opts)
}
