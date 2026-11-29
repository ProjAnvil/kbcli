package engine_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
)

func TestOpenRejectsNegativeOptions(t *testing.T) {
	tests := []struct {
		name string
		opts engine.Options
	}{
		{"negative Workers", engine.Options{Workers: -1}},
		{"negative MaxOpenKBs", engine.Options{MaxOpenKBs: -1}},
		{"negative IndexSlots", engine.Options{IndexSlots: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := engine.Open(tt.opts)
			if e != nil {
				t.Errorf("Open(%+v) returned an engine with an error, want no engine", tt.opts)
			}
			var got *engine.Error
			if !errors.As(err, &got) || got == nil {
				t.Fatalf("Open(%+v) error = %v, want a *engine.Error with code %s", tt.opts, err, engine.CodeInvalidArgument)
			}
			if got.Code != engine.CodeInvalidArgument {
				t.Errorf("Open(%+v) error code = %s, want %s (error: %v)", tt.opts, got.Code, engine.CodeInvalidArgument, err)
			}
		})
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	t.Run("one after the other", func(t *testing.T) {
		e, err := engine.Open(engine.Options{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		for call := 1; call <= 3; call++ {
			if err := e.Close(); err != nil {
				t.Errorf("Close() call %d = %v, want nil", call, err)
			}
		}
	})

	t.Run("from two goroutines at once", func(t *testing.T) {
		e, err := engine.Open(engine.Options{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		errs := make(chan error, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- e.Close()
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("Close() = %v, want nil", err)
			}
		}
	})
}
