// Command kbcli-batch runs many queries through one resident engine instance.
// It reads JSONL queries from stdin and writes one JSON result per query.
// It is a headless tool for external evaluation layers, not a kbcli subcommand.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/ProjAnvil/kbcli/internal/app"
	"github.com/ProjAnvil/kbcli/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "kbcli-batch:", err)
		os.Exit(2)
	}
	if err := app.RunBatch(context.Background(), cfg, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "kbcli-batch:", err)
		os.Exit(1)
	}
}
