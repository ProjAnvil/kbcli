package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/agent"
	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// newAskCmd builds the headless "kbcli ask" command. In text mode it writes
// the answer to stdout as it is generated, one delta at a time, whatever
// intent route the engine chose. --json writes one envelope and --no-stream
// writes the answer in one write; diagnostics always go to stderr.
func newAskCmd(cfg *config.Config, g *globals) *cobra.Command {
	var jsonOut bool
	var explain bool
	var noStream bool
	cmd := &cobra.Command{
		Use:   "ask <question>",
		Short: "Answer a question from the index without the TUI",
		Long:  "Headless grounded answer. Use --json for a stable machine-readable envelope.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if app.NeedsEmbedModel(cfg) {
				return modelMissing(cfg)
			}
			question := strings.Join(args, " ")
			var answer string
			var hits []searchHit
			var meta agent.AnswerMeta
			effective := cfg

			// Streaming is a property of the answer, not of the intent route.
			// The engine delivers the text of every route and every fallback
			// through OnDelta, so the CLI renders one live answer to stdout.
			w := cmd.OutOrStdout()
			var stream *answerStream
			if !jsonOut && !noStream {
				stream = newAnswerStream(w)
			}
			var onDelta func(string)
			var onReset func()
			if stream != nil {
				onDelta, onReset = stream.onDelta, stream.onReset
			}
			endStream := func(err error) error {
				if stream != nil && stream.delivered {
					fmt.Fprintln(w)
				}
				return err
			}

			if len(g.dirs()) > 1 {
				out, err := app.AskManyWithHooks(commandContext(cmd), cfg, g.dirs(), question,
					engine.Hooks{OnDelta: onDelta, OnReset: onReset})
				if err != nil {
					return endStream(exitError(askExitCode(err), modelError(cfg, fmt.Errorf("ask: %w", err))))
				}
				answer, meta = out.Answer, engineMeta(out.Meta)
				for i, h := range out.Hits {
					hit := engineHit(h)
					hit.Rank = i + 1
					hits = append(hits, hit)
				}
			} else {
				a, _, err := g.openExisting(cfg)
				if err != nil {
					return exitError(3, err)
				}
				askedAnswer, askedHits, askErr := a.AskStreamHooked(commandContext(cmd), nil, question,
					agent.StreamHooks{OnDelta: onDelta, OnReset: onReset})
				if askErr != nil {
					return endStream(exitError(askExitCode(askErr), modelError(cfg, fmt.Errorf("ask: %w", askErr))))
				}
				answer, meta = askedAnswer, a.LastMeta()
				effective = a.Config()
				for i, h := range askedHits {
					hits = append(hits, searchHit{
						Rank: i + 1, Score: h.Score, Source: h.Chunk.Source,
						Heading: h.Chunk.Heading, Body: h.Chunk.Body, ID: h.Chunk.ID,
					})
				}
			}
			payload := askResult{
				Answer:        answer,
				Question:      question,
				Profile:       effective.Profile,
				Embedder:      effective.Embedder,
				Rerank:        effective.RerankType,
				RerankEnabled: effective.RerankEnabled,
				Intent:        meta.Intent,
				IntentEngine:  meta.IntentEngine,
				IntentReason:  meta.IntentReason,
				Condensed:     meta.Condensed,
				Original:      meta.Original,
				Rewritten:     meta.Rewritten,
				SearchQuery:   meta.SearchQuery,
				Translated:    meta.Translated,
				From:          meta.QueryLang,
				To:            meta.KBLang,
				Degraded:      meta.Degraded,
				Reason:        meta.Reason,
				Hits:          make([]searchHit, 0, len(hits)),
			}
			payload.Hits = append(payload.Hits, hits...)
			if jsonOut {
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(payload)
			}
			if stream != nil {
				stream.finish(answer)
			} else {
				fmt.Fprintln(w, answer)
			}
			if explain {
				errOut := cmd.ErrOrStderr()
				fmt.Fprintf(errOut, "profile=%s embedder=%s rerank=%s intent=%s translated=%t degraded=%t\n",
					payload.Profile, payload.Embedder, payload.Rerank, payload.Intent,
					payload.Translated, payload.Degraded)
				for _, h := range payload.Hits {
					fmt.Fprintf(errOut, "#%d score=%.4f %s %s\n", h.Rank, h.Score, h.Source, h.Heading)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print a stable JSON envelope for tool consumers")
	cmd.Flags().BoolVar(&explain, "explain", false, "print retrieval diagnostics to stderr")
	cmd.Flags().BoolVar(&noStream, "no-stream", false, "print the answer in one write instead of streaming it")
	return cmd
}

// answerStream renders one streamed answer to w. It writes every delta as it
// arrives, whatever intent route produced it, and clears a tool-round
// preamble on a reset. finish makes the written text equal the full answer
// the host reported, so a caller never sees the answer twice.
type answerStream struct {
	w         io.Writer
	terminal  bool
	live      strings.Builder
	delivered bool
	deltas    int
}

func newAnswerStream(w io.Writer) *answerStream {
	return &answerStream{w: w, terminal: isTerminalWriter(w)}
}

func (s *answerStream) onDelta(d string) {
	if d == "" {
		return
	}
	s.delivered = true
	s.deltas++
	s.live.WriteString(d)
	fmt.Fprint(s.w, d)
}

func (s *answerStream) onReset() {
	if !s.delivered {
		return
	}
	// A tool round made the text already written a preamble. Clear the line
	// on a terminal; separate it on a pipe, which cannot erase.
	if s.terminal {
		fmt.Fprint(s.w, "\r\033[2K")
	} else {
		fmt.Fprint(s.w, "\n")
	}
	s.live.Reset()
}

func (s *answerStream) finish(answer string) {
	if !s.delivered {
		fmt.Fprintln(s.w, answer)
		return
	}
	// The engine's contract makes the live text the answer. Repair a tail if
	// a host ever reports a different one.
	liveText := s.live.String()
	if !strings.HasPrefix(answer, liveText) {
		fmt.Fprint(s.w, answer)
	} else if tail := strings.TrimPrefix(answer, liveText); tail != "" {
		fmt.Fprint(s.w, tail)
	}
	if !strings.HasSuffix(answer, "\n") {
		fmt.Fprintln(s.w)
	}
}

// isTerminalWriter reports whether w is a character device. A live answer
// clears a discarded tool-round preamble with an ANSI erase on a terminal;
// a pipe cannot erase, so it gets a newline instead.
func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func askExitCode(err error) int {
	if err == nil {
		return 0
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "retrieve evidence"), strings.Contains(msg, "reindex"):
		return 5
	case strings.Contains(msg, "completion"), strings.Contains(msg, "chat model"), strings.Contains(msg, "LLM"):
		return 4
	default:
		return 4
	}
}

// engineMeta maps the engine's answer diagnostics onto the host's agent type,
// which keeps the ask envelope unchanged for one directory as well as many.
func engineMeta(m engine.AnswerMeta) agent.AnswerMeta {
	return agent.AnswerMeta{
		Intent: m.Intent, IntentReason: m.IntentReason, IntentEngine: m.IntentEngine,
		Condensed: m.Condensed, Original: m.Original, Rewritten: m.Rewritten,
		Method: m.Method, SearchQuery: m.SearchQuery, QueryLang: m.QueryLang,
		KBLang: m.KBLang, Translated: m.Translated, TranslateFrom: m.TranslateFrom,
		TranslateTo: m.TranslateTo, Degraded: m.Degraded, Reason: m.Reason,
	}
}

type askResult struct {
	Answer        string      `json:"answer"`
	Question      string      `json:"question"`
	Profile       string      `json:"profile"`
	Embedder      string      `json:"embedder"`
	Rerank        string      `json:"rerank"`
	RerankEnabled bool        `json:"rerank_enabled"`
	Intent        string      `json:"intent"`
	IntentEngine  string      `json:"intent_engine"`
	IntentReason  string      `json:"intent_reason"`
	Condensed     bool        `json:"condensed"`
	Original      string      `json:"original"`
	Rewritten     string      `json:"rewritten"`
	SearchQuery   string      `json:"search_query"`
	Translated    bool        `json:"translation_applied"`
	From          string      `json:"query_language"`
	To            string      `json:"kb_language"`
	Degraded      bool        `json:"degraded"`
	Reason        string      `json:"reason"`
	Hits          []searchHit `json:"hits"`
}
