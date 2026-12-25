package main

import (
	"fmt"
	"io"
	"os"
)

const version = "0.0.1-dev"

func run(args []string, stdout io.Writer) int {
	if len(args) > 0 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(stdout, "mc-spec %s\n", version)
		return 0
	}

	fmt.Fprintln(stdout, "mc-spec: Offline, sub-10ms read-only Minecraft knowledge engine (Go + SQLite FTS5) with CLI and MCP server.")
	fmt.Fprintln(stdout, "Planned commands: sync, index-vanilla, packet, registry, api, wiki, constraints, diff-version, vanilla, mcp, version")
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout))
}
