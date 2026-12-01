package modelstore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// State is one download as another process sees it. It is written beside the
// models so `kbcli status` can render progress for a download in flight.
type State struct {
	Model      string    `json:"model"`
	State      string    `json:"state"` // "downloading" | "incomplete"
	Downloaded int64     `json:"downloaded"`
	Total      int64     `json:"total"`
	File       string    `json:"file"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// WriteState writes s atomically: a reader never sees a partial JSON file.
func WriteState(path string, s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("modelstore: encode state: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("modelstore: state directory: %w", err)
	}
	f, err := os.CreateTemp(dir, ".download-state-*")
	if err != nil {
		return fmt.Errorf("modelstore: state temp file: %w", err)
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("modelstore: write state: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("modelstore: close state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("modelstore: publish state: %w", err)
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
		return State{}, fmt.Errorf("modelstore: decode state: %w", err)
	}
	return s, nil
}
