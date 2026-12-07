package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// BatchQuery is one query in a batch run. ID is echoed back to the caller.
type BatchQuery struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Answer bool   `json:"answer,omitempty"`
}

// BatchHit is the stable JSON shape of one evidence hit.
type BatchHit struct {
	Rank   int     `json:"rank"`
	Score  float64 `json:"score"`
	Source string  `json:"source"`
	ID     string  `json:"id"`
	Body   string  `json:"body"`
}

// BatchResult is one query's outcome. Latency is the engine call in ms.
type BatchResult struct {
	ID         string     `json:"id"`
	Query      string     `json:"text"`
	Hits       []BatchHit `json:"hits"`
	Answer     string     `json:"answer,omitempty"`
	Intent     string     `json:"intent,omitempty"`
	Degraded   bool       `json:"degraded,omitempty"`
	Translated bool       `json:"translated,omitempty"`
	Error      string     `json:"error,omitempty"`
	LatencyMS  float64    `json:"latency_ms"`
}

// RunBatch reads queries from r, runs them through one engine instance, and
// writes one JSON result per line to w. The engine and its loaded indexes stay
// resident for the whole batch; no query opens a new engine.
func RunBatch(ctx context.Context, cfg *config.Config, dirs []string, r io.Reader, w io.Writer) error {
	kbs, err := multiKBs(cfg, dirs)
	if err != nil {
		return err
	}
	e, err := engine.Open(sharedEngineOptions(cfg))
	if err != nil {
		return fmt.Errorf("open engine: %w", err)
	}
	defer func() { _ = e.Close() }()

	model := buildModel(cfg)
	options := queryOptions(cfg)
	profile := engine.Profile(cfg.Profile)
	policy := engine.PolicyLenient
	enc := json.NewEncoder(w)

	dec := json.NewDecoder(r)
	for {
		var q BatchQuery
		if err := dec.Decode(&q); err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("decode query: %w", err)
		}
		result := BatchResult{ID: q.ID, Query: q.Text, Hits: []BatchHit{}}
		start := time.Now()
		if q.Answer {
			out, aerr := e.Ask(ctx, engine.AskRequest{
				KBs: kbs, Question: q.Text, Model: model,
				IntentModel: intentModel(cfg), Profile: profile, Options: options, Policy: policy,
			}, engine.Hooks{})
			result.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
			if aerr != nil {
				result.Error = aerr.Error()
			} else {
				result.Answer = out.Answer
				result.Intent = out.Meta.Intent
				result.Degraded = out.Meta.Degraded
				result.Translated = out.Meta.Translated
				result.Hits = batchHits(out.Hits)
			}
		} else {
			out, serr := e.Search(ctx, engine.SearchRequest{
				KBs: kbs, Query: q.Text, Model: model,
				Profile: profile, Options: options, Policy: policy,
			})
			result.LatencyMS = float64(time.Since(start).Microseconds()) / 1000
			if serr != nil {
				result.Error = serr.Error()
			} else {
				result.Hits = batchHits(out.Hits)
			}
		}
		if err := enc.Encode(result); err != nil {
			return fmt.Errorf("encode result: %w", err)
		}
	}
}

func batchHits(hits []engine.Hit) []BatchHit {
	out := make([]BatchHit, 0, len(hits))
	for i, h := range hits {
		out = append(out, BatchHit{
			Rank: i + 1, Score: h.Score, Source: h.Source, ID: h.ChunkID, Body: h.Text,
		})
	}
	return out
}
