// Command mc-spec-builder builds the mc-spec offline knowledge packs.
//
// The only pack implemented so far is "core": it ingests a Mojang Data
// Generator reports/ directory, an optional packet field schema and the curated
// core constraint rule library, and writes a deterministic single file SQLite
// knowledge pack together with its SHA-256 checksum files and manifest.json.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/ingest/core"
)

// version is the builder version, overridable at link time.
var version = "0.1.0-dev"

// Exit codes returned by run.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// stringList collects a repeatable string flag.
type stringList []string

// String implements flag.Value.
func (s *stringList) String() string { return strings.Join(*s, ",") }

// Set implements flag.Value.
func (s *stringList) Set(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return errors.New("empty value")
	}
	*s = append(*s, trimmed)
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one CLI invocation and returns its exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "core":
		return runCore(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintf(stdout, "mc-spec-builder %s\n", version)
		return exitOK
	case "help", "-h", "--help":
		printUsage(stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "mc-spec-builder: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return exitUsage
	}
}

// printUsage writes the command overview.
func printUsage(w io.Writer) {
	fmt.Fprint(w, `mc-spec-builder: builds the offline mc-spec knowledge packs.

Usage:
  mc-spec-builder core --version <minecraft-version> --reports <dir> \
      --constraints <dir> --out <dir> [flags]
  mc-spec-builder version
  mc-spec-builder help

Run "mc-spec-builder core --help" for the core pack flags.
`)
}

// printCoreUsage writes the core subcommand help.
func printCoreUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  mc-spec-builder core --version <minecraft-version> --reports <dir> \
      --constraints <dir> --out <dir> [flags]

Required flags:
  --version <ver>          Minecraft version the reports were generated for
  --reports <dir>          Mojang Data Generator reports/ directory
  --constraints <dir>      curated constraint rule directory (data/constraints)
  --out <dir>              directory that receives the pack, checksums and manifest

Optional flags:
  --pack-version <ver>     pack revision stored in pack_meta (default "`+core.DefaultPackVersion+`")
  --packet-schema <path>   packet field schema file or directory (repeatable)
  --generated-at <time>    RFC3339 build timestamp for reproducible builds
  --gzip                   also write a deterministic <version>.db.gz
  --json                   print the build result as JSON

Outputs:
  <out>/<version>.db          deterministic SQLite knowledge pack
  <out>/<version>.db.sha256   sha256sum compatible checksum file
  <out>/<version>.db.gz       gzip copy of the pack (with --gzip)
  <out>/<version>.db.gz.sha256
  <out>/manifest.json         pack manifest with checksum and size
`)
}

// runCore parses the core flags and builds the pack.
func runCore(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("core", flag.ContinueOnError)
	flags.SetOutput(stderr)
	// The usage text goes to stdout for an explicit --help request and to
	// stderr for a parse error, so the flag set itself prints nothing.
	flags.Usage = func() {}

	var (
		minecraftVersion = flags.String("version", "", "Minecraft version the reports were generated for")
		reportsDir       = flags.String("reports", "", "Mojang Data Generator reports directory")
		constraintsDir   = flags.String("constraints", "", "curated constraint rule directory")
		outDir           = flags.String("out", "", "output directory")
		packVersion      = flags.String("pack-version", core.DefaultPackVersion, "pack revision stored in pack_meta")
		generatedAt      = flags.String("generated-at", "", "RFC3339 build timestamp")
		compress         = flags.Bool("gzip", false, "also write a deterministic <version>.db.gz")
		asJSON           = flags.Bool("json", false, "print the build result as JSON")
		packetSchemas    stringList
	)
	flags.Var(&packetSchemas, "packet-schema", "packet field schema file or directory (repeatable)")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printCoreUsage(stdout)
			return exitOK
		}
		printCoreUsage(stderr)
		return exitUsage
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "mc-spec-builder: unexpected argument %q\n", flags.Arg(0))
		return exitUsage
	}
	missing := make([]string, 0, 4)
	for _, required := range []struct {
		name  string
		value string
	}{
		{"--version", *minecraftVersion},
		{"--reports", *reportsDir},
		{"--constraints", *constraintsDir},
		{"--out", *outDir},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(stderr, "mc-spec-builder: missing required flag(s): %s\n\n", strings.Join(missing, ", "))
		printCoreUsage(stderr)
		return exitUsage
	}

	opts := core.Options{
		MinecraftVersion: *minecraftVersion,
		PackVersion:      *packVersion,
		ReportsDir:       *reportsDir,
		ConstraintsDir:   *constraintsDir,
		PacketSchemas:    packetSchemas,
		OutDir:           *outDir,
		Gzip:             *compress,
		Generator:        "mc-spec-builder " + version,
	}
	if strings.TrimSpace(*generatedAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*generatedAt))
		if err != nil {
			fmt.Fprintf(stderr, "mc-spec-builder: invalid --generated-at %q: expected RFC3339\n", *generatedAt)
			return exitUsage
		}
		opts.GeneratedAt = parsed.UTC()
	}

	result, err := core.Build(context.Background(), opts)
	if err != nil {
		fmt.Fprintf(stderr, "mc-spec-builder: %v\n", err)
		return exitError
	}

	if *asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			fmt.Fprintf(stderr, "mc-spec-builder: encode result: %v\n", err)
			return exitError
		}
		return exitOK
	}

	fmt.Fprintf(stdout, "built core pack %s (pack version %s)\n", result.MinecraftVersion, result.PackVersion)
	fmt.Fprintf(stdout, "  database: %s\n", result.DatabasePath)
	fmt.Fprintf(stdout, "  sha256:   %s\n", result.DatabaseSHA256)
	if result.CompressedPath != "" {
		fmt.Fprintf(stdout, "  gzip:     %s\n", result.CompressedPath)
		fmt.Fprintf(stdout, "  gzip sha: %s\n", result.CompressedSHA256)
	}
	fmt.Fprintf(stdout, "  manifest: %s\n", result.ManifestPath)
	fmt.Fprintf(stdout, "  packets: %d (%d with field schema)\n", result.Counts.Packets, result.Counts.PacketsWithSchema)
	fmt.Fprintf(stdout, "  registries: %d entries across %d kinds\n", result.Counts.Registries, result.Counts.RegistryKinds)
	fmt.Fprintf(stdout, "  constraints: %d rules\n", result.Counts.Constraints)
	fmt.Fprintf(stdout, "  commands: %d, tags: %d, block states: %d\n",
		result.Counts.Commands, result.Counts.Tags, result.Counts.BlockStates)
	for _, path := range result.ChecksumPaths {
		fmt.Fprintf(stdout, "  checksum file: %s\n", filepath.Clean(path))
	}
	return exitOK
}
