// Package cli implements the mc-spec command line interface.
//
// Every query command is a thin adapter over internal/query, so the CLI and the
// MCP server always answer with the same shapes, the same authority tier and
// the same 120 line drill-down budget. Each command supports --json for a
// structured document and a short human readable rendering otherwise.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Version is the build version reported by "mc-spec version".
// It is a variable so release builds can inject the tag at link time with
// -ldflags "-X github.com/smile-minecraft/mc-spec/internal/cli.Version=...".
var Version = "0.1.0-dev"

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// Run executes one mc-spec invocation and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunWithInput(args, os.Stdin, stdout, stderr)
}

// RunWithInput executes one mc-spec invocation with an injectable stdin, which
// keeps the stdio MCP transport testable.
func RunWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stdout)
		return exitOK
	}
	command, rest := args[0], args[1:]
	switch command {
	case "version", "-version", "--version":
		fmt.Fprintf(stdout, "mc-spec %s\n", Version)
		return exitOK
	case "help", "-h", "-help", "--help":
		usage(stdout)
		return exitOK
	case "sync":
		return runSync(rest, stdout, stderr)
	case "index-vanilla":
		return runIndexVanilla(rest, stdout, stderr)
	case "packet":
		return runPacket(rest, stdout, stderr)
	case "registry":
		return runRegistry(rest, stdout, stderr)
	case "api":
		return runAPI(rest, stdout, stderr)
	case "wiki":
		return runWiki(rest, stdout, stderr)
	case "constraints":
		return runConstraints(rest, stdout, stderr)
	case "diff-version":
		return runDiffVersion(rest, stdout, stderr)
	case "vanilla":
		return runVanilla(rest, stdout, stderr)
	case "mcp":
		return runMCPWithInput(rest, stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "mc-spec: unknown command %q\n\n", command)
		usage(stderr)
		return exitUsage
	}
}

// usage writes the command overview.
func usage(w io.Writer) {
	fmt.Fprint(w, `mc-spec — offline, read-only Minecraft knowledge engine (SQLite FTS5) with a CLI and an MCP server.

Usage:
  mc-spec <command> [flags] [arguments]

Commands:
  sync           Download and verify knowledge packs from GitHub Releases
  index-vanilla  Build the strictly local decompiled vanilla index (never exposed over MCP)
  packet         Look up protocol packets
  registry       Look up registry entries
  api            Look up vendor API documentation
  wiki           Search the curated wiki pack
  constraints    Check curated core constraint rules
  diff-version   Compare two Minecraft versions
  vanilla        Search the local decompiled vanilla index
  mcp            Serve the query engine over MCP (JSON-RPC 2.0 on stdio)
  version        Print the mc-spec version
  help           Print this help

Every query command accepts:
  --json             emit a structured JSON document
  --cache-dir DIR    override the mc-spec cache directory
  --version VER      Minecraft version to query
  --limit N          maximum number of Top-K summaries
  --max-lines N      line budget for one drill-down read (capped at 120)

Search commands return Top-K summaries only; drill-down commands read one
record on demand and are capped at 120 lines. Every response carries the
authority tier and license of the pack it came from.

Examples:
  mc-spec sync --version 1.21
  mc-spec packet --version 1.21 --json "add entity"
  mc-spec api --json --limit 5 "Player#sendMessage"
  mc-spec wiki --json "protocol"
  mc-spec constraints --platform folia --severity error
  mc-spec diff-version --from 1.20.4 --to 1.21 --topic packets,registries
`)
}

// queryFlags are the flags every query command accepts.
type queryFlags struct {
	json     bool
	cacheDir string
	version  string
	limit    int
	maxLines int
}

// register wires the shared query flags onto fs.
func (q *queryFlags) register(fs *flag.FlagSet) {
	fs.BoolVar(&q.json, "json", false, "emit a structured JSON document")
	fs.StringVar(&q.cacheDir, "cache-dir", "", "override the mc-spec cache directory")
	fs.StringVar(&q.version, "version", "", "Minecraft version to query")
	fs.IntVar(&q.limit, "limit", 0, "maximum number of Top-K summaries")
	fs.IntVar(&q.maxLines, "max-lines", 0, "line budget for one drill-down read (capped at 120)")
}

// newFlagSet returns a quiet flag set: errors and usage are rendered by the
// command itself so the output stays consistent between commands.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

// parseFlags parses args and reports a usage failure. Flags may appear before
// or after the positional arguments, so both "mc-spec packet --json stone" and
// "mc-spec packet stone --json" work.
func parseFlags(fs *flag.FlagSet, args []string, stderr io.Writer) bool {
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		fmt.Fprintf(stderr, "mc-spec %s: %v\n", fs.Name(), err)
		return false
	}
	return true
}

// reorderArgs moves every flag ahead of the positional arguments, which the
// standard flag package requires. A flag that takes a value keeps its value
// next to it.
func reorderArgs(fs *flag.FlagSet, args []string) []string {
	flags := make([]string, 0, len(args))
	positional := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		defined := fs.Lookup(name)
		if defined == nil {
			continue
		}
		if boolFlag, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok && boolFlag.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return append(flags, positional...)
}

// openEngine resolves the cache and returns a query engine. The engine ceiling
// always stays at the default 120 line budget: --max-lines can lower a single
// read but never raise the cap.
func openEngine(flags queryFlags) (*query.Engine, error) {
	return query.Open(query.Options{CacheRoot: flags.cacheDir, Version: flags.version})
}

// writeJSON renders value as an indented JSON document.
func writeJSON(w io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode json: %w", err)
	}
	if _, err := fmt.Fprintf(w, "%s\n", data); err != nil {
		return err
	}
	return nil
}

// fail reports err and returns the error exit code. In JSON mode the error is
// still a structured document, written to stderr so stdout stays parseable.
func fail(stderr io.Writer, asJSON bool, err error) int {
	if asJSON {
		data, marshalErr := json.MarshalIndent(map[string]string{"error": err.Error()}, "", "  ")
		if marshalErr == nil {
			fmt.Fprintf(stderr, "%s\n", data)
			return exitError
		}
	}
	fmt.Fprintf(stderr, "mc-spec: %v\n", err)
	return exitError
}

// authorityLine renders the provenance banner of a response.
func authorityLine(authority schema.AuthorityMetadata) string {
	parts := make([]string, 0, 4)
	if authority.Tier != "" {
		parts = append(parts, "authority: "+string(authority.Tier))
	}
	if authority.License != "" {
		parts = append(parts, "license: "+authority.License)
	}
	if authority.Source != "" {
		parts = append(parts, "source: "+authority.Source)
	}
	if authority.LocalOnly {
		parts = append(parts, "local-only")
	}
	return strings.Join(parts, ", ")
}

// headline renders the one line summary above a hit list.
func headline(kind, needle, version string, count int, authority schema.AuthorityMetadata) string {
	line := fmt.Sprintf("%s %q", kind, needle)
	if version != "" {
		line += " @" + version
	}
	line += fmt.Sprintf(" — %d hit(s)", count)
	if banner := authorityLine(authority); banner != "" {
		line += " [" + banner + "]"
	}
	return line
}

// requireNeedle joins the positional arguments into one search string.
func requireNeedle(args []string) string {
	return strings.TrimSpace(strings.Join(args, " "))
}

// errMissingArgument is returned when a command has no searchable input.
var errMissingArgument = errors.New("a search argument is required")
