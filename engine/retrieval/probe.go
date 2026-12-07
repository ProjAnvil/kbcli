package retrieval

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/kbcli/engine/index"
)

// ProbeRerank posts one query and two documents through the configured
// dialect and returns the number of scored documents. crossEncoderRerank
// rejects out-of-range indices, and parseRerankResults rejects a missing
// score, so a successful probe proves the endpoint's wire shape is usable.
// It writes no index and changes no setting.
func ProbeRerank(ctx context.Context, cfg Settings, query, first, second string) (int, error) {
	hits := []index.Hit{
		{Chunk: index.Chunk{ID: "probe-0", Body: first}},
		{Chunk: index.Chunk{ID: "probe-1", Body: second}},
	}
	cfg.RerankEnabled = true
	cfg.RerankType = RerankCrossEncoder
	cfg.RerankTopN = 0
	out, err := crossEncoderRerank(ctx, query, hits, cfg)
	if err != nil {
		return 0, err
	}
	if len(out) != len(hits) {
		return 0, fmt.Errorf("retrieval: rerank probe got %d scored documents, want %d", len(out), len(hits))
	}
	return len(out), nil
}
