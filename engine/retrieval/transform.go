package retrieval

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// callLLM runs one completion and trims the result. Every caller treats an
// error or empty output as a signal to fail open.
func callLLM(ctx context.Context, complete CompleteFunc, system, user string) (string, error) {
	if complete == nil {
		return "", nil
	}
	out, err := complete(ctx, system, user)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// parseLines extracts clean, numbered-free lines from an LLM list response.
func parseLines(s string) []string {
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		if len(line) > 2 && line[0] >= '0' && line[0] <= '9' {
			if i := strings.IndexAny(line, ".):"); i >= 0 && i <= 3 {
				line = strings.TrimSpace(line[i+1:])
			}
		}
		line = strings.Trim(line, "\"'` ")
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

// mergeDedupe preserves first-seen order across result lists (Porto's
// decomposition merge) and reassigns ranks.
func mergeDedupe(lists [][]index.Hit) []index.Hit {
	seen := make(map[string]bool)
	var out []index.Hit
	for _, list := range lists {
		for _, h := range list {
			key := hitKey(h)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, h)
		}
	}
	rankHits(out)
	return out
}

// errNoTransformOutput is why a transform was given up although the model
// answered without error: with nothing that could be searched.
var errNoTransformOutput = errors.New("retrieval: the transform returned nothing usable")

// errTransformNoHits is why a transform was given up: what it produced found
// nothing in the index.
var errTransformNoHits = errors.New("retrieval: what the transform produced found no hits")

// caused returns err, or empty when the model answered without error but with
// nothing the caller could use.
func caused(err, empty error) error {
	if err != nil {
		return err
	}
	return empty
}

// transformedSearch implements Porto's B4/B5 query transforms. Every LLM
// failure falls back to a single rawSearch on the original query. trace, when
// given, is the transform's Run: it records the transform's name when the
// transform ran, and none when it did not, with an error only when the
// transform itself failed. A failed search is no error of the transform's: it
// is the retrieval stage's, and Run reports it on the retrieval run when the
// plain search fails as well.
func transformedSearch(
	ctx context.Context,
	query string,
	history []Turn,
	cfg Settings,
	complete CompleteFunc,
	rawSearch func(context.Context, string) ([]index.Hit, error),
	trace *Run,
) ([]index.Hit, error) {
	// giveUp is the plain search every failure falls back to. cause is what
	// made the transform give up, and goes on the transform's Run. It is nil
	// when a search the transform made failed: that is the retrieval stage's
	// failure, not the transform's, and Run reports the plain search's error
	// on the retrieval run when the plain search fails as well.
	giveUp := func(cause error) ([]index.Hit, error) {
		if trace != nil {
			trace.Ran, trace.Err = "none", cause
		}
		hits, err := rawSearch(ctx, query)
		if err != nil {
			return nil, err
		}
		return nonNil(hits), nil
	}
	ran := func() {
		if trace != nil {
			trace.Ran = cfg.QueryTransform
		}
	}
	if rawSearch == nil {
		return []index.Hit{}, nil
	}

	// Anaphora resolution already ran in retriever.search, which passes the
	// standalone query here. Keeping it out of this function avoids a second
	// LLM call on every question.
	q := query

	transform := cfg.QueryTransform
	if transform == "" {
		transform = TransformNone
	}
	if transform == TransformNone || complete == nil {
		if transform != TransformNone {
			// A transform is configured, and there is nothing to run it with.
			return giveUp(errNoCompletion)
		}
		hits, err := rawSearch(ctx, q)
		if err != nil {
			return giveUp(nil)
		}
		return nonNil(hits), nil
	}

	switch transform {
	case TransformHyDE:
		system := "Write a short passage that would answer the question. " +
			"Use a factual, document-like style. Output only the passage."
		doc, err := callLLM(ctx, complete, system, q)
		if err != nil || doc == "" {
			return giveUp(caused(err, errNoTransformOutput))
		}
		hits, err := rawSearch(ctx, doc)
		if err != nil {
			return giveUp(nil)
		}
		if len(hits) == 0 {
			return giveUp(errTransformNoHits)
		}
		ran()
		return hits, nil

	case TransformMultiQuery:
		system := "Rewrite the question into exactly " + strconv.Itoa(cfg.MultiQueryCount) +
			" alternative phrasings for semantic retrieval. Include cross-language variants: " +
			"if the question is Chinese, include an English translation; if the question is English, " +
			"include a Chinese translation. Translate natural-language concepts, not identifiers. " +
			"Preserve proper nouns, file paths, error codes, variable names, and numbers verbatim. " +
			"Add different synonyms where useful. Output one per line, no numbering, no explanation."
		out, err := callLLM(ctx, complete, system, q)
		variants := parseLines(out)
		if err != nil || len(variants) == 0 {
			return giveUp(caused(err, errNoTransformOutput))
		}
		if len(variants) > cfg.MultiQueryCount {
			variants = variants[:cfg.MultiQueryCount]
		}
		queries := append([]string{q}, variants...)
		lists := make([][]index.Hit, 0, len(queries))
		weights := make([]float64, 0, len(queries))
		for _, v := range queries {
			hits, err := rawSearch(ctx, v)
			if err != nil {
				return giveUp(nil)
			}
			lists = append(lists, hits)
			weights = append(weights, 1)
		}
		ran()
		return fuseRRF(lists, weights, cfg.RRFK), nil

	case TransformDecomposition:
		system := "Break the question into short sub-questions. " +
			"Output one per line, no numbering, no explanation."
		out, err := callLLM(ctx, complete, system, q)
		subs := parseLines(out)
		if err != nil || len(subs) == 0 {
			return giveUp(caused(err, errNoTransformOutput))
		}
		queries := append([]string{q}, subs...)
		var lists [][]index.Hit
		for _, v := range queries {
			hits, err := rawSearch(ctx, v)
			if err != nil {
				return giveUp(nil)
			}
			lists = append(lists, hits)
		}
		ran()
		return mergeDedupe(lists), nil

	case TransformStepBack:
		system := "Write one more general, abstract question that would help " +
			"answer the given question. Output only that question."
		abstract, err := callLLM(ctx, complete, system, q)
		if err != nil || abstract == "" {
			return giveUp(caused(err, errNoTransformOutput))
		}
		first, err := rawSearch(ctx, abstract)
		if err != nil {
			return giveUp(nil)
		}
		second, err := rawSearch(ctx, q)
		if err != nil {
			return giveUp(nil)
		}
		ran()
		return fuseRRF([][]index.Hit{first, second}, []float64{0.5, 0.5}, cfg.RRFK), nil

	default:
		return giveUp(fmt.Errorf("retrieval: unknown query transform %q", transform))
	}
}

func nonNil(hits []index.Hit) []index.Hit {
	if hits == nil {
		return []index.Hit{}
	}
	return hits
}
