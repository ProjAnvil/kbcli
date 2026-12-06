package model

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// State is one download as another process sees it. It is written beside the
// models so a status command can render progress for a download in flight.
type State struct {
	Kind       Kind      `json:"kind"`
	Model      string    `json:"model"`
	State      string    `json:"state"` // "downloading" | "incomplete"
	Downloaded int64     `json:"downloaded"`
	Total      int64     `json:"total"`
	File       string    `json:"file"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Status is one model as the host reports it.
type Status struct {
	Kind       Kind   `json:"kind"`
	Model      string `json:"model"`
	Dir        string `json:"dir"`
	State      string `json:"state"` // installed | missing | downloading | incomplete
	Downloaded int64  `json:"downloaded"`
	Total      int64  `json:"total"`
	File       string `json:"file"`
	Percent    int    `json:"percent"`
}

// WriteState writes s atomically: a reader never sees a partial JSON file.
func WriteState(path string, s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("model: encode state: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("model: state directory: %w", err)
	}
	f, err := os.CreateTemp(dir, ".download-state-*")
	if err != nil {
		return fmt.Errorf("model: state temp file: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("model: write state: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("model: close state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("model: publish state: %w", err)
	}
	return nil
}

// ReadState returns the state at path. A missing file is os.ErrNotExist.
func ReadState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("model: decode state: %w", err)
	}
	return s, nil
}

// Report computes the state of each spec, overlaying a state file written by
// another process. It never touches the network.
func Report(specs []Spec, stateFile string) ([]Status, error) {
	var state State
	if stateFile != "" {
		s, err := ReadState(stateFile)
		if err == nil {
			state = s
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("model: read download state: %w", err)
		}
	}
	out := make([]Status, 0, len(specs))
	for _, spec := range specs {
		s := Status{Kind: spec.Kind, Model: spec.Ref, Dir: spec.Dir, State: "missing"}
		if Complete(spec) {
			s.State = "installed"
		}
		if state.Model == s.Model && state.Kind == s.Kind &&
			(state.State == "downloading" || state.State == "incomplete") {
			s.State = state.State
			s.Downloaded, s.Total, s.File = state.Downloaded, state.Total, state.File
			if s.Total > 0 {
				s.Percent = int(100 * s.Downloaded / s.Total)
			}
			if s.Percent < 0 {
				s.Percent = 0
			}
			if s.Percent > 100 {
				s.Percent = 100
			}
		}
		out = append(out, s)
	}
	return out, nil
}
