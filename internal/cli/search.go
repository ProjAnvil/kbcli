package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ProjAnvil/kbcli/engine"
	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
)

// newSearchCmd builds "kbcli search <query>".
func newSearchCmd(cfg *config.Config, g *globals) *cobra.Command {
	var topK int
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search the index without an LLM",
		Long:  "Rank the indexed chunks by vector similarity. This does not call the LLM and needs no API key. Several --dir values search several knowledge bases as one fused list.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if app.NeedsEmbedModel(cfg) {
				return modelMissing(cfg)
			}
			query := strings.Join(args, " ")
			k := topK
			if k <= 0 {
				k = cfg.TopK
			}
			multi := len(g.dirs()) > 1
			dirs := searchDirs(g)
			hits := make([]searchHit, 0)
			if g.index != "" && !multi {
				// A caller-chosen index file keeps the old host path: the
				// directory alone cannot discover it.
				a, _, err := g.openExisting(cfg)
				if err != nil {
					return err
				}
				found, err := a.Search(commandContext(cmd), query, k)
				if err != nil {
					return modelError(cfg, err)
				}
				for _, h := range found {
					hits = append(hits, searchHit{
						Score: h.Score, Source: h.Chunk.Source, Heading: h.Chunk.Heading,
						Body: h.Chunk.Body, ID: h.Chunk.ID,
					})
				}
			} else {
				found, err := app.SearchMany(commandContext(cmd), cfg, g.dirs(), query, k)
				if err != nil {
					return modelError(cfg, err)
				}
				for _, h := range found {
					hit := engineHit(h)
					hit.Dir = dirs[hit.KB]
					hits = append(hits, hit)
				}
			}
			for i := range hits {
				hits[i].Rank = i + 1
			}
			w := cmd.OutOrStdout()
			if jsonOut {
				return json.NewEncoder(w).Encode(searchJSONOut{Query: query, Result: hits})
			}
			if len(hits) == 0 {
				fmt.Fprintln(w, "no matches")
				return nil
			}
			for _, h := range hits {
				source := h.Source
				if multi && h.KB != "" {
					source = h.KB + "/" + source
				}
				fmt.Fprintf(w, "#%d  score=%.3f  %s  %s\n", h.Rank, h.Score, source, h.Heading)
				for _, line := range snippet(h.Body, 3) {
					fmt.Fprintf(w, "    %s\n", line)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&topK, "top-k", cfg.TopK, "number of results to print")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print ranked hits as one JSON object for tool consumers")
	return cmd
}

// searchDirs pairs each KB name with the absolute directory it came from, so
// the JSON envelope can name both and a text line can prefix the source.
func searchDirs(g *globals) map[string]string {
	dirs := g.dirs()
	names := app.KBNames(dirs)
	byName := make(map[string]string, len(dirs))
	for i, dir := range dirs {
		root, err := app.ResolveRoot(dir)
		if err != nil {
			continue
		}
		byName[names[i]] = root
	}
	return byName
}

// searchJSONOut is the one object "kbcli search --json" always prints.
type searchJSONOut struct {
	Query  string      `json:"query"`
	Result []searchHit `json:"result"`
}

// searchHit is the stable JSON shape of one hit in search and ask envelopes.
type searchHit struct {
	Dir     string  `json:"dir,omitempty"`
	KB      string  `json:"kb,omitempty"`
	Rank    int     `json:"rank"`
	Score   float64 `json:"score"`
	Source  string  `json:"source"`
	Path    string  `json:"path,omitempty"`
	Heading string  `json:"heading"`
	Body    string  `json:"body"`
	ID      string  `json:"id"`
}

// engineHit maps one engine hit onto the CLI's stable JSON shape.
func engineHit(h engine.Hit) searchHit {
	return searchHit{
		KB: h.KB, Score: h.Score, Source: h.Source,
		Path: h.Path, Heading: h.Heading, Body: h.Text, ID: h.ChunkID,
	}
}

// snippet returns up to n non-empty lines from body.
func snippet(body string, n int) []string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	out := make([]string, 0, n)
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		out = append(out, l)
		if len(out) == n {
			break
		}
	}
	return out
}
