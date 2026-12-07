package config_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// change is the part of a note that both packages write alike.
type change struct{ field, old, next string }

// engineChanges is the (Field, Old, New) sequence of the engine's notes.
func engineChanges(notes []engine.PolicyNote) []change {
	out := make([]change, len(notes))
	for i, note := range notes {
		out[i] = change{note.Field, note.Old, note.New}
	}
	return out
}

// configChanges is the same for config's notes, which are another type.
func configChanges(notes []config.PolicyNote) []change {
	out := make([]change, len(notes))
	for i, note := range notes {
		out[i] = change{note.Field, note.Old, note.New}
	}
	return out
}

// TestApplyProfileOptionsMatchesConfig feeds config.ApplyProfile and
// engine.ApplyProfileOptions the same settings the way config holds them:
// every field defaulted, as Load, Normalize and Default leave it, with each
// field a profile can force set to each of its values. Both must report the
// same (Field, Old, New) sequence, config must hold what the engine resolved,
// and the matrix must have forced every rule there is.
//
// It is an external test because config imports engine (ruling P43).
func TestApplyProfileOptionsMatchesConfig(t *testing.T) {
	profiles := []string{config.ProfileLite, config.ProfilePro, config.ProfileCustom}
	embedders := []string{config.ProviderLocal, config.ProviderRembed, config.ProviderRemote}
	rerankTypes := []string{config.RerankLocalMaxSim, config.RerankAikit, config.RerankCrossEncoder, config.RerankLLM}
	translations := []string{config.QueryTranslationAuto, config.QueryTranslationOn, config.QueryTranslationOff}
	methods := []string{config.RetrievalVector, config.RetrievalBM25, config.RetrievalHybrid}
	pools := []int{40, 10, 50, 100}
	lexicalPools := []int{20, 10, 50, 80}

	cases, forced := 0, 0
	met := make(map[engine.ForcedReason]bool)
	for _, profile := range profiles {
		for _, embedder := range embedders {
			for _, rerankEnabled := range []bool{false, true} {
				for _, rerankType := range rerankTypes {
					for _, translation := range translations {
						for _, method := range methods {
							for _, candidateK := range pools {
								for _, bm25TopK := range lexicalPools {
									cases++
									name := fmt.Sprintf("profile %s, embedder %s, rerank %t with %s, translation %s, method %s, candidate_k %d, bm25_top_k %d",
										profile, embedder, rerankEnabled, rerankType, translation, method, candidateK, bm25TopK)
									cfg := config.Default()
									cfg.Profile = profile
									cfg.Embedder = embedder
									cfg.RerankEnabled = rerankEnabled
									cfg.RerankType = rerankType
									cfg.QueryTranslation = translation
									cfg.RetrievalMethod = method
									cfg.CandidateK = candidateK
									cfg.BM25TopK = bm25TopK
									want := configChanges(cfg.ApplyProfile())
									if len(want) > 0 {
										forced++
									}
									index, query, notes := engine.ApplyProfileOptions(
										engine.IndexOptions{Profile: engine.Profile(profile), Embedder: embedder},
										engine.QueryOptions{
											RerankEnabled:    rerankEnabled,
											RerankType:       rerankType,
											QueryTranslation: translation,
											RetrievalMethod:  method,
											CandidateK:       candidateK,
											BM25TopK:         bm25TopK,
										},
									)
									if got := engineChanges(notes); !slices.Equal(got, want) {
										t.Fatalf("for %s the engine reports %+v, want what config reports: %+v", name, got, want)
									}
									// Config holds what the engine resolved for the seven settings a profile reads.
									if cfg.Embedder != index.Embedder ||
										cfg.RerankEnabled != query.RerankEnabled ||
										cfg.QueryTranslation != query.QueryTranslation ||
										cfg.RerankType != query.RerankType ||
										cfg.RetrievalMethod != query.RetrievalMethod ||
										cfg.CandidateK != query.CandidateK ||
										cfg.BM25TopK != query.BM25TopK {
										t.Fatalf("for %s config holds embedder %q, rerank %t with %s, translation %q, method %q, pools %d and %d; "+
											"the engine resolved embedder %q, rerank %t with %s, translation %q, method %q, pools %d and %d",
											name,
											cfg.Embedder, cfg.RerankEnabled, cfg.RerankType, cfg.QueryTranslation, cfg.RetrievalMethod, cfg.CandidateK, cfg.BM25TopK,
											index.Embedder, query.RerankEnabled, query.RerankType, query.QueryTranslation, query.RetrievalMethod, query.CandidateK, query.BM25TopK)
									}
									for _, note := range notes {
										met[note.Reason] = true
									}
								}
							}
						}
					}
				}
			}
		}
	}

	if want := len(profiles) * len(embedders) * 2 * len(rerankTypes) * len(translations) * len(methods) * len(pools) * len(lexicalPools); cases != want {
		t.Errorf("the matrix ran %d cases, want %d", cases, want)
	}
	if forced == 0 || forced == cases {
		t.Errorf("%d of %d cases forced a change; the matrix must hold both kinds", forced, cases)
	}
	for _, reason := range engine.ForcedReasons() {
		if !met[reason] {
			t.Errorf("no case of the matrix forced %s: it does not cover every rule", reason)
		}
	}
}
