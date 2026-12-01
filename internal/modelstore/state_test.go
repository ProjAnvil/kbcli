package modelstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "download-state.json")
	want := State{
		Model:      "intfloat/multilingual-e5-small",
		State:      "downloading",
		Downloaded: 199229440,
		Total:      471000000,
		File:       "model.safetensors",
		UpdatedAt:  time.Now().UTC().Truncate(time.Second),
	}
	if err := WriteState(path, want); err != nil {
		t.Fatalf("WriteState: %v", err)
	}
	got, err := ReadState(path)
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadState = %+v, want %+v", got, want)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "download-state.json" {
		t.Fatalf("WriteState left extra files: %v", entries)
	}
}

func TestReadStateMissing(t *testing.T) {
	_, err := ReadState(filepath.Join(t.TempDir(), "none.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadState error = %v, want os.ErrNotExist", err)
	}
}
