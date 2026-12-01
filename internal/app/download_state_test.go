package app

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/modelstore"
)

func TestDownloadModelWritesTheStateFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := proConfig(t)
	started, release := make(chan struct{}), make(chan struct{})
	old := FetchEmbedModel
	FetchEmbedModel = func(_ context.Context, _ string, _ string, progress func(engine.ModelProgress)) error {
		progress(engine.ModelProgress{
			File: "model.safetensors", Downloaded: 199229440, Total: 471000000,
			FilesDone: 1, FilesTotal: 6,
		})
		close(started)
		<-release
		return nil
	}
	t.Cleanup(func() { FetchEmbedModel = old })

	a := &App{cfg: cfg}
	done := make(chan error, 1)
	go func() { done <- a.DownloadModel(context.Background(), cfg, "embedder", "", nil) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the download never started")
	}
	state, err := modelstore.ReadState(downloadStatePath())
	if err != nil {
		t.Fatalf("read state during the download: %v", err)
	}
	if state.State != "downloading" || state.Downloaded != 199229440 || state.File != "model.safetensors" {
		t.Fatalf("state = %+v, want the in-flight download", state)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("DownloadModel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the download did not finish")
	}
	if _, statErr := os.Stat(downloadStatePath()); !os.IsNotExist(statErr) {
		t.Fatalf("the state file survived success: %v", statErr)
	}
}
