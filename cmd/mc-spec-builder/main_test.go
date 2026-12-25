package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/ingest/core"
)

// Fixture locations relative to the package directory.
const (
	reportsFixtureDir     = "../../internal/ingest/core/testdata/reports"
	packetSchemaFixture   = "../../internal/ingest/core/testdata/packet-schema.json"
	constraintsFixtureDir = "../../data/constraints"
	testVersion           = "1.21.4"
	testGeneratedAt       = "2025-01-02T03:04:05Z"
)

// runCLI executes the CLI and returns its exit code with both streams.
func runCLI(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// coreArgs builds the mandatory core arguments for a temporary output dir.
func coreArgs(out string) []string {
	return []string{
		"core",
		"--version", testVersion,
		"--reports", reportsFixtureDir,
		"--constraints", constraintsFixtureDir,
		"--out", out,
		"--packet-schema", packetSchemaFixture,
		"--generated-at", testGeneratedAt,
	}
}

func TestRunVersion(t *testing.T) {
	code, stdout, stderr := runCLI("version")
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, stderr)
	}
	if !strings.Contains(stdout, "mc-spec-builder") {
		t.Errorf("stdout = %q, want the tool name", stdout)
	}
}

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		code, stdout, _ := runCLI(arg)
		if code != exitOK {
			t.Fatalf("run(%q) exit code = %d, want %d", arg, code, exitOK)
		}
		if !strings.Contains(stdout, "mc-spec-builder core") {
			t.Errorf("run(%q) stdout = %q, want the core usage", arg, stdout)
		}
	}
}

func TestRunCoreHelp(t *testing.T) {
	code, stdout, _ := runCLI("core", "--help")
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d", code, exitOK)
	}
	if !strings.Contains(stdout, "--reports") || !strings.Contains(stdout, "--gzip") {
		t.Errorf("stdout = %q, want the core flag list", stdout)
	}
}

func TestRunNoArgs(t *testing.T) {
	code, _, stderr := runCLI()
	if code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "mc-spec-builder:") {
		t.Errorf("stderr = %q, want a usage hint", stderr)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	code, _, stderr := runCLI("pack")
	if code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, `unknown command "pack"`) {
		t.Errorf("stderr = %q, want the unknown command message", stderr)
	}
}

func TestRunCoreMissingFlags(t *testing.T) {
	code, _, stderr := runCLI("core", "--version", testVersion)
	if code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	for _, flag := range []string{"--reports", "--constraints", "--out"} {
		if !strings.Contains(stderr, flag) {
			t.Errorf("stderr = %q, want the missing flag %s", stderr, flag)
		}
	}
}

func TestRunCoreUnexpectedArgument(t *testing.T) {
	args := append(coreArgs(t.TempDir()), "extra")
	code, _, stderr := runCLI(args...)
	if code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "unexpected argument") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestRunCoreInvalidGeneratedAt(t *testing.T) {
	args := []string{
		"core",
		"--version", testVersion,
		"--reports", reportsFixtureDir,
		"--constraints", constraintsFixtureDir,
		"--out", t.TempDir(),
		"--generated-at", "yesterday",
	}
	code, _, stderr := runCLI(args...)
	if code != exitUsage {
		t.Fatalf("exit code = %d, want %d", code, exitUsage)
	}
	if !strings.Contains(stderr, "RFC3339") {
		t.Errorf("stderr = %q, want a timestamp hint", stderr)
	}
}

func TestRunCoreBuildFailure(t *testing.T) {
	args := []string{
		"core",
		"--version", testVersion,
		"--reports", filepath.Join(t.TempDir(), "absent"),
		"--constraints", constraintsFixtureDir,
		"--out", t.TempDir(),
	}
	code, _, stderr := runCLI(args...)
	if code != exitError {
		t.Fatalf("exit code = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr, "mc-spec-builder: ") {
		t.Errorf("stderr = %q, want the build error", stderr)
	}
}

func TestRunCoreBuildsPack(t *testing.T) {
	out := t.TempDir()
	code, stdout, stderr := runCLI(coreArgs(out)...)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, stderr)
	}
	if !strings.Contains(stdout, "built core pack "+testVersion) {
		t.Errorf("stdout = %q", stdout)
	}
	if !strings.Contains(stdout, "packets: 9") {
		t.Errorf("stdout = %q, want the packet count", stdout)
	}
	if !strings.Contains(stdout, "registries: 13") {
		t.Errorf("stdout = %q, want the registry count", stdout)
	}

	dbPath := filepath.Join(out, testVersion+".db")
	checksumPath := dbPath + ".sha256"
	manifestPath := filepath.Join(out, core.ManifestFileName)
	for _, path := range []string{dbPath, checksumPath, manifestPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing output %q: %v", path, err)
		}
	}
	if _, err := os.Stat(dbPath + ".gz"); err == nil {
		t.Error("gzip output was produced without --gzip")
	}

	checksum, err := os.ReadFile(checksumPath)
	if err != nil {
		t.Fatalf("read checksum: %v", err)
	}
	fields := strings.Fields(string(checksum))
	if len(fields) != 2 {
		t.Fatalf("checksum file = %q, want \"<digest>  <name>\"", checksum)
	}
	if err := cache.VerifyFile(dbPath, fields[0]); err != nil {
		t.Fatalf("VerifyFile() = %v", err)
	}
	if fields[1] != testVersion+".db" {
		t.Errorf("checksum name = %q, want %q", fields[1], testVersion+".db")
	}
}

func TestRunCoreJSONOutput(t *testing.T) {
	out := t.TempDir()
	args := append(coreArgs(out), "--json", "--gzip")
	code, stdout, stderr := runCLI(args...)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, stderr)
	}
	var result core.Result
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode json output: %v (stdout: %s)", err, stdout)
	}
	if result.MinecraftVersion != testVersion {
		t.Errorf("version = %q", result.MinecraftVersion)
	}
	if result.CompressedPath == "" {
		t.Error("compressed path missing from the JSON result")
	}
	if result.Counts.Packets != 9 {
		t.Errorf("packets = %d, want 9", result.Counts.Packets)
	}
	if result.Counts.Constraints < 20 {
		t.Errorf("constraints = %d, want the curated library", result.Counts.Constraints)
	}
	if len(result.ChecksumPaths) != 2 {
		t.Errorf("checksum paths = %v, want two", result.ChecksumPaths)
	}
	if err := cache.VerifyFile(result.CompressedPath, result.CompressedSHA256); err != nil {
		t.Fatalf("VerifyFile(gzip) = %v", err)
	}
}

func TestRunCoreIsDeterministic(t *testing.T) {
	firstOut := t.TempDir()
	secondOut := t.TempDir()
	if code, _, stderr := runCLI(coreArgs(firstOut)...); code != exitOK {
		t.Fatalf("first build exit code = %d (stderr: %s)", code, stderr)
	}
	if code, _, stderr := runCLI(coreArgs(secondOut)...); code != exitOK {
		t.Fatalf("second build exit code = %d (stderr: %s)", code, stderr)
	}

	readDigest := func(dir string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, testVersion+".db.sha256"))
		if err != nil {
			t.Fatalf("read checksum: %v", err)
		}
		return strings.Fields(string(raw))[0]
	}
	if first, second := readDigest(firstOut), readDigest(secondOut); first != second {
		t.Fatalf("digest differs between invocations: %s vs %s", first, second)
	}
}

func TestRunCorePackVersionFlag(t *testing.T) {
	out := t.TempDir()
	args := append(coreArgs(out), "--pack-version", "2.3.4")
	code, _, stderr := runCLI(args...)
	if code != exitOK {
		t.Fatalf("exit code = %d (stderr: %s)", code, stderr)
	}
	raw, err := os.ReadFile(filepath.Join(out, core.ManifestFileName))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !strings.Contains(string(raw), `"pack_version": "2.3.4"`) {
		t.Errorf("manifest = %s, want pack_version 2.3.4", raw)
	}
}
