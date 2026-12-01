package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

// catalogGolden is the settings catalog of contract.md, section "Settings",
// transcribed from its table into the JSON that json.MarshalIndent writes.
const catalogGolden = "testdata/catalog.golden.json"

// catalogDefaults is the settings map a host builds from the catalog: every
// key at its Default.
func catalogDefaults(t *testing.T) Settings {
	t.Helper()
	s := Settings{}
	for _, spec := range SettingCatalog() {
		s[spec.Key] = spec.Default
	}
	return s
}

// withSettings is the catalog's defaults with overrides written over them.
func withSettings(t *testing.T, overrides Settings) Settings {
	t.Helper()
	s := catalogDefaults(t)
	maps.Copy(s, overrides)
	return s
}

// catalogKeys lists the keys of catalog, in its order.
func catalogKeys(catalog []SettingSpec) []string {
	keys := make([]string, len(catalog))
	for i, spec := range catalog {
		keys[i] = spec.Key
	}
	return keys
}

// describeCatalogDifference names the first row on which two catalogs differ,
// so a failure is readable without reading hundreds of lines of JSON.
func describeCatalogDifference(want, got []byte) string {
	var wantRows, gotRows []SettingSpec
	if err := json.Unmarshal(want, &wantRows); err != nil {
		return fmt.Sprintf("the golden is not a catalog: %v", err)
	}
	if err := json.Unmarshal(got, &gotRows); err != nil {
		return fmt.Sprintf("the catalog did not decode: %v", err)
	}
	if len(wantRows) != len(gotRows) {
		return fmt.Sprintf("the golden has %d rows, the catalog has %d", len(wantRows), len(gotRows))
	}
	for i := range wantRows {
		a, _ := json.Marshal(wantRows[i])
		b, _ := json.Marshal(gotRows[i])
		if !bytes.Equal(a, b) {
			return fmt.Sprintf("row %d differs.\n--- golden ---\n%s\n--- catalog ---\n%s", i, a, b)
		}
	}
	return fmt.Sprintf("the two decode to the same rows but their JSON differs.\n--- golden ---\n%s\n--- catalog ---\n%s", want, got)
}

// TestSettingCatalogGolden pins the settings catalog to the contract's table.
// The golden is that table, transcribed field for field, so a row that moves,
// loses a range or gains an option is read by a person, never accepted by a
// test. There is no update mode on purpose.
func TestSettingCatalogGolden(t *testing.T) {
	catalog := SettingCatalog()

	// The count is checked on its own so a missing or an added row is reported
	// as such, and not only as a difference somewhere in the JSON. The
	// contract's table has 35 rows.
	if want := 35; len(catalog) != want {
		t.Fatalf("the catalog has %d rows, want %d", len(catalog), want)
	}

	got, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		t.Fatalf("marshal the catalog: %v", err)
	}
	got = append(got, '\n')
	want, err := os.ReadFile(catalogGolden)
	if err != nil {
		t.Fatalf("read the golden: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the settings catalog differs from the golden.\n%s", describeCatalogDifference(want, got))
	}
}

func TestCatalogHasNoProviderOrSecretField(t *testing.T) {
	keys := catalogKeys(SettingCatalog())

	// The ten names contract.md lists under its table.
	t.Run("no provider or secret field", func(t *testing.T) {
		for _, name := range []string{
			"chat_provider", "api_key", "base_url", "model",
			"intent_provider", "intent_api_key", "intent_base_url", "intent_model",
			"rerank_base_url", "rerank_api_key",
		} {
			if slices.Contains(keys, name) {
				t.Errorf("the catalog lists %q: a provider or secret field never appears", name)
			}
		}
	})

	// The nine a host keeps to itself: where the index file goes, where the
	// reranker is on disk, and the session memory, which belongs to the host.
	t.Run("no field that belongs to the host", func(t *testing.T) {
		for _, name := range []string{
			"index_file", "rerank_model_path",
			"session_enabled", "facts_enabled", "facts_max_per_category", "facts_similarity_threshold",
			"facts_recent_context_turns", "compact_after_turns", "session_memory_top_k",
		} {
			if slices.Contains(keys, name) {
				t.Errorf("the catalog lists %q: the host owns it, and it is not an engine setting", name)
			}
		}
	})

	t.Run("every key appears once", func(t *testing.T) {
		sorted := slices.Clone(keys)
		slices.Sort(sorted)
		if distinct := len(slices.Compact(sorted)); distinct != len(keys) {
			t.Errorf("the catalog lists %d rows but %d distinct keys", len(keys), distinct)
		}
	})

	t.Run("a caller cannot change the table through the catalog", func(t *testing.T) {
		catalog := SettingCatalog()
		if len(catalog) == 0 || len(catalog[0].Options) == 0 {
			t.Fatal("the catalog has no row with options to change")
		}
		catalog[0].Key = "changed"
		catalog[0].Options[0] = "changed"
		catalog[0].Default = "changed"
		again := SettingCatalog()
		if len(again) == 0 {
			t.Fatal("the catalog is empty after a change to another copy")
		}
		if again[0].Key != "profile" || again[0].Options[0] != "lite" || again[0].Default != "lite" {
			t.Errorf("a change to one catalog shows in the next: the first row is %+v", again[0])
		}
	})
}

// TestSettingCatalogAgreesWithTheVocabularies ties the catalog's option lists,
// which are literals, to the values the engine's typed options accept: an
// option the engine would refuse is a setting a host can pick and never use.
func TestSettingCatalogAgreesWithTheVocabularies(t *testing.T) {
	for _, spec := range SettingCatalog() {
		if spec.Kind != SettingEnum {
			continue
		}
		for _, option := range spec.Options {
			profile, index, query, issues := OptionsFromSettings(withSettings(t, Settings{spec.Key: option}))
			if len(issues) != 0 {
				t.Errorf("%s %q is in the catalog but OptionsFromSettings reports %+v", spec.Key, option, issues)
				continue
			}
			var err error
			switch spec.Key {
			case "profile":
				_, err = profileOf(profile)
			case "embedder":
				_, err = embedChoiceFor(ProfileCustom, index.Embedder)
			case "chunk_strategy":
				_, err = resolveIngest(index.Ingest)
			default:
				err = validateQueryEnums(query)
			}
			if err != nil {
				t.Errorf("%s %q is in the catalog but the engine refuses it: %v", spec.Key, option, err)
			}
		}
	}
}

func TestForcedReasons(t *testing.T) {
	want := []ForcedReason{
		ForcedLiteEmbedder, ForcedLiteRerankOff, ForcedLiteTranslation,
		ForcedProEmbedder, ForcedProRerankType, ForcedProRerankOn, ForcedProTranslation,
		ForcedProRetrievalMethod, ForcedProCandidateK, ForcedProBM25TopK,
		ForcedCustomEnglishReranker,
	}
	got := ForcedReasons()
	if !slices.Equal(got, want) {
		t.Fatalf("ForcedReasons() = %v, want the eleven reasons in declared order:\n %v", got, want)
	}
	if distinct := len(slices.Compact(slices.Clone(got))); distinct != len(got) {
		t.Errorf("ForcedReasons() lists a reason twice: %v", got)
	}
	got[0] = "changed"
	if ForcedReasons()[0] != ForcedLiteEmbedder {
		t.Errorf("a change to one list shows in the next: ForcedReasons()[0] = %s", ForcedReasons()[0])
	}
}

func TestResolveSettingsOverlays(t *testing.T) {
	defaults := catalogDefaults(t)

	t.Run("the catalog's defaults are valid", func(t *testing.T) {
		got, issues := ResolveSettings(defaults, nil)
		if len(issues) != 0 {
			t.Fatalf("the catalog's defaults resolve with the issues %+v, want none", issues)
		}
		if !maps.Equal(got, defaults) {
			t.Fatalf("the defaults resolve to\n %v\n want themselves:\n %v", got, defaults)
		}
	})

	t.Run("an override stands and every other key is the default", func(t *testing.T) {
		overrides := Settings{"top_k": "10"}
		got, issues := ResolveSettings(defaults, overrides)
		if len(issues) != 0 {
			t.Fatalf("top_k 10 over the defaults resolves with the issues %+v, want none", issues)
		}
		want := maps.Clone(defaults)
		want["top_k"] = "10"
		if !maps.Equal(got, want) {
			t.Fatalf("the settings resolve to\n %v\n want the defaults with top_k 10:\n %v", got, want)
		}
		if defaults["top_k"] != "6" || len(defaults) != len(catalogDefaults(t)) {
			t.Errorf("ResolveSettings changed the defaults: top_k is %q", defaults["top_k"])
		}
		if len(overrides) != 1 || overrides["top_k"] != "10" {
			t.Errorf("ResolveSettings changed the overrides: %v", overrides)
		}
	})

	t.Run("and a lite profile does not force it", func(t *testing.T) {
		resolved, issues := ResolveSettings(defaults, Settings{"top_k": "10"})
		if len(issues) != 0 {
			t.Fatalf("top_k 10 over the defaults resolves with the issues %+v, want none", issues)
		}
		effective, forced := ApplyProfile(resolved)
		if len(forced) != 0 {
			t.Fatalf("lite forced %+v for a user's top_k, want nothing: a profile forces only what it requires", forced)
		}
		if effective["top_k"] != "10" || effective["profile"] != "lite" {
			t.Errorf("under lite the effective settings have top_k %q and profile %q, want 10 and lite", effective["top_k"], effective["profile"])
		}
	})

	t.Run("a partial map resolves on its own", func(t *testing.T) {
		got, issues := ResolveSettings(Settings{"top_k": "6"}, Settings{"top_k": "10", "chunk_strategy": "fixed"})
		if len(issues) != 0 {
			t.Fatalf("a partial map resolves with the issues %+v, want none", issues)
		}
		want := Settings{"top_k": "10", "chunk_strategy": "fixed"}
		if !maps.Equal(got, want) {
			t.Fatalf("the settings resolve to\n %v\n want\n %v", got, want)
		}
		if got, issues := ResolveSettings(nil, nil); len(issues) != 0 || len(got) != 0 {
			t.Fatalf("ResolveSettings(nil, nil) = %v, %+v, want an empty map and no issue", got, issues)
		}
	})
}

func TestResolveSettingsIssues(t *testing.T) {
	rows := []struct {
		name      string
		overrides Settings
		want      []Issue
	}{
		{"an unknown key", Settings{"nope": "1"},
			[]Issue{{"nope", "unknown_field"}}},
		{"a value that is not an integer", Settings{"top_k": "abc"},
			[]Issue{{"top_k", "not_an_integer"}}},
		{"an empty value where an integer is due", Settings{"top_k": ""},
			[]Issue{{"top_k", "not_an_integer"}}},
		{"a number below the range", Settings{"top_k": "0"},
			[]Issue{{"top_k", "out_of_range"}}},
		{"a number above the range", Settings{"rerank_top_n": "51"},
			[]Issue{{"rerank_top_n", "out_of_range"}}},
		{"a value that is not a float", Settings{"bm25_k1": "high"},
			[]Issue{{"bm25_k1", "not_a_float"}}},
		{"a float outside the range", Settings{"min_score": "1.5"},
			[]Issue{{"min_score", "out_of_range"}}},
		{"a float that is not a number", Settings{"bm25_b": "NaN"},
			[]Issue{{"bm25_b", "out_of_range"}}},
		{"a value that is not an option", Settings{"retrieval_method": "fuzzy"},
			[]Issue{{"retrieval_method", "not_an_option"}}},
		{"a value that is not a boolean", Settings{"rerank_enabled": "maybe"},
			[]Issue{{"rerank_enabled", "not_a_bool"}}},
		// 4000 is outside chunk_overlap's 0..2000 as well, and it is wrong
		// with that chunk size too: every rule a value breaks is reported.
		{"an overlap that is not below the chunk size", Settings{"chunk_overlap": "4000", "chunk_size": "4000"},
			[]Issue{{"chunk_overlap", "out_of_range"}, {"chunk_overlap", "overlap_not_below_chunk_size"}}},
		{"an in-range overlap that is not below the chunk size", Settings{"chunk_overlap": "500", "chunk_size": "400"},
			[]Issue{{"chunk_overlap", "overlap_not_below_chunk_size"}}},
		// agent is the ninth row of the catalog and top_k the eighteenth.
		{"every problem is reported, the catalog's keys first and the unknown keys last, sorted", Settings{"zzz": "1", "aaa": "2", "top_k": "0", "agent": "plan"},
			[]Issue{{"agent", "not_an_option"}, {"top_k", "out_of_range"}, {"aaa", "unknown_field"}, {"zzz", "unknown_field"}}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got, issues := ResolveSettings(catalogDefaults(t), row.overrides)
			if !slices.Equal(issues, row.want) {
				t.Fatalf("the issues are %+v, want %+v", issues, row.want)
			}
			// An invalid value is reported and never repaired: it stays in the
			// settings, for the host to show next to its field.
			for key, value := range row.overrides {
				if got[key] != value {
					t.Errorf("%s was %q and resolves to %q: a value that was reported was changed", key, value, got[key])
				}
			}
			// The typed form names the same problems for the same settings.
			if _, _, _, typed := OptionsFromSettings(got); !slices.Equal(typed, row.want) {
				t.Errorf("OptionsFromSettings reports %+v for the same settings, want %+v", typed, row.want)
			}
		})
	}

	t.Run("a valid value next to an invalid one is not an issue", func(t *testing.T) {
		_, issues := ResolveSettings(catalogDefaults(t), Settings{"top_k": "10", "bm25_top_k": "0"})
		if want := []Issue{{"bm25_top_k", "out_of_range"}}; !slices.Equal(issues, want) {
			t.Fatalf("the issues are %+v, want %+v", issues, want)
		}
	})
}

// forced is one note, as the tests expect it.
func forced(field, old, next string, reason ForcedReason) PolicyNote {
	return PolicyNote{Field: field, Old: old, New: next, Reason: reason}
}

// TestApplyProfileForcesWhatItForcesToday is the matrix of the three profiles
// and the settings each one forces. Every row is the catalog's defaults with
// the row's settings written over them; a row shows what the profile makes of
// a value that is not its own, and that a value that is already its own is
// left alone.
func TestApplyProfileForcesWhatItForcesToday(t *testing.T) {
	liteEmbedder := forced("embedder", "rembed", "local", ForcedLiteEmbedder)
	liteRerankOff := forced("rerank_enabled", "on", "off", ForcedLiteRerankOff)
	liteTranslation := func(old string) PolicyNote {
		return forced("query_translation", old, "auto", ForcedLiteTranslation)
	}
	proEmbedder := forced("embedder", "local", "rembed", ForcedProEmbedder)
	proRerankOn := forced("rerank_enabled", "off", "on", ForcedProRerankOn)
	proTranslation := func(old string) PolicyNote {
		return forced("query_translation", old, "auto", ForcedProTranslation)
	}
	proMethod := func(old string) PolicyNote {
		return forced("retrieval_method", old, "hybrid", ForcedProRetrievalMethod)
	}
	proCandidateK := func(old string) PolicyNote {
		return forced("candidate_k", old, "50", ForcedProCandidateK)
	}
	proBM25TopK := func(old string) PolicyNote {
		return forced("bm25_top_k", old, "50", ForcedProBM25TopK)
	}
	customReranker := forced("rerank_type", "aikit", "aikit", ForcedCustomEnglishReranker)

	// The catalog's defaults are lite's, hash embedder included, so pro forces
	// five settings on them; the embedder's note is always the first.
	proRerankType := forced("rerank_type", "aikit", "local_maxsim", ForcedProRerankType)
	// proNotes is the notes of a pro row whose embedder is the default one.
	proNotes := func(rest ...PolicyNote) []PolicyNote {
		return append([]PolicyNote{proEmbedder}, rest...)
	}
	// proOnTheDefaults is what pro forces when the row changes nothing pro
	// reads: the embedder, the reranker, reranking and the two pools.
	proOnTheDefaults := proNotes(proRerankType, proRerankOn, proCandidateK("40"), proBM25TopK("20"))
	// proValues is what those five settings hold once pro has forced them.
	proValues := Settings{"embedder": "rembed", "rerank_type": "local_maxsim", "rerank_enabled": "on", "candidate_k": "50", "bm25_top_k": "50"}
	// proWith is proValues with extra written over it: what a pro row expects
	// its effective settings to hold beyond what the row put in.
	proWith := func(extra Settings) Settings {
		out := maps.Clone(proValues)
		maps.Copy(out, extra)
		return out
	}
	// When the host's pool is already as wide as pro needs, that pool is the
	// one setting of the five pro leaves alone.
	proKeepsCandidateK := Settings{"embedder": "rembed", "rerank_type": "local_maxsim", "rerank_enabled": "on", "bm25_top_k": "50"}
	proKeepsBM25TopK := Settings{"embedder": "rembed", "rerank_type": "local_maxsim", "rerank_enabled": "on", "candidate_k": "50"}

	rows := []struct {
		name   string
		in     Settings // written over the catalog's defaults
		want   []PolicyNote
		forced Settings // what the effective settings hold that the input does not
	}{
		{"lite forces nothing on the defaults",
			Settings{"profile": "lite"}, nil, nil},
		{"lite forces the hash embedder over a neural one",
			Settings{"profile": "lite", "embedder": "rembed"}, []PolicyNote{liteEmbedder}, Settings{"embedder": "local"}},
		{"lite keeps an embedder that is already its own",
			Settings{"profile": "lite", "embedder": "local"}, nil, nil},
		{"lite turns neural reranking off",
			Settings{"profile": "lite", "rerank_enabled": "on"}, []PolicyNote{liteRerankOff}, Settings{"rerank_enabled": "off"}},
		{"lite turns query translation on over off",
			Settings{"profile": "lite", "query_translation": "off"}, []PolicyNote{liteTranslation("off")}, Settings{"query_translation": "auto"}},
		{"lite turns query translation on over on",
			Settings{"profile": "lite", "query_translation": "on"}, []PolicyNote{liteTranslation("on")}, Settings{"query_translation": "auto"}},
		{"lite forces its three settings, in order",
			Settings{"profile": "lite", "embedder": "rembed", "rerank_enabled": "on", "query_translation": "off"},
			[]PolicyNote{liteEmbedder, liteRerankOff, liteTranslation("off")},
			Settings{"embedder": "local", "rerank_enabled": "off", "query_translation": "auto"}},
		{"lite leaves what it does not force",
			Settings{"profile": "lite", "top_k": "10", "candidate_k": "7", "bm25_top_k": "3", "rerank_type": "llm", "retrieval_method": "vector",
				"rerank_model": "bge-reranker-v2-m3", "condense_enabled": "off", "timeout_seconds": "30", "chunk_size": "1200",
				"embed_model": "intfloat/multilingual-e5-base", "min_score": "0.25", "language": "zh"},
			nil, nil},

		{"pro forces five settings on the defaults",
			Settings{"profile": "pro"}, proOnTheDefaults, proWith(nil)},
		{"pro keeps an embedder that is already its own",
			Settings{"profile": "pro", "embedder": "rembed"},
			[]PolicyNote{proRerankType, proRerankOn, proCandidateK("40"), proBM25TopK("20")},
			proWith(nil)},
		{"pro forces its reranker over one the host named",
			Settings{"profile": "pro", "rerank_type": "llm"},
			proNotes(forced("rerank_type", "llm", "local_maxsim", ForcedProRerankType), proRerankOn, proCandidateK("40"), proBM25TopK("20")),
			proWith(nil)},
		{"pro keeps reranking on",
			Settings{"profile": "pro", "rerank_enabled": "on"},
			proNotes(proRerankType, proCandidateK("40"), proBM25TopK("20")),
			proWith(nil)},
		{"pro turns query translation on over off",
			Settings{"profile": "pro", "query_translation": "off"},
			proNotes(proRerankType, proRerankOn, proTranslation("off"), proCandidateK("40"), proBM25TopK("20")),
			proWith(Settings{"query_translation": "auto"})},
		{"pro turns query translation on over on",
			Settings{"profile": "pro", "query_translation": "on"},
			proNotes(proRerankType, proRerankOn, proTranslation("on"), proCandidateK("40"), proBM25TopK("20")),
			proWith(Settings{"query_translation": "auto"})},
		{"pro forces its retrieval method over vector",
			Settings{"profile": "pro", "retrieval_method": "vector"},
			proNotes(proRerankType, proRerankOn, proMethod("vector"), proCandidateK("40"), proBM25TopK("20")),
			proWith(Settings{"retrieval_method": "hybrid"})},
		{"pro forces its retrieval method over bm25",
			Settings{"profile": "pro", "retrieval_method": "bm25"},
			proNotes(proRerankType, proRerankOn, proMethod("bm25"), proCandidateK("40"), proBM25TopK("20")),
			proWith(Settings{"retrieval_method": "hybrid"})},
		{"pro widens a narrow candidate pool",
			Settings{"profile": "pro", "candidate_k": "10"},
			proNotes(proRerankType, proRerankOn, proCandidateK("10"), proBM25TopK("20")),
			proWith(nil)},
		{"pro keeps a candidate pool of exactly its width",
			Settings{"profile": "pro", "candidate_k": "50"},
			proNotes(proRerankType, proRerankOn, proBM25TopK("20")), proKeepsCandidateK},
		{"pro keeps a wider candidate pool",
			Settings{"profile": "pro", "candidate_k": "100"},
			proNotes(proRerankType, proRerankOn, proBM25TopK("20")), proKeepsCandidateK},
		{"pro widens a narrow lexical pool",
			Settings{"profile": "pro", "bm25_top_k": "10"},
			proNotes(proRerankType, proRerankOn, proCandidateK("40"), proBM25TopK("10")),
			proWith(nil)},
		{"pro keeps a lexical pool of exactly its width",
			Settings{"profile": "pro", "bm25_top_k": "50"},
			proNotes(proRerankType, proRerankOn, proCandidateK("40")), proKeepsBM25TopK},
		{"pro keeps a wider lexical pool",
			Settings{"profile": "pro", "bm25_top_k": "80"},
			proNotes(proRerankType, proRerankOn, proCandidateK("40")), proKeepsBM25TopK},
		{"pro leaves top_k alone",
			Settings{"profile": "pro", "top_k": "10"}, proOnTheDefaults, proWith(nil)},
		{"pro forces its seven settings, in order",
			Settings{"profile": "pro", "embedder": "local", "rerank_type": "cross_encoder", "query_translation": "off", "retrieval_method": "bm25",
				"candidate_k": "10", "bm25_top_k": "10", "top_k": "10"},
			proNotes(forced("rerank_type", "cross_encoder", "local_maxsim", ForcedProRerankType), proRerankOn,
				proTranslation("off"), proMethod("bm25"), proCandidateK("10"), proBM25TopK("10")),
			proWith(Settings{"query_translation": "auto", "retrieval_method": "hybrid"})},

		{"custom forces nothing",
			Settings{"profile": "custom"}, nil, nil},
		{"custom keeps every choice",
			Settings{"profile": "custom", "embedder": "rembed", "rerank_enabled": "on", "rerank_type": "cross_encoder", "query_translation": "off",
				"retrieval_method": "vector", "candidate_k": "10", "bm25_top_k": "10"},
			nil, nil},
		{"custom flags the English reranker and changes nothing",
			Settings{"profile": "custom", "rerank_enabled": "on"}, []PolicyNote{customReranker}, nil},
		{"custom does not flag another reranker",
			Settings{"profile": "custom", "rerank_enabled": "on", "rerank_type": "llm"}, nil, nil},
		{"a profile that is none of the three forces nothing",
			Settings{"profile": "turbo", "rerank_enabled": "on"}, nil, nil},
	}

	met := make(map[ForcedReason]bool)
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			in := withSettings(t, row.in)
			before := maps.Clone(in)
			effective, got := ApplyProfile(in)
			if !slices.Equal(got, row.want) {
				t.Fatalf("the forced notes are %+v, want %+v", got, row.want)
			}
			want := withSettings(t, row.in)
			maps.Copy(want, row.forced)
			if !maps.Equal(effective, want) {
				t.Fatalf("the effective settings are\n %v\n want the input with what the profile forced:\n %v", effective, want)
			}
			if !maps.Equal(in, before) {
				t.Errorf("ApplyProfile changed its input:\n %v", in)
			}
			for _, note := range got {
				met[note.Reason] = true
			}
		})
	}

	// The matrix is only a matrix of the rules if it has forced every one.
	for _, reason := range ForcedReasons() {
		if !met[reason] {
			t.Errorf("no row of the matrix forced %s", reason)
		}
	}

	t.Run("an absent profile is lite", func(t *testing.T) {
		in := catalogDefaults(t)
		delete(in, "profile")
		in["rerank_enabled"] = "on"
		effective, got := ApplyProfile(in)
		if want := []PolicyNote{liteRerankOff}; !slices.Equal(got, want) {
			t.Fatalf("the forced notes are %+v, want %+v", got, want)
		}
		if effective["profile"] != "lite" || effective["rerank_enabled"] != "off" {
			t.Errorf("the effective settings have profile %q and rerank_enabled %q, want lite and off", effective["profile"], effective["rerank_enabled"])
		}
	})

	t.Run("a key that is not a setting is carried as it is", func(t *testing.T) {
		in := catalogDefaults(t)
		in["frobnicate"] = "1"
		effective, got := ApplyProfile(in)
		if len(got) != 0 || effective["frobnicate"] != "1" {
			t.Errorf("the effective settings carry frobnicate %q with the notes %+v, want it carried and nothing forced", effective["frobnicate"], got)
		}
	})
}

func TestOptionsFromSettingsRoundTrip(t *testing.T) {
	// Every key at a value that is not its default, no two numbers alike, so
	// that a key read into the wrong field cannot pass unnoticed.
	full := Settings{
		"profile": "custom", "embedder": "rembed", "embed_model": "intfloat/multilingual-e5-base",
		"rerank_enabled": "on", "rerank_type": "cross_encoder", "rerank_top_n": "12",
		"rerank_model": "bge-reranker-v2-m3", "rerank_model_dir": "/models/bge",
		"agent": "deep", "timeout_seconds": "30", "max_iterations": "7", "language": "zh",
		"chunk_size": "1200", "chunk_overlap": "150", "section_size": "800", "chunk_strategy": "fixed", "exclude_hidden": "on",
		"top_k": "10", "candidate_k": "60", "retrieval_method": "vector", "bm25_top_k": "33",
		"hybrid_vector_weight": "0.35", "rrf_k": "17", "bm25_k1": "1.25", "bm25_b": "0.6", "min_score": "0.2",
		"context_expand": "2", "context_char_budget": "8000", "context_max_chunk_chars": "2000",
		"kb_language": "zh", "query_translation": "off", "query_transform": "hyde", "multi_query_count": "3", "condense_enabled": "off",
		"intent_mode": "deep_rag",
	}

	t.Run("the catalog's defaults are the engine's defaults", func(t *testing.T) {
		profile, index, query, issues := OptionsFromSettings(catalogDefaults(t))
		if len(issues) != 0 {
			t.Fatalf("the catalog's defaults convert with the issues %+v, want none", issues)
		}
		if profile != ProfileLite {
			t.Errorf("the profile of the catalog's defaults is %q, want lite", profile)
		}
		wantIndex := IndexOptions{
			Profile:  ProfileLite,
			Embedder: "local",
			Ingest:   &IngestOptions{ChunkSize: defaultChunkSize, ChunkOverlap: Int(defaultChunkOverlap), SectionSize: defaultSectionSize, ChunkStrategy: "auto"},
		}
		if !reflect.DeepEqual(index, wantIndex) {
			t.Errorf("the index options of the catalog's defaults are\n %+v\n want\n %+v", index, wantIndex)
		}
		if !sameOptions(query, queryDefaults) {
			t.Errorf("the query options of the catalog's defaults are\n %+v\n want the defaults:\n %+v", query, queryDefaults)
		}
	})

	t.Run("every key lands in the option of the same meaning", func(t *testing.T) {
		profile, index, query, issues := OptionsFromSettings(full)
		if len(issues) != 0 {
			t.Fatalf("a valid settings map converts with the issues %+v, want none", issues)
		}
		if profile != ProfileCustom {
			t.Errorf("the profile is %q, want custom", profile)
		}
		wantIndex := IndexOptions{
			Profile:    ProfileCustom,
			Embedder:   "rembed",
			EmbedModel: "intfloat/multilingual-e5-base",
			Ingest:     &IngestOptions{ChunkSize: 1200, ChunkOverlap: Int(150), SectionSize: 800, ChunkStrategy: "fixed", ExcludeHidden: true},
		}
		if !reflect.DeepEqual(index, wantIndex) {
			t.Errorf("the index options are\n %+v\n want\n %+v", index, wantIndex)
		}
		wantQuery := QueryOptions{
			TopK: 10, CandidateK: 60, BM25TopK: 33, RetrievalMethod: "vector",
			HybridVectorWeight: Float(0.35), RRFK: 17, BM25K1: Float(1.25), BM25B: Float(0.6), MinScore: 0.2,
			ContextExpand: 2, ContextCharBudget: 8000, ContextMaxChunkChars: 2000,
			RerankEnabled: true, RerankType: "cross_encoder", RerankTopN: 12,
			RerankModel: "bge-reranker-v2-m3", RerankModelDir: "/models/bge",
			KBLanguage: "zh", QueryTranslation: "off", QueryTransform: "hyde", MultiQueryCount: 3,
			CondenseEnabled: Bool(false),
			IntentMode:      IntentDeepRAG, Language: LangZh, Agent: AgentDeep,
			MaxToolRounds: 7, Timeout: 30 * time.Second,
		}
		if !sameOptions(query, wantQuery) {
			t.Errorf("the query options are\n %+v\n want\n %+v", query, wantQuery)
		}
		// A provider and a secret never come from settings, and the tag of
		// the folder and the denied paths are the host's.
		if query.RerankBaseURL != "" || query.RerankAPIKey != "" || query.FSDeny != nil || index.SourceTag != "" {
			t.Errorf("the options carry what settings never hold: base URL %q, key %q, denied %v, tag %q",
				query.RerankBaseURL, query.RerankAPIKey, query.FSDeny, index.SourceTag)
		}
	})

	t.Run("what comes out goes back", func(t *testing.T) {
		// Under custom, which forces nothing, the settings that went round
		// the typed form come back as they went in.
		effective, notes := ApplyProfile(full)
		if len(notes) != 0 {
			t.Fatalf("custom forced %+v, want nothing", notes)
		}
		if !maps.Equal(effective, full) {
			t.Fatalf("the settings that went round the typed form come back as\n %v\n want themselves:\n %v", effective, full)
		}
	})

	t.Run("a 0 is kept, and an absent key is the default", func(t *testing.T) {
		// Ruling 14, which supersedes P69: the four settings whose range
		// includes 0 are pointers in the typed form, so a 0 goes round as 0
		// and only an absent key reads as the default.
		zeroKeys := []string{"chunk_overlap", "hybrid_vector_weight", "bm25_k1", "bm25_b"}
		zeros := Settings{}
		for _, key := range zeroKeys {
			zeros[key] = "0"
		}
		in := withSettings(t, zeros)
		_, index, query, issues := OptionsFromSettings(in)
		if len(issues) != 0 {
			t.Fatalf("a 0 for each of %v converts with the issues %+v, want none: 0 is inside every range", zeroKeys, issues)
		}
		if index.Ingest == nil || index.Ingest.ChunkOverlap == nil || *index.Ingest.ChunkOverlap != 0 {
			t.Errorf("a chunk_overlap of 0 converts to %+v, want a pointer to 0", index.Ingest)
		}
		if query.HybridVectorWeight == nil || *query.HybridVectorWeight != 0 ||
			query.BM25K1 == nil || *query.BM25K1 != 0 ||
			query.BM25B == nil || *query.BM25B != 0 {
			t.Errorf("a 0 converts to hybrid_vector_weight %v, bm25_k1 %v and bm25_b %v, want a pointer to 0 for each", query.HybridVectorWeight, query.BM25K1, query.BM25B)
		}
		effective, _ := ApplyProfile(in)
		for _, key := range zeroKeys {
			if effective[key] != "0" {
				t.Errorf("the effective settings hold %s %q, want the 0 that went in", key, effective[key])
			}
		}

		// An absent key is a nil pointer in the query options, which resolves
		// to the default; the ingest options come back with it filled.
		absent := Settings{}
		for key, value := range catalogDefaults(t) {
			if !slices.Contains(zeroKeys, key) {
				absent[key] = value
			}
		}
		_, index, query, issues = OptionsFromSettings(absent)
		if len(issues) != 0 {
			t.Fatalf("settings without %v convert with the issues %+v, want none: an absent key is the default", zeroKeys, issues)
		}
		if index.Ingest == nil || index.Ingest.ChunkOverlap == nil || *index.Ingest.ChunkOverlap != defaultChunkOverlap {
			t.Errorf("an absent chunk_overlap converts to %+v, want the default %d", index.Ingest, defaultChunkOverlap)
		}
		if query.HybridVectorWeight != nil || query.BM25K1 != nil || query.BM25B != nil {
			t.Errorf("absent keys convert to hybrid_vector_weight %v, bm25_k1 %v and bm25_b %v, want nil for each", query.HybridVectorWeight, query.BM25K1, query.BM25B)
		}
		effective, _ = ApplyProfile(absent)
		for key, want := range map[string]string{"chunk_overlap": "200", "hybrid_vector_weight": "0.5", "bm25_k1": "1.5", "bm25_b": "0.75"} {
			if effective[key] != want {
				t.Errorf("the effective settings hold %s %q for an absent key, want the default %q", key, effective[key], want)
			}
		}
	})

	t.Run("an absent key is the default, and an invalid value is reported", func(t *testing.T) {
		in := Settings{"profile": "pro", "top_k": "abc", "retrieval_method": "fuzzy", "rerank_enabled": "maybe", "nope": "1"}
		profile, index, query, issues := OptionsFromSettings(in)
		// In the catalog's order: rerank_enabled is its fourth row, top_k its
		// eighteenth and retrieval_method its twentieth; nope is not in it.
		want := []Issue{
			{"rerank_enabled", "not_a_bool"}, {"top_k", "not_an_integer"}, {"retrieval_method", "not_an_option"}, {"nope", "unknown_field"},
		}
		if !slices.Equal(issues, want) {
			t.Fatalf("the issues are %+v, want %+v", issues, want)
		}
		if profile != ProfilePro || index.Profile != ProfilePro {
			t.Errorf("the profile is %q in the result and %q in the index options, want pro in both", profile, index.Profile)
		}
		if index.Embedder != "" || index.EmbedModel != "" {
			t.Errorf("an absent embedder and embed_model convert to %q and %q, want both empty: the profile's own", index.Embedder, index.EmbedModel)
		}
		if want := (&IngestOptions{ChunkSize: defaultChunkSize, ChunkOverlap: Int(defaultChunkOverlap), SectionSize: defaultSectionSize, ChunkStrategy: "auto"}); !reflect.DeepEqual(index.Ingest, want) {
			t.Errorf("the ingest options are %+v, want the defaults %+v", index.Ingest, want)
		}
		// The query options come back as written: every absent key is a zero
		// field, which reads as the default, and condense alone is on.
		wantQuery := QueryOptions{RetrievalMethod: "fuzzy", CondenseEnabled: Bool(true)}
		if !sameOptions(query, wantQuery) {
			t.Errorf("the query options are\n %+v\n want the zero options, with the retrieval method as it was written:\n %+v", query, wantQuery)
		}
		if _, resolved, _ := ApplyProfileOptions(index, query); resolved.TopK != 6 || resolved.RetrievalMethod != RetrievalHybrid {
			t.Errorf("once resolved the options run with top_k %d and retrieval method %q, want the default 6 and the method pro forces", resolved.TopK, resolved.RetrievalMethod)
		}

		// Nothing at all is the defaults too.
		profile, index, query, issues = OptionsFromSettings(nil)
		wantQuery = QueryOptions{CondenseEnabled: Bool(true)}
		if len(issues) != 0 || profile != ProfileLite || index.Profile != ProfileLite || index.Embedder != "" || !sameOptions(query, wantQuery) {
			t.Errorf("no settings convert to profile %q, index %+v, query %+v and issues %+v, want lite, an empty embedder and the zero query options",
				profile, index, query, issues)
		}
		if !reflect.DeepEqual(index.Ingest, &IngestOptions{ChunkSize: defaultChunkSize, ChunkOverlap: Int(defaultChunkOverlap), SectionSize: defaultSectionSize, ChunkStrategy: "auto"}) {
			t.Errorf("no settings convert to the ingest options %+v, want the defaults", index.Ingest)
		}
		if _, resolved, _ := ApplyProfileOptions(index, query); !sameOptions(resolved, queryDefaults) {
			t.Errorf("no settings resolve to\n %+v\n want the defaults:\n %+v", resolved, queryDefaults)
		}
	})
}
