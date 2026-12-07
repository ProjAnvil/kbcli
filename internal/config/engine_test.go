package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// ruledFields are the seven settings a profile's rules cover.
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

// forcedByProfile is what each profile leaves in the seven fields when they
// were all empty or zero (ruling P88, refined): what its rules force, stored,
// and every other field as it was.
var forcedByProfile = map[string]ruledFields{
	ProfileLite:   {ProviderLocal, false, "", QueryTranslationAuto, "", 0, 0},
	ProfilePro:    {ProviderRembed, true, RerankLocalMaxSim, QueryTranslationAuto, RetrievalHybrid, 50, 50},
	ProfileCustom: {},
}

// forceProbes asks the engine whether a profile's rules force a field: they do
// when they change at least one value the host could give it. Each probe names
// a value no default and no profile forces, so a change is the profile's.
var forceProbes = map[string]func(profile string) bool{
	"embedder": func(p string) bool {
		for _, named := range []string{ProviderLocal, ProviderRembed, ProviderRemote} {
			index, _, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p), Embedder: named}, engine.QueryOptions{})
			if index.Embedder != named {
				return true
			}
		}
		return false
	},
	"rerank_enabled": func(p string) bool {
		for _, on := range []bool{false, true} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{RerankEnabled: on})
			if query.RerankEnabled != on {
				return true
			}
		}
		return false
	},
	"rerank_type": func(p string) bool {
		for _, named := range []string{RerankAikit, RerankLLM, RerankCrossEncoder} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{RerankType: named})
			if query.RerankType != named {
				return true
			}
		}
		return false
	},
	"query_translation": func(p string) bool {
		for _, named := range []string{QueryTranslationOn, QueryTranslationOff} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{QueryTranslation: named})
			if query.QueryTranslation != named {
				return true
			}
		}
		return false
	},
	"retrieval_method": func(p string) bool {
		for _, named := range []string{RetrievalVector, RetrievalBM25} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{RetrievalMethod: named})
			if query.RetrievalMethod != named {
				return true
			}
		}
		return false
	},
	"candidate_k": func(p string) bool {
		for _, size := range []int{10, 100} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{CandidateK: size})
			if query.CandidateK != size {
				return true
			}
		}
		return false
	},
	"bm25_top_k": func(p string) bool {
		for _, size := range []int{10, 80} {
			_, query, _ := engine.ApplyProfileOptions(engine.IndexOptions{Profile: engine.Profile(p)}, engine.QueryOptions{BM25TopK: size})
			if query.BM25TopK != size {
				return true
			}
		}
		return false
	},
}

// fieldsForcedByEngine names the fields the engine's rules force under
// profile, each asked of the engine itself.
func fieldsForcedByEngine(profile string) []string {
	var forced []string
	for _, field := range []string{"embedder", "rerank_enabled", "query_translation", "rerank_type", "retrieval_method", "candidate_k", "bm25_top_k"} {
		if forceProbes[field](profile) {
			forced = append(forced, field)
		}
	}
	return forced
}

// TestForcedFieldsMatchTheEngine pins the table ApplyProfile writes back from:
// it names exactly the fields each profile's rules force, as the engine
// applies them, and nothing more. The lists are today's, as the owner gave
// them with the refinement of ruling P88.
func TestForcedFieldsMatchTheEngine(t *testing.T) {
	want := map[string][]string{
		ProfileLite:   {"embedder", "rerank_enabled", "query_translation"},
		ProfilePro:    {"embedder", "rerank_type", "rerank_enabled", "query_translation", "retrieval_method", "candidate_k", "bm25_top_k"},
		ProfileCustom: nil,
	}
	for _, profile := range []string{ProfileLite, ProfilePro, ProfileCustom} {
		t.Run(profile, func(t *testing.T) {
			if got := forcedFields[profile]; !slices.Equal(got, want[profile]) {
				t.Errorf("the table lists %v as forced, want %v", got, want[profile])
			}
			// The probes answer a set; the order is the table's business alone.
			got, inRuleOrder := fieldsForcedByEngine(profile), slices.Clone(want[profile])
			slices.Sort(got)
			slices.Sort(inRuleOrder)
			if !slices.Equal(got, inRuleOrder) {
				t.Errorf("the engine's rules force %v, want %v: the probes must see what the table says", got, want[profile])
			}
		})
	}
	if _, ok := forcedFields["turbo"]; ok {
		t.Errorf("the table lists a profile that is none of the three")
	}
}

// TestLoadOfAnEmptyRetrievalMethodFollowsTheProfile is the file of ruling P88,
// a profile with an empty retrieval_method, as today's behaviour loads it.
// v0.4.1 loaded profile pro this way, because pro's rule stores hybrid before
// Validate runs: pro's rules force the method, so ApplyProfile stores what they
// made of the empty value. Lite and custom force nothing on the method, so it
// stays empty, and Validate refuses the file as it always did.
func TestLoadOfAnEmptyRetrievalMethodFollowsTheProfile(t *testing.T) {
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
		t.Run(profile, func(t *testing.T) {
			cfg, err := Load()
			if profile != ProfilePro {
				if err == nil {
					t.Fatalf("Load of a file holding\n%s returned a configuration with retrieval_method %q, want the validation error: %s forces nothing on the method", data, cfg.RetrievalMethod, profile)
				}
				if !strings.Contains(err.Error(), "retrieval_method") {
					t.Errorf("Load returned %v, want the error that names the empty retrieval_method", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load of a file holding\n%s returned %v, want no error: pro's rules force the method", data, err)
			}
			if cfg.Profile != ProfilePro || cfg.RetrievalMethod != RetrievalHybrid {
				t.Errorf("Load stored profile %q and retrieval_method %q, want pro and hybrid", cfg.Profile, cfg.RetrievalMethod)
			}
		})
	}
}

// TestApplyProfileStoresWhatAProfileForcesOnAHandBuiltConfig pins the
// refinement of ruling P88 on a configuration nothing defaulted in: ApplyProfile
// stores what the profile made of each field its rules force, whether or not a
// change was noted, and leaves every other field as it was, an empty embedder
// under custom included. The notes are the engine's for the same empty input,
// as ruling P72 made them. No other setting moves, and a second call reports
// nothing more.
func TestApplyProfileStoresWhatAProfileForcesOnAHandBuiltConfig(t *testing.T) {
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
		want, wantNotes := forcedByProfile[profile], notesByProfile[profile]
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
				t.Errorf("a second ApplyProfile reports %+v, want nothing: the first stored everything the profile forces", again)
			}
			if got := ruledOf(cfg); got != want {
				t.Errorf("after a second ApplyProfile the config holds %s, want %s", got, want)
			}
		})
	}
}

// TestApplyProfileStoresAForcedFieldLeftEmptyAndLeavesTheOthers is the same
// rule one field at a time, in an otherwise defaulted configuration. A field
// the profile's rules force is stored, with what they made of the empty value,
// and Validate accepts the configuration. A field they do not force stays
// empty, and Validate refuses it, as it always did before P88 went further
// than today's behaviour.
func TestApplyProfileStoresAForcedFieldLeftEmptyAndLeavesTheOthers(t *testing.T) {
	empties := []struct {
		name string
		set  func(*Config)
		key  string // as Validate names it
	}{
		{"an empty embedder", func(c *Config) { c.Embedder = "" }, "embedder"},
		{"an empty rerank type", func(c *Config) { c.RerankType = "" }, "rerank_type"},
		{"an empty query translation", func(c *Config) { c.QueryTranslation = "" }, "query_translation"},
		{"an empty retrieval method", func(c *Config) { c.RetrievalMethod = "" }, "retrieval_method"},
		{"a zero candidate pool", func(c *Config) { c.CandidateK = 0 }, "candidate_k"},
		{"a zero lexical pool", func(c *Config) { c.BM25TopK = 0 }, "bm25_top_k"},
	}
	for _, profile := range []string{ProfileLite, ProfilePro, ProfileCustom} {
		forced := fieldsForcedByEngine(profile)
		for _, empty := range empties {
			t.Run(profile+" with "+empty.name, func(t *testing.T) {
				cfg := Default()
				cfg.Profile = profile
				empty.set(cfg)
				cfg.ApplyProfile()
				err := cfg.Validate()
				if !slices.Contains(forced, empty.key) {
					// Left as it was: the engine was told of an empty field and
					// nothing came back for it.
					if got, want := ruledOf(cfg), ruledOf(func() *Config {
						base := Default()
						base.Profile = profile
						empty.set(base)
						return base
					}()); got != want {
						t.Errorf("after ApplyProfile the config holds %s, want %s: %s forces nothing on %s", got, want, profile, empty.key)
					}
					if err == nil {
						t.Fatalf("Validate accepted a configuration whose %s is empty, want the refusal it always gave: %s forces nothing on it", empty.key, profile)
					}
					if !strings.Contains(err.Error(), empty.key) {
						t.Errorf("Validate returned %v, want an error that names %s", err, empty.key)
					}
					return
				}
				// Stored: every field the profile forces holds what it made of the
				// empty or defaulted input, and the rest their defaults.
				want, made := ruledOf(Default()), forcedByProfile[profile]
				for _, field := range forced {
					switch field {
					case "embedder":
						want.embedder = made.embedder
					case "rerank_enabled":
						want.rerankEnabled = made.rerankEnabled
					case "rerank_type":
						want.rerankType = made.rerankType
					case "query_translation":
						want.translation = made.translation
					case "retrieval_method":
						want.method = made.method
					case "candidate_k":
						want.candidateK = made.candidateK
					case "bm25_top_k":
						want.bm25TopK = made.bm25TopK
					}
				}
				if got := ruledOf(cfg); got != want {
					t.Errorf("after ApplyProfile the config holds %s, want %s", got, want)
				}
				if err != nil {
					t.Errorf("Validate after ApplyProfile returned %v, want no error: %s forces %s", err, profile, empty.key)
				}
			})
		}
	}
}
