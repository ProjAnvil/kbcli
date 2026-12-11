package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

const (
	// catalogGoldenFile is the exact output of json.Marshal(Fields()).
	catalogGoldenFile = "testdata/catalog.golden.json"
	// catalogFieldCount is the number of entries the catalog has today.
	catalogFieldCount = 61
	// catalogGroupCount is the number of distinct groups they fall into.
	catalogGroupCount = 8
)

// TestFieldCatalogGolden is a characterization anchor. It pins the settings
// catalog that Fields returns today, so later work on the engine API can prove
// the catalog did not move: no key, label, group, kind, range, option, flag or
// help text, and no order of entries.
//
// The golden is the exact output of json.Marshal(Fields()), compared byte for
// byte with nothing masked. It is compact because that is what Marshal emits.
// There is no update mode on purpose: a changed golden is a catalog change
// that has to be read by a person, not regenerated.
func TestFieldCatalogGolden(t *testing.T) {
	fields := Fields()

	// The counts are checked on their own so a missing or added entry or group
	// is reported as such, and not only as an opaque JSON difference.
	if len(fields) != catalogFieldCount {
		t.Fatalf("the catalog has %d entries, want %d", len(fields), catalogFieldCount)
	}
	if groups := countCatalogGroups(fields); groups != catalogGroupCount {
		t.Fatalf("the catalog has %d groups, want %d", groups, catalogGroupCount)
	}

	got, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal the catalog: %v", err)
	}
	want, err := os.ReadFile(catalogGoldenFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is missing; this test has no update mode, so the golden has to be written by hand", catalogGoldenFile)
		}
		t.Fatalf("read the golden: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the settings catalog differs from the golden.\n%s", describeCatalogDiff(want, got))
	}
}

// countCatalogGroups returns how many distinct Group values fields carries.
func countCatalogGroups(fields []Field) int {
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		seen[f.Group] = true
	}
	return len(seen)
}

// describeCatalogDiff names the first entry that differs between two catalogs,
// so a failure is readable even though both are one line of JSON.
func describeCatalogDiff(want, got []byte) string {
	var wantFields, gotFields []Field
	if err := json.Unmarshal(want, &wantFields); err != nil {
		return fmt.Sprintf("the golden is not a catalog: %v", err)
	}
	if err := json.Unmarshal(got, &gotFields); err != nil {
		return fmt.Sprintf("the catalog did not decode: %v", err)
	}
	if len(wantFields) != len(gotFields) {
		return fmt.Sprintf("the golden has %d entries, the catalog has %d", len(wantFields), len(gotFields))
	}
	for i := range wantFields {
		a, _ := json.Marshal(wantFields[i])
		b, _ := json.Marshal(gotFields[i])
		if !bytes.Equal(a, b) {
			return fmt.Sprintf("entry %d differs.\n--- golden ---\n%s\n--- got ---\n%s", i, a, b)
		}
	}
	return fmt.Sprintf("the catalogs decode to the same entries but their JSON differs.\n--- golden ---\n%s\n--- got ---\n%s", want, got)
}
