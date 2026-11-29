package retrieval

import (
	"context"
	"time"

	"github.com/ProjAnvil/kbcli/internal/index"
)

// Input is one request to a retriever.
type Input struct {
	Query   string
	K       int // hits to return; 0 or less means Settings.TopK
	History []Turn
	Quick   bool // the quick_rag route: the query verbatim, no condense and no transform
}

// Run is how one retrieval stage was configured and how it ran. Err is the
// error that made the stage fall back, or nil when it ran as configured: a
// stage that fell back still returns its fallback, so Err reports and never
// fails the search. An error belongs to the stage whose own work failed: a
// search's error is on the retrieval run alone, and a transform that a failed
// search kept from running reads none with no Err.
type Run struct {
	Name       string // condense | translation | transform | retrieval | rerank
	Configured string
	Ran        string
	Err        error
	Duration   time.Duration
}

// Result is what one Run returns: the ranked hits, one Run per stage in the
// order the stages ran, and the condense of this run.
type Result struct {
	Hits []index.Hit
	Runs []Run
	Meta CondenseMeta
}

// TracedRetriever is a Retriever that also reports how each stage ran. One
// retriever serves any Settings: Run takes them per call.
type TracedRetriever interface {
	Retriever
	Run(ctx context.Context, s Settings, in Input) (Result, error)
}

// onOff is how a boolean setting is reported.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
