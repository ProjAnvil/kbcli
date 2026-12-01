package engine

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/ProjAnvil/kbcli/engine/internal/apigolden"
)

var update = flag.Bool("update", false, "rewrite engine/testdata/api.txt")

// TestAPIGoldenMatches snapshots the exported engine surface: the declarations
// of engine and enginetest, the settings catalog, and the typed vocabularies.
// It runs in the engine module, so the dumper is the module-local copy.
func TestAPIGoldenMatches(t *testing.T) {
	const path = "testdata/api.txt"
	want := apiGolden(t)
	if *update {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Errorf("%s does not match the exported API; rerun with -update to inspect the change", path)
	}
}

// apiGolden builds the three parts of the snapshot in a fixed order.
func apiGolden(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, part := range []struct {
		name, dir string
	}{
		{"engine", "."},
		{"enginetest", "enginetest"},
	} {
		dump, err := apigolden.Dump(part.dir)
		if err != nil {
			t.Fatalf("dump %s: %v", part.name, err)
		}
		fmt.Fprintf(&b, "# %s\n%s\n", part.name, dump)
	}
	catalog, err := json.MarshalIndent(SettingCatalog(), "", "  ")
	if err != nil {
		t.Fatalf("marshal the catalog: %v", err)
	}
	fmt.Fprintf(&b, "# catalog\n%s\n", catalog)

	fmt.Fprintln(&b, "# vocabularies")
	fmt.Fprintf(&b, "StageNames: %s\n", join(StageNames()))
	for _, stage := range StageNames() {
		fmt.Fprintf(&b, "%s.ConfiguredValues: %s\n", stage, join(stage.ConfiguredValues()))
		fmt.Fprintf(&b, "%s.RanValues: %s\n", stage, join(stage.RanValues()))
	}
	fmt.Fprintf(&b, "WarningKinds: %s\n", join(WarningKinds()))
	fmt.Fprintf(&b, "Codes: %s\n", join(Codes()))
	fmt.Fprintf(&b, "IntentModes: %s\n", join(IntentModes()))
	fmt.Fprintf(&b, "ForcedReasons: %s\n", join(ForcedReasons()))
	return b.String()
}

// join prints a vocabulary as one line of its declared values.
func join[T any](values []T) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = fmt.Sprint(v)
	}
	return strings.Join(out, ", ")
}
