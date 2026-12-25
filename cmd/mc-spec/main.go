// Command mc-spec is the offline, read-only Minecraft knowledge engine CLI.
//
// The command line surface lives in internal/cli so the query engine, the CLI
// and the MCP server share one implementation.
package main

import (
	"os"

	"github.com/smile-minecraft/mc-spec/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
