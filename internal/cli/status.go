package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/scan"
)

// statusChat and statusKB are the JSON shapes of `kbcli status --json`. The
// API key itself is never included, only whether one is configured.
type statusChat struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	APIKey   string `json:"api_key"`
}

type statusKB struct {
	Dir         string   `json:"dir"`
	State       string   `json:"state"`
	StaleFields []string `json:"stale_fields"`
}

type statusOutput struct {
	Config        string            `json:"config"`
	Profile       string            `json:"profile"`
	Chat          statusChat        `json:"chat"`
	Models        []app.ModelStatus `json:"models"`
	KnowledgeBase statusKB          `json:"knowledge_base"`
}

// newStatusCmd builds "kbcli status [--json]".
func newStatusCmd(cfg *config.Config, g *globals) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the profile, the models and the knowledge base",
		Long:  "Report where models live, whether each one is downloaded, and the state of the current directory's knowledge base.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := g.resolveRoot("")
			if err != nil {
				return err
			}
			indexPath := g.index
			if indexPath == "" {
				indexPath = app.Discover(root, cfg)
			}
			out := statusOutput{
				Config:  configPath(),
				Profile: cfg.Profile,
				Chat: statusChat{
					Provider: cfg.ChatProvider,
					BaseURL:  cfg.BaseURL,
					Model:    cfg.Model,
					APIKey:   "empty",
				},
				KnowledgeBase: statusKB{Dir: root, State: "missing", StaleFields: []string{}},
			}
			if cfg.APIKey != "" {
				out.Chat.APIKey = "set"
			}
			a, err := app.OpenFresh(cfg, root)
			if err != nil {
				return err
			}
			models, err := a.ModelStatus(cfg)
			_ = a.Close()
			if err != nil {
				return err
			}
			out.Models = models
			if indexPath != "" {
				if _, statErr := os.Stat(indexPath); statErr == nil {
					out.KnowledgeBase.State = "ready"
					if b, openErr := app.Open(cfg, root, indexPath); openErr == nil {
						if stale, fields := b.IndexStale(); stale {
							out.KnowledgeBase.State = "stale"
							out.KnowledgeBase.StaleFields = fields
						}
						_ = b.Close()
					}
				}
			}
			w := cmd.OutOrStdout()
			if jsonOut {
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(out)
			}
			fmt.Fprintf(w, "config:   %s\n", out.Config)
			fmt.Fprintf(w, "profile:  %s\n", out.Profile)
			fmt.Fprintf(w, "chat:     %s %s at %s (api key: %s)\n",
				out.Chat.Provider, out.Chat.Model, out.Chat.BaseURL, out.Chat.APIKey)
			for _, m := range out.Models {
				label := m.Kind + ":"
				if m.State == "downloading" || m.State == "incomplete" {
					fmt.Fprintf(w, "%-9s %s  %s %d%% (%s / %s) %s\n", label, m.Model,
						m.State, m.Percent, scan.HumanBytes(m.Downloaded), scan.HumanBytes(m.Total), m.File)
					continue
				}
				fmt.Fprintf(w, "%-9s %s  %-11s %s\n", label, m.Model, m.State, m.Dir)
			}
			if cfg.RerankEnabled && cfg.RerankType == config.RerankLocalMaxSim {
				fmt.Fprintln(w, "reranker: local_maxsim (shares the embedder)")
			}
			fmt.Fprintf(w, "knowledge base: %s  %s\n", out.KnowledgeBase.Dir, out.KnowledgeBase.State)
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print one JSON object for tool consumers")
	return cmd
}

func configPath() string {
	path, err := config.Path()
	if err != nil {
		return ""
	}
	return path
}
