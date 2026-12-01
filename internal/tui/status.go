package tui

import (
	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/i18n"
)

// StatusView is everything the status lines under an answer need.
//
// The stage reports say how each stage ran; Status says how the answer came
// about. The text of a line (the intent, the two queries, the session counts)
// lives in Outcome.Meta, which the engine carries for this purpose (ruling
// P89): neither can be rebuilt from the other.
type StatusView struct {
	Stages                           []engine.StageReport
	Status                           engine.Status
	Intent, IntentReason             string
	Original, Rewritten, SearchQuery string
	QueryLang, KBLang                string
	FactsCount                       int
	HasSummary                       bool
}

// StatusReporter is the optional Runner extension the status lines read. A
// runner without it still renders its answer; it simply has no status line.
type StatusReporter interface {
	LastStatus() StatusView
}

// statusLines renders the status lines for one answer, in display order.
// At most one line of each kind is shown, so there are never more than five,
// whatever the reports hold. Every string is returned whole: appendChat
// wraps it to the pane width as it wraps every other chat line.
func statusLines(v StatusView, lang i18n.Lang) []string {
	stage := func(name engine.StageName) (engine.StageReport, bool) {
		var last engine.StageReport
		found := false
		for _, report := range v.Stages {
			if report.Name == name {
				last, found = report, true
			}
		}
		return last, found
	}
	var lines []string
	if v.Intent != "" {
		if report, ok := stage(engine.StageIntent); ok && report.Ran != "off" {
			lines = append(lines, lang.Tf("chat.intent", v.Intent+"/"+string(report.Ran), v.IntentReason))
		}
	}
	if report, ok := stage(engine.StageTranslation); ok && report.Ran == "applied" {
		lines = append(lines, lang.Tf("chat.translated", v.QueryLang, v.KBLang, v.SearchQuery))
	}
	if report, ok := stage(engine.StageCondense); ok && (report.Ran == "llm" || report.Ran == "rule") {
		lines = append(lines, lang.Tf("chat.condensed", string(report.Ran), v.Original, v.Rewritten))
	}
	if v.FactsCount > 0 || v.HasSummary {
		lines = append(lines, lang.Tf("session.title", v.FactsCount))
	}
	// The three reasons of today's degraded line, in the order they win when
	// more than one applies. A retrieval failure also makes the generation
	// extractive, but the reason a person needs is that retrieval failed.
	var reason string
	switch {
	case v.Status == engine.StatusRefused:
		reason = "no_evidence"
	default:
		if report, ok := stage(engine.StageRetrieval); ok && report.Err != nil {
			reason = "retrieval_failed"
		} else if v.Status == engine.StatusExtractive {
			if report, ok := stage(engine.StageGeneration); ok && report.Err != nil {
				reason = "llm_failed"
			}
		}
	}
	if reason != "" {
		lines = append(lines, lang.Tf("chat.degraded", reason))
	}
	return lines
}
