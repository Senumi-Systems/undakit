// Command undakit is the Undakit Engine: the HTTP API server, the site/config CLI, the MCP server and the
// scheduler in one binary. All behaviour lives in internal/ packages; this file only runs the CLI and
// maps its error to an exit code.
package main

import (
	"errors"
	"fmt"
	"os"

	_ "github.com/go-sql-driver/mysql"
	"github.com/senumi-systems/undakit-engine/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var outcome *cli.ExitError
		if errors.As(err, &outcome) {
			os.Exit(outcome.Code)
		}
		os.Exit(1)
	}
}
