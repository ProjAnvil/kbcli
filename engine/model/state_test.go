package model

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	want := State{
		Kind: Reranker, Model: defaultReranker, State: "downloading",
		Downloaded: 190, Total: 450, File: "model.safetensors",
		UpdatedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := WriteState(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != want.Kind || got.Model != want.Model || got.State != want.State ||
		got.Downloaded != want.Downloaded || got.Total != want.Total || got.File != want.File ||
		!got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Fatalf("ReadState = %+v, want %+v", got, want)
	}
}

func TestStateMissing(t *testing.T) {
	_, err := ReadState(filepath.Join(t.TempDir(), "missing.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadState error = %v, want os.ErrNotExist", err)
	}
}

func TestStateAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := WriteState(path, State{Model: "first", State: "downloading"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteState(path, State{Model: "second", State: "incomplete"}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "second" || got.State != "incomplete" {
		t.Fatalf("state = %+v, want the second write", got)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".download-state-*"))
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

func TestReportOverlay(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	if err := WriteState(statePath, State{
		Kind: Embedder, Model: testEmbedderRef, State: "downloading",
		Downloaded: 190, Total: 450, File: "model.safetensors",
	}); err != nil {
		t.Fatal(err)
	}
	specs := []Spec{{Kind: Embedder, Ref: testEmbedderRef, Dir: filepath.Join(dir, "embed")}}
	got, err := Report(specs, statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("Report returned %d statuses", len(got))
	}
	if got[0].State != "downloading" || got[0].Downloaded != 190 || got[0].Total != 450 || got[0].Percent != 42 {
		t.Fatalf("status = %+v", got[0])
	}
}

func TestReportIgnoresOtherModel(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	if err := WriteState(statePath, State{
		Kind: Reranker, Model: defaultReranker, State: "downloading",
		Downloaded: 190, Total: 450,
	}); err != nil {
		t.Fatal(err)
	}
	specs := []Spec{{Kind: Embedder, Ref: testEmbedderRef, Dir: filepath.Join(dir, "embed")}}
	got, err := Report(specs, statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].State != "missing" || got[0].Downloaded != 0 || got[0].Percent != 0 {
		t.Fatalf("status = %+v, want missing", got[0])
	}
}

func TestReportClampsPercent(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	for _, tt := range []struct {
		name              string
		downloaded, total int64
		want              int
	}{
		{"negative", -10, 100, 0},
		{"over", 200, 100, 100},
		{"zero total", 10, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := WriteState(statePath, State{
				Kind: Embedder, Model: testEmbedderRef, State: "downloading",
				Downloaded: tt.downloaded, Total: tt.total,
			}); err != nil {
				t.Fatal(err)
			}
			specs := []Spec{{Kind: Embedder, Ref: testEmbedderRef, Dir: filepath.Join(dir, "embed")}}
			got, err := Report(specs, statePath)
			if err != nil {
				t.Fatal(err)
			}
			if got[0].Percent != tt.want {
				t.Fatalf("Percent = %d, want %d", got[0].Percent, tt.want)
			}
		})
	}
}

func TestReportInstalledModel(t *testing.T) {
	dir := t.TempDir()
	specs := []Spec{{Kind: Reranker, Ref: defaultReranker, Dir: makeCompleteRerankDir(t)}}
	got, err := Report(specs, filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got[0].State != "installed" {
		t.Fatalf("State = %q, want installed", got[0].State)
	}
}
