package i18n_test

import (
	"testing"

	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

// TestEveryConfigFieldHasBilingualLabel is an external test because it reads
// the field catalog, and the catalog's package depends on this one through
// the retrieval settings, so an internal test could not import it without a
// cycle. The assertions are the ones the test had as an internal test; only
// the lookup that reads the catalogs changed, from the unexported maps to
// entry.
func TestEveryConfigFieldHasBilingualLabel(t *testing.T) {
	fields := config.FieldKeys()
	if len(fields) < 30 {
		t.Fatalf("only %d config fields", len(fields))
	}
	different := 0
	for _, key := range fields {
		k := "field." + key + ".label"
		en, okEn := entry(i18n.LangEn, k)
		zh, okZh := entry(i18n.LangZh, k)
		if !okEn || !okZh || en == "" || zh == "" {
			t.Fatalf("missing label for %q", key)
		}
		if en != zh {
			different++
		}
	}
	if different < 20 {
		t.Fatalf("only %d labels are actually translated", different)
	}
	for _, f := range config.Fields() {
		k := "group." + f.Group
		if _, ok := entry(i18n.LangEn, k); !ok {
			t.Fatalf("missing en group key %q", k)
		}
		if _, ok := entry(i18n.LangZh, k); !ok {
			t.Fatalf("missing zh group key %q", k)
		}
	}
}

// entry returns key's value in l's own catalog and whether l has one. It is
// the comma-ok lookup the test made on the unexported catalogs before it
// moved here, so each language must hold the key itself.
func entry(l i18n.Lang, key string) (string, bool) {
	if !l.Has(key) {
		return "", false
	}
	return l.T(key), true
}
