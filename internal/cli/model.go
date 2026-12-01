package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
	"github.com/ProjAnvil/kbcli/internal/scan"
)

// newModelCmd builds "kbcli model download".
func newModelCmd(cfg *config.Config, g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "model",
		Short: "Manage the models the current profile needs",
		Args:  cobra.NoArgs,
	}
	var embedRef, rerankRef string
	var jsonOut bool
	download := &cobra.Command{
		Use:   "download",
		Short: "Download missing models for the current profile",
		Long:  "Blocks until every missing model is present. Nothing is downloaded to satisfy a question.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := g.resolveRoot("")
			if err != nil {
				return err
			}
			a, err := app.OpenFresh(cfg, root)
			if err != nil {
				return err
			}
			defer a.Close()
			before, err := a.ModelStatus(cfg)
			if err != nil {
				return err
			}
			onProgress := func(p app.ModelProgress) {
				if p.Total <= 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s  %s  downloading\n", p.File, scan.HumanBytes(p.Downloaded))
					return
				}
				percent := 100 * p.Downloaded / p.Total
				if percent < 0 {
					percent = 0
				}
				if percent > 100 {
					percent = 100
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "%s  %s / %s  %d%%\n",
					p.File, scan.HumanBytes(p.Downloaded), scan.HumanBytes(p.Total), percent)
			}
			work := 0
			fetch := func(kind, ref string) error {
				work++
				return a.DownloadModel(commandContext(cmd), cfg, kind, ref, onProgress)
			}
			switch {
			case embedRef != "":
				if err := fetch("embedder", embedRef); err != nil {
					return err
				}
			case rerankRef != "":
				if err := fetch("reranker", rerankRef); err != nil {
					return err
				}
			default:
				for _, model := range before {
					if model.State == "installed" {
						continue
					}
					if err := fetch(model.Kind, ""); err != nil {
						return err
					}
				}
			}
			after, err := a.ModelStatus(cfg)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if jsonOut {
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				return enc.Encode(after)
			}
			if work == 0 {
				fmt.Fprintln(w, "already installed")
				return nil
			}
			for _, model := range after {
				fmt.Fprintf(w, "%s: %s  %s\n", model.Kind, model.Model, model.State)
			}
			return nil
		},
	}
	download.Flags().StringVar(&embedRef, "embed-model", "", "download one embedder model reference")
	download.Flags().StringVar(&rerankRef, "rerank-model", "", "download one cross-encoder model by name")
	download.Flags().BoolVar(&jsonOut, "json", false, "print the final model list as JSON")
	cmd.AddCommand(download)
	return cmd
}
