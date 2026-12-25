package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cli"
	"github.com/smile-minecraft/mc-spec/internal/diff"
	"github.com/smile-minecraft/mc-spec/internal/docs"
	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	"github.com/smile-minecraft/mc-spec/internal/vanilla"
	"github.com/smile-minecraft/mc-spec/internal/wiki"
)

// runCLI executes one command and returns its streams and exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

// runCLIJSON executes one command in --json mode and decodes its document.
func runCLIJSON(t *testing.T, target any, args ...string) {
	t.Helper()
	stdout, stderr, code := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("command %v exited with %d\nstdout: %s\nstderr: %s", args, code, stdout, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), target); err != nil {
		t.Fatalf("command %v did not emit valid JSON: %v\n%s", args, err, stdout)
	}
}

// cacheArgs returns the shared cache flag of the fixture.
func (f *fixture) cacheArgs() []string {
	return []string{"--cache-dir", f.Root}
}

// TestCLIPacketLookupJSON covers the packet lookup by name and by protocol id.
func TestCLIPacketLookupJSON(t *testing.T) {
	fx := newFixture(t)

	var byName query.PacketResult
	runCLIJSON(t, &byName, append([]string{"packet", "--json", "--version", fx.Version, "--limit", "5", "give_item"}, fx.cacheArgs()...)...)
	if byName.Count == 0 {
		t.Fatalf("expected a hit for give_item, got %+v", byName)
	}
	found := false
	for _, hit := range byName.Hits {
		if strings.Contains(hit.CanonicalName, "give_item") || strings.Contains(hit.Name, "give_item") {
			found = true
		}
		if hit.Authority.Tier != schema.TierPrimary {
			t.Errorf("packet authority tier = %q, want primary", hit.Authority.Tier)
		}
		if hit.FieldCount != 0 || hit.Summary != "" {
			// A lookup must stay body free; the summary is allowed to be empty.
			continue
		}
	}
	if !found {
		t.Fatalf("expected give_item in %+v", byName.Hits)
	}
	if byName.Authority.License == "" {
		t.Fatalf("packet response carries no license metadata: %+v", byName.Authority)
	}

	var byID query.PacketResult
	runCLIJSON(t, &byID, append([]string{"packet", "--json", "--version", fx.Version, "--direction", "clientbound", "68"}, fx.cacheArgs()...)...)
	if byID.Count == 0 {
		t.Fatalf("expected a hit for protocol id 68, got %+v", byID)
	}
	for _, hit := range byID.Hits {
		if hit.PacketID != 68 {
			t.Errorf("packet id = %d, want 68", hit.PacketID)
		}
		if hit.Direction != "s2c" {
			t.Errorf("packet direction = %q, want the clientbound code s2c", hit.Direction)
		}
	}
}

// TestCLIRegistryLookupJSON covers the registry lookup by key, protocol id and
// keyword.
func TestCLIRegistryLookupJSON(t *testing.T) {
	fx := newFixture(t)

	var byKey query.RegistryResult
	runCLIJSON(t, &byKey, append([]string{"registry", "--json", "--registry", "minecraft:block", "--key", "minecraft:stone"}, fx.cacheArgs()...)...)
	if byKey.Count != 1 {
		t.Fatalf("expected exactly one key hit, got %+v", byKey)
	}
	if byKey.Hits[0].ProtocolID != 1 {
		t.Fatalf("minecraft:stone protocol id = %d, want 1", byKey.Hits[0].ProtocolID)
	}
	if byKey.Authority.Tier != schema.TierPrimary {
		t.Fatalf("registry authority tier = %q, want primary", byKey.Authority.Tier)
	}

	var byProtocol query.RegistryResult
	runCLIJSON(t, &byProtocol, append([]string{"registry", "--json", "--registry", "minecraft:item", "--protocol-id", "900"}, fx.cacheArgs()...)...)
	if byProtocol.Count != 1 || byProtocol.Hits[0].Key != "minecraft:diamond_sword" {
		t.Fatalf("protocol id lookup returned %+v", byProtocol.Hits)
	}

	var byKeyword query.RegistryResult
	runCLIJSON(t, &byKeyword, append([]string{"registry", "--json", "stone"}, fx.cacheArgs()...)...)
	if byKeyword.Count == 0 {
		t.Fatalf("expected keyword hits for stone, got %+v", byKeyword)
	}
}

// TestCLIAPILookupAndReadJSON covers the two stage docs surface: a body free
// lookup plus a bounded drill-down.
func TestCLIAPILookupAndReadJSON(t *testing.T) {
	fx := newFixture(t)

	lookupStdout, stderr, code := runCLI(t, append([]string{"api", "--json", "--limit", "5", "sendMessage"}, fx.cacheArgs()...)...)
	if code != 0 {
		t.Fatalf("api lookup failed: %s", stderr)
	}
	var lookup query.APIResult
	if err := json.Unmarshal([]byte(lookupStdout), &lookup); err != nil {
		t.Fatalf("decode api lookup: %v\n%s", err, lookupStdout)
	}
	if lookup.Count == 0 {
		t.Fatalf("expected a hit for sendMessage, got %+v", lookup)
	}
	if strings.Contains(lookupStdout, "Documentation line 100") {
		t.Fatalf("api lookup leaked a documentation body")
	}
	if lookup.Authority.License == "" || lookup.Authority.Tier == "" {
		t.Fatalf("api lookup carries no authority metadata: %+v", lookup.Authority)
	}

	var document docs.Document
	runCLIJSON(t, &document, append([]string{"api", "--json", "--read", "sendMessage"}, fx.cacheArgs()...)...)
	if document.MaxReadLines != schema.DefaultMaxReadLines {
		t.Fatalf("read budget = %d, want %d", document.MaxReadLines, schema.DefaultMaxReadLines)
	}
	if document.Lines != schema.DefaultMaxReadLines {
		t.Fatalf("returned lines = %d, want %d", document.Lines, schema.DefaultMaxReadLines)
	}
	if !document.Truncated {
		t.Fatalf("expected the long body to be truncated, got %+v", document)
	}
	if document.TotalLines != longBodyLines {
		t.Fatalf("total lines = %d, want %d", document.TotalLines, longBodyLines)
	}
	if document.Authority.Tier == "" || document.Authority.License == "" {
		t.Fatalf("drill-down carries no authority metadata: %+v", document.Authority)
	}

	// A caller may lower the budget but never raise it past 120 lines.
	var clamped docs.Document
	runCLIJSON(t, &clamped, append([]string{"api", "--json", "--read", "sendMessage", "--max-lines", "500"}, fx.cacheArgs()...)...)
	if clamped.Lines != schema.DefaultMaxReadLines {
		t.Fatalf("--max-lines 500 returned %d lines, want the %d line ceiling", clamped.Lines, schema.DefaultMaxReadLines)
	}
	var lowered docs.Document
	runCLIJSON(t, &lowered, append([]string{"api", "--json", "--read", "sendMessage", "--max-lines", "10"}, fx.cacheArgs()...)...)
	if lowered.Lines != 10 {
		t.Fatalf("--max-lines 10 returned %d lines, want 10", lowered.Lines)
	}
}

// TestCLIWikiSearchAndReadJSON covers the wiki surface and its mandatory
// CC BY-SA 3.0 attribution.
func TestCLIWikiSearchAndReadJSON(t *testing.T) {
	fx := newFixture(t)

	var search query.WikiResult
	runCLIJSON(t, &search, append([]string{"wiki", "--json", "--version", fx.Version, "handshake"}, fx.cacheArgs()...)...)
	if search.Count == 0 {
		t.Fatalf("expected a wiki hit for handshake, got %+v", search)
	}
	if !strings.Contains(search.Attribution, schema.LicenseWikiCCBYSA) {
		t.Fatalf("wiki attribution %q does not carry CC BY-SA 3.0", search.Attribution)
	}
	if search.Authority.Tier != schema.TierSecondary {
		t.Fatalf("wiki authority tier = %q, want secondary", search.Authority.Tier)
	}
	hit := search.Hits[0]
	if hit.Page == "" || hit.Section == "" {
		t.Fatalf("wiki hit carries no page or section: %+v", hit)
	}
	if !strings.Contains(hit.License, schema.LicenseWikiCCBYSA) {
		t.Fatalf("wiki hit license %q does not carry CC BY-SA 3.0", hit.License)
	}
	if hit.SourceURL == "" {
		t.Fatalf("wiki hit carries no source url: %+v", hit)
	}

	var section wiki.Section
	runCLIJSON(t, &section, append([]string{"wiki", "--json", "--page", "Java Edition protocol", "--section", "Handshake"}, fx.cacheArgs()...)...)
	if !strings.Contains(section.Content, "handshake packet") {
		t.Fatalf("wiki section body = %q", section.Content)
	}
	if !strings.Contains(section.License, schema.LicenseWikiCCBYSA) {
		t.Fatalf("wiki section license %q does not carry CC BY-SA 3.0", section.License)
	}
	if section.Authority.Tier != schema.TierSecondary {
		t.Fatalf("wiki section authority tier = %q, want secondary", section.Authority.Tier)
	}
	if section.MaxLines != schema.DefaultMaxReadLines {
		t.Fatalf("wiki section budget = %d, want %d", section.MaxLines, schema.DefaultMaxReadLines)
	}
}

// TestCLIConstraintsJSON covers the curated constraint rule lookup.
func TestCLIConstraintsJSON(t *testing.T) {
	fx := newFixture(t)

	var byPlatform query.ConstraintResult
	runCLIJSON(t, &byPlatform, append([]string{"constraints", "--json", "--version", fx.Version, "--platform", "folia"}, fx.cacheArgs()...)...)
	if byPlatform.Count == 0 {
		t.Fatalf("expected folia constraint rules, got %+v", byPlatform)
	}
	for _, hit := range byPlatform.Hits {
		core := strings.ToLower(hit.Core)
		applies := strings.ToLower(hit.AppliesTo)
		if core != "" && core != "any" && core != "folia" && applies != "folia" {
			t.Errorf("rule %s does not apply to folia: core=%q applies_to=%q", hit.ConstraintKey, hit.Core, hit.AppliesTo)
		}
		if hit.ConstraintKey == "" || hit.Title == "" {
			t.Errorf("rule is missing its key or title: %+v", hit)
		}
	}
	if byPlatform.Authority.Tier != schema.TierPrimary {
		t.Fatalf("constraint authority tier = %q, want primary", byPlatform.Authority.Tier)
	}

	var bySeverity query.ConstraintResult
	runCLIJSON(t, &bySeverity, append([]string{"constraints", "--json", "--version", fx.Version, "--severity", "error"}, fx.cacheArgs()...)...)
	for _, hit := range bySeverity.Hits {
		if !strings.EqualFold(hit.Severity, "error") {
			t.Errorf("severity filter leaked rule %s with severity %q", hit.ConstraintKey, hit.Severity)
		}
	}

	var byKeyword query.ConstraintResult
	runCLIJSON(t, &byKeyword, append([]string{"constraints", "--json", "--version", fx.Version, "thread"}, fx.cacheArgs()...)...)
	if byKeyword.Count == 0 {
		t.Fatalf("expected keyword hits for thread, got %+v", byKeyword)
	}
}

// TestCLIDiffVersionJSON covers the offline version comparison.
func TestCLIDiffVersionJSON(t *testing.T) {
	fx := newFixture(t)

	reports := filepath.Join(fx.Root, "reports-old")
	copyTree(t, repoPath(t, "internal", "ingest", "core", "testdata", "reports"), reports)
	if err := os.WriteFile(filepath.Join(reports, "packets.json"), []byte(oldPacketsFixture), 0o644); err != nil {
		t.Fatalf("write the older packets fixture: %v", err)
	}
	fx.addCoreVersion(t, "1.20.4", "0.9.0", reports)

	var report diff.DiffReport
	runCLIJSON(t, &report, append([]string{"diff-version", "--json", "--from", "1.20.4", "--to", fx.Version, "--topic", "packets"}, fx.cacheArgs()...)...)
	if report.FromVersion != "1.20.4" {
		t.Fatalf("from version = %q, want 1.20.4", report.FromVersion)
	}
	if report.ToVersion != fx.Version {
		t.Fatalf("to version = %q, want %q", report.ToVersion, fx.Version)
	}
	if len(report.Topics) != 1 || report.Topics[0] != diff.TopicPackets {
		t.Fatalf("topics = %v, want [packets]", report.Topics)
	}
	if report.Packets == nil {
		t.Fatalf("expected a packets section, got %+v", report)
	}
	if report.Registries != nil || report.API != nil {
		t.Fatalf("--topic packets must not report other topics: %+v", report)
	}
	if report.Summary.Added == 0 {
		t.Fatalf("expected packets added by the newer version, got %+v", report.Summary)
	}
	if report.Summary.Removed == 0 {
		t.Fatalf("expected packets removed from the older version, got %+v", report.Summary)
	}
}

// TestCLIVanillaSearchAndReadJSON covers the strictly local decompiled index.
func TestCLIVanillaSearchAndReadJSON(t *testing.T) {
	fx := newFixture(t)

	var search query.VanillaResult
	runCLIJSON(t, &search, append([]string{"vanilla", "--json", "--version", fx.Version, "Level"}, fx.cacheArgs()...)...)
	if search.Count == 0 {
		t.Fatalf("expected a vanilla hit for Level, got %+v", search)
	}
	if !search.Authority.LocalOnly {
		t.Fatalf("vanilla response is not marked local-only: %+v", search.Authority)
	}
	if search.Warning == "" {
		t.Fatalf("vanilla response carries no local-only warning")
	}
	for _, hit := range search.Hits {
		if hit.ClassName == "" {
			t.Errorf("vanilla hit without a class name: %+v", hit)
		}
	}

	var snippet vanilla.Snippet
	runCLIJSON(t, &snippet, append([]string{"vanilla", "--json", "--version", fx.Version, "--class", "net.minecraft.world.level.Level", "--read"}, fx.cacheArgs()...)...)
	if snippet.MaxLines != schema.DefaultMaxReadLines {
		t.Fatalf("snippet budget = %d, want %d", snippet.MaxLines, schema.DefaultMaxReadLines)
	}
	if len(snippet.Lines) != schema.DefaultMaxReadLines {
		t.Fatalf("snippet returned %d lines, want %d", len(snippet.Lines), schema.DefaultMaxReadLines)
	}
	if !snippet.Truncated {
		t.Fatalf("expected the class body to be truncated, got %+v", snippet)
	}
	if !snippet.Authority.LocalOnly {
		t.Fatalf("snippet is not marked local-only: %+v", snippet.Authority)
	}
	if snippet.Warning == "" {
		t.Fatalf("snippet carries no local-only warning")
	}

	var clamped vanilla.Snippet
	runCLIJSON(t, &clamped, append([]string{"vanilla", "--json", "--version", fx.Version, "--class", "net.minecraft.world.level.Level", "--read", "--max-lines", "999"}, fx.cacheArgs()...)...)
	if len(clamped.Lines) != schema.DefaultMaxReadLines {
		t.Fatalf("--max-lines 999 returned %d lines, want the %d line ceiling", len(clamped.Lines), schema.DefaultMaxReadLines)
	}

	var member vanilla.Snippet
	runCLIJSON(t, &member, append([]string{"vanilla", "--json", "--version", fx.Version, "--class", "net.minecraft.world.level.Level", "--method", "getBlockState"}, fx.cacheArgs()...)...)
	if !strings.Contains(member.Body, "getBlockState") {
		t.Fatalf("member snippet body = %q", member.Body)
	}
}

// TestCLIHumanOutput smoke tests the non JSON renderings.
func TestCLIHumanOutput(t *testing.T) {
	fx := newFixture(t)

	cases := [][]string{
		append([]string{"packet", "--version", fx.Version, "give_item"}, fx.cacheArgs()...),
		append([]string{"registry", "--registry", "minecraft:block", "--key", "minecraft:stone"}, fx.cacheArgs()...),
		append([]string{"api", "sendMessage"}, fx.cacheArgs()...),
		append([]string{"api", "--read", "sendMessage"}, fx.cacheArgs()...),
		append([]string{"wiki", "handshake"}, fx.cacheArgs()...),
		append([]string{"wiki", "--page", "Java Edition protocol", "--section", "Handshake"}, fx.cacheArgs()...),
		append([]string{"constraints", "--platform", "folia"}, fx.cacheArgs()...),
		append([]string{"vanilla", "--version", fx.Version, "Level"}, fx.cacheArgs()...),
		append([]string{"vanilla", "--version", fx.Version, "--class", "net.minecraft.world.level.Level", "--read"}, fx.cacheArgs()...),
	}
	for _, args := range cases {
		stdout, stderr, code := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("command %v exited with %d: %s", args, code, stderr)
		}
		if strings.TrimSpace(stdout) == "" {
			t.Fatalf("command %v produced no human readable output", args)
		}
		if strings.HasPrefix(strings.TrimSpace(stdout), "{") {
			t.Fatalf("command %v emitted JSON without --json", args)
		}
	}
}

// TestCLIVersionAndHelp covers the metadata commands.
func TestCLIVersionAndHelp(t *testing.T) {
	stdout, _, code := runCLI(t, "version")
	if code != 0 || !strings.Contains(stdout, "mc-spec") {
		t.Fatalf("version output = %q (code %d)", stdout, code)
	}
	stdout, _, code = runCLI(t, "help")
	if code != 0 {
		t.Fatalf("help exited with %d", code)
	}
	for _, command := range []string{"sync", "index-vanilla", "packet", "registry", "api", "wiki", "constraints", "diff-version", "vanilla", "mcp"} {
		if !strings.Contains(stdout, command) {
			t.Errorf("help does not document %q", command)
		}
	}
	stdout, _, code = runCLI(t)
	if code != 0 || !strings.Contains(stdout, "Usage:") {
		t.Fatalf("no-argument invocation = %q (code %d)", stdout, code)
	}
}

// TestCLIErrorsExitNonZero covers the fail closed error paths.
func TestCLIErrorsExitNonZero(t *testing.T) {
	fx := newFixture(t)

	stdout, stderr, code := runCLI(t, "nonsense")
	if code == 0 {
		t.Fatalf("an unknown command must exit non-zero")
	}
	if !strings.Contains(stderr, "unknown command") {
		t.Fatalf("stderr = %q", stderr)
	}

	_, stderr, code = runCLI(t, append([]string{"packet", "--json"}, fx.cacheArgs()...)...)
	if code == 0 {
		t.Fatalf("a packet lookup without a query must exit non-zero")
	}
	var failure map[string]string
	if err := json.Unmarshal([]byte(stderr), &failure); err != nil {
		t.Fatalf("a --json failure must still emit a JSON document, got %q", stderr)
	}
	if failure["error"] == "" {
		t.Fatalf("the JSON failure document carries no error message: %q", stderr)
	}
	_ = stdout

	// A missing pack must fail closed with an actionable message.
	empty := realTempDir(t)
	_, stderr, code = runCLI(t, "packet", "--json", "--cache-dir", empty, "give_item")
	if code == 0 {
		t.Fatalf("a lookup without any synced pack must exit non-zero")
	}
	if !strings.Contains(stderr, "not available") {
		t.Fatalf("expected an unavailable pack message, got %q", stderr)
	}
}

// oldPacketsFixture is the older packets report used by the diff test.
const oldPacketsFixture = `{
  "handshake": {
    "serverbound": {
      "minecraft:intention": {
        "protocol_id": 0
      }
    }
  },
  "play": {
    "clientbound": {
      "minecraft:give_item": {
        "protocol_id": 68
      },
      "minecraft:legacy_banner": {
        "protocol_id": 99
      }
    },
    "serverbound": {
      "chat": {
        "protocol_id": 7
      }
    }
  }
}
`
