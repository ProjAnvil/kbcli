package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
)

// TestApplyProfileNotesKeepTheirSentences pins what the TUI shows for a forced
// change: field for field, the note the settings screen had before the rules
// moved to the engine, down to the words of its sentence.
func TestApplyProfileNotesKeepTheirSentences(t *testing.T) {
	// customFlag is a remark, not a change: Old and New are the same value.
	customFlag := PolicyNote{Field: "rerank_type", Old: RerankAikit, New: RerankAikit, Reason: "custom profile keeps this combination; the bundled reranker is English-only"}

	rows := []struct {
		name string
		set  func(*Config)
		want []PolicyNote
		// again is what a second ApplyProfile reports. A profile has nothing
		// left to force by then; the custom flag reports no change, so it
		// stands, on every call, as it always has.
		again []PolicyNote
	}{
		{
			name: "lite explains its three forced settings",
			set: func(c *Config) {
				c.Profile = ProfileLite
				c.Embedder = ProviderRembed
				c.RerankEnabled = true
				c.QueryTranslation = QueryTranslationOff
			},
			want: []PolicyNote{
				{Field: "embedder", Old: ProviderRembed, New: ProviderLocal, Reason: "lite profile uses the dependency-free hash embedder and downloads nothing"},
				{Field: "rerank_enabled", Old: "on", New: "off", Reason: "lite profile has no model, so neural reranking is unavailable"},
				{Field: "query_translation", Old: QueryTranslationOff, New: QueryTranslationAuto, Reason: "lite profile uses query translation for lexical cross-language recall"},
			},
		},
		{
			name: "pro explains its seven forced settings",
			set: func(c *Config) {
				c.Profile = ProfilePro
				c.Embedder = ProviderLocal
				c.RerankType = RerankAikit
				c.RerankEnabled = false
				c.QueryTranslation = QueryTranslationOff
				c.RetrievalMethod = RetrievalVector
				c.CandidateK = 10
				c.BM25TopK = 10
			},
			want: []PolicyNote{
				{Field: "embedder", Old: ProviderLocal, New: ProviderRembed, Reason: "pro profile needs in-process multilingual embeddings"},
				{Field: "rerank_type", Old: RerankAikit, New: RerankLocalMaxSim, Reason: "pro profile reranks with the same tokenizer-level model"},
				{Field: "rerank_enabled", Old: "off", New: "on", Reason: "pro profile keeps local token-level reranking"},
				{Field: "query_translation", Old: QueryTranslationOff, New: QueryTranslationAuto, Reason: "pro profile translates queries for the lexical lane"},
				{Field: "retrieval_method", Old: RetrievalVector, New: RetrievalHybrid, Reason: "pro profile needs dense recall plus literal BM25"},
				{Field: "candidate_k", Old: "10", New: "50", Reason: "token-level reranking needs a wider candidate pool"},
				{Field: "bm25_top_k", Old: "10", New: "50", Reason: "pro profile needs a wider lexical pool"},
			},
		},
		{
			name: "custom explains the one combination it keeps",
			set: func(c *Config) {
				c.Profile = ProfileCustom
				c.RerankEnabled = true
			},
			want:  []PolicyNote{customFlag},
			again: []PolicyNote{customFlag},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			cfg := Default()
			row.set(cfg)
			got := cfg.ApplyProfile()
			if !slices.Equal(got, row.want) {
				t.Fatalf("the notes are\n %+v\n want\n %+v", got, row.want)
			}
			if !slices.Equal(cfg.PolicyNotes, got) {
				t.Errorf("ApplyProfile returned %+v and left %+v on the config, want the same notes", got, cfg.PolicyNotes)
			}
			if again := cfg.ApplyProfile(); !slices.Equal(again, row.again) {
				t.Errorf("a second ApplyProfile reports %+v, want %+v", again, row.again)
			}
		})
	}

	// Every reason the engine can report has a sentence, and no more: a rule
	// added to the engine without a sentence would show the TUI an empty one.
	if got, want := len(policyReasons), len(engine.ForcedReasons()); got != want {
		t.Fatalf("the table has %d sentences for %d forced reasons", got, want)
	}
	for _, reason := range engine.ForcedReasons() {
		sentence := policyReasons[reason]
		if sentence == "" {
			t.Errorf("%s has no sentence", reason)
			continue
		}
		used := false
		for _, row := range rows {
			for _, note := range row.want {
				if note.Reason == sentence {
					used = true
				}
			}
		}
		if !used {
			t.Errorf("the sentence of %s is %q, which no row above expects: it is not one of today's", reason, sentence)
		}
	}
}

// kindName is how the engine's catalog spells a FieldKind, stated here and
// not read from the code under test.
func kindName(kind FieldKind) string {
	switch kind {
	case FieldInt:
		return "int"
	case FieldFloat:
		return "float"
	case FieldBool:
		return "bool"
	case FieldEnum:
		return "enum"
	case FieldString:
		return "string"
	}
	return fmt.Sprintf("FieldKind(%d)", int(kind))
}

// TestFieldCatalogAgreesWithEngineCatalog pins the two halves of the settings
// catalog: for every field the engine backs, the screen's kind, range, step,
// options and index flag are the engine's. intent_mode alone is the engine's
// list without deep_rag, which config.Validate refuses for the TUI.
func TestFieldCatalogAgreesWithEngineCatalog(t *testing.T) {
	catalog := make(map[string]engine.SettingSpec, 64)
	for _, spec := range engine.SettingCatalog() {
		catalog[spec.Key] = spec
	}

	backed := 0
	for _, f := range fieldCatalog {
		spec, ok := catalog[f.Key]
		if !ok {
			continue
		}
		backed++
		if got := kindName(f.Kind); got != string(spec.Kind) {
			t.Errorf("%s is a %s on the screen and a %s in the engine", f.Key, got, spec.Kind)
		}
		if f.Min != spec.Min || f.Max != spec.Max || f.Step != spec.Step {
			t.Errorf("%s is %g..%g step %g on the screen and %g..%g step %g in the engine", f.Key, f.Min, f.Max, f.Step, spec.Min, spec.Max, spec.Step)
		}
		if f.IndexAffect != spec.IndexAffecting {
			t.Errorf("%s is index-affecting %t on the screen and %t in the engine", f.Key, f.IndexAffect, spec.IndexAffecting)
		}
		want := slices.Clone(spec.Options)
		if f.Key == "intent_mode" {
			want = slices.DeleteFunc(want, func(option string) bool { return option == string(engine.IntentDeepRAG) })
		}
		if !slices.Equal(f.Options, want) {
			t.Errorf("%s offers %v on the screen and %v in the engine", f.Key, f.Options, want)
		}
	}

	// 33 of the 52 fields are the engine's: the other 19 are the provider and
	// secret fields, the index file, the reranker's path and the session memory.
	if want := 33; backed != want {
		t.Errorf("%d fields of the catalog are engine-backed, want %d", backed, want)
	}

	// What the engine lists and the screen does not show.
	var hidden []string
	for _, spec := range engine.SettingCatalog() {
		if _, ok := FieldByKey(spec.Key); !ok {
			hidden = append(hidden, spec.Key)
		}
	}
	slices.Sort(hidden)
	if want := []string{"exclude_hidden", "rerank_model_dir"}; !slices.Equal(hidden, want) {
		t.Errorf("the engine lists %v, which the screen does not show; want %v", hidden, want)
	}
}

// ruledFields are the seven settings a profile's rules cover: the ones
// ApplyProfile stores.
type ruledFields struct {
	embedder      string
	rerankEnabled bool
	rerankType    string
	translation   string
	method        string
	candidateK    int
	bm25TopK      int
}

func ruledOf(c *Config) ruledFields {
	return ruledFields{c.Embedder, c.RerankEnabled, c.RerankType, c.QueryTranslation, c.RetrievalMethod, c.CandidateK, c.BM25TopK}
}

func (r ruledFields) String() string {
	return fmt.Sprintf("embedder %q, rerank %t with %s, translation %q, method %q, pools %d and %d",
		r.embedder, r.rerankEnabled, r.rerankType, r.translation, r.method, r.candidateK, r.bm25TopK)
}

// leftByProfile is what each profile leaves in the seven fields when they were
// all empty or zero: what it forces, and the setting's default where it forces
// nothing, which is every field under custom.
var leftByProfile = map[string]ruledFields{
	ProfileLite:   {ProviderLocal, false, RerankAikit, QueryTranslationAuto, RetrievalHybrid, 40, 20},
	ProfilePro:    {ProviderRembed, true, RerankLocalMaxSim, QueryTranslationAuto, RetrievalHybrid, 50, 50},
	ProfileCustom: {ProviderLocal, false, RerankAikit, QueryTranslationAuto, RetrievalHybrid, 40, 20},
}

// TestLoadStoresWhatTheProfileMakesOfAnEmptyField is the file that stopped
// loading when the rules moved to the engine (ruling P88): a profile with an
// empty retrieval_method. v0.4.1 loaded profile pro this way, because pro's
// rule stored hybrid before Validate ran. The engine reads the empty value as
// the default, so ApplyProfile must store what the profile made of it. Under
// lite and custom no rule reaches the method, and the default is stored all
// the same: a zero value is replaced by its default on load.
func TestLoadStoresWhatTheProfileMakesOfAnEmptyField(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{ProfileLite, ProfilePro, ProfileCustom} {
		data := "profile: " + profile + "\nretrieval_method: \"\"\n"
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load()
		if err != nil {
			t.Errorf("Load of a file holding\n%s returned %v, want no error", data, err)
			continue
		}
		if cfg.Profile != profile || cfg.RetrievalMethod != RetrievalHybrid {
			t.Errorf("Load of a file holding\n%s stored profile %q and retrieval_method %q, want %q and %q", data, cfg.Profile, cfg.RetrievalMethod, profile, RetrievalHybrid)
		}
	}
}

// TestApplyProfileStoresEveryRuledFieldOnAHandBuiltConfig pins ruling P88 on
// a configuration nothing defaulted in: ApplyProfile stores what the profile
// made of each of the seven fields its rules cover, whether or not a change
// was noted. The notes are the engine's for the same empty input, as ruling
// P72 made them: the default an empty value reads as is what a note names as
// Old. No other setting moves, and a second call reports nothing more.
func TestApplyProfileStoresEveryRuledFieldOnAHandBuiltConfig(t *testing.T) {
	notesByProfile := map[string][]PolicyNote{
		ProfileLite: nil,
		ProfilePro: {
			{Field: "rerank_type", Old: RerankAikit, New: RerankLocalMaxSim, Reason: "pro profile reranks with the same tokenizer-level model"},
			{Field: "rerank_enabled", Old: "off", New: "on", Reason: "pro profile keeps local token-level reranking"},
			{Field: "candidate_k", Old: "40", New: "50", Reason: "token-level reranking needs a wider candidate pool"},
			{Field: "bm25_top_k", Old: "20", New: "50", Reason: "pro profile needs a wider lexical pool"},
		},
		ProfileCustom: nil,
	}
	for _, profile := range []string{ProfileLite, ProfilePro, ProfileCustom} {
		want, wantNotes := leftByProfile[profile], notesByProfile[profile]
		t.Run(profile, func(t *testing.T) {
			cfg := &Config{Profile: profile, BM25K1: 0, BM25B: 0, HybridVectorWeight: 0}
			if got := cfg.ApplyProfile(); !slices.Equal(got, wantNotes) {
				t.Errorf("the notes are %+v, want %+v: the engine's for the same empty input", got, wantNotes)
			}
			if got := ruledOf(cfg); got != want {
				t.Errorf("after ApplyProfile the config holds %s, want %s", got, want)
			}
			if cfg.TopK != 0 || cfg.BM25K1 != 0 || cfg.BM25B != 0 || cfg.HybridVectorWeight != 0 {
				t.Errorf("ApplyProfile left top_k %d and the floats %g, %g and %g, want 0: no profile rule covers them",
					cfg.TopK, cfg.BM25K1, cfg.BM25B, cfg.HybridVectorWeight)
			}
			if again := cfg.ApplyProfile(); len(again) != 0 {
				t.Errorf("a second ApplyProfile reports %+v, want nothing: the first stored everything", again)
			}
			if got := ruledOf(cfg); got != want {
				t.Errorf("after a second ApplyProfile the config holds %s, want %s", got, want)
			}
		})
	}
}

// TestApplyProfileLeavesAConfigWithAnEmptyRuledFieldValid is the same ruling
// one field at a time, in an otherwise defaulted configuration: whichever of
// the six fields that can be empty or zero was left so, ApplyProfile stores
// what the profile made of it, and Validate accepts the config. Before, the
// field stayed empty where no rule reached it, and Validate refused the
// configuration.
func TestApplyProfileLeavesAConfigWithAnEmptyRuledFieldValid(t *testing.T) {
	empties := []struct {
		name string
		set  func(*Config)
	}{
		{"an empty embedder", func(c *Config) { c.Embedder = "" }},
		{"an empty rerank type", func(c *Config) { c.RerankType = "" }},
		{"an empty query translation", func(c *Config) { c.QueryTranslation = "" }},
		{"an empty retrieval method", func(c *Config) { c.RetrievalMethod = "" }},
		{"a zero candidate pool", func(c *Config) { c.CandidateK = 0 }},
		{"a zero lexical pool", func(c *Config) { c.BM25TopK = 0 }},
	}
	for _, profile := range []string{ProfileLite, ProfilePro, ProfileCustom} {
		want := leftByProfile[profile]
		for _, empty := range empties {
			t.Run(profile+" with "+empty.name, func(t *testing.T) {
				cfg := Default()
				cfg.Profile = profile
				empty.set(cfg)
				cfg.ApplyProfile()
				if got := ruledOf(cfg); got != want {
					t.Errorf("after ApplyProfile the config holds %s, want %s", got, want)
				}
				if err := cfg.Validate(); err != nil {
					t.Errorf("Validate after ApplyProfile returned %v, want no error: the config a profile leaves is one it accepts", err)
				}
			})
		}
	}
}
