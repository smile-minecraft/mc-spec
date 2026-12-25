package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// testVersion is the Minecraft version used by the fixtures.
const testVersion = "1.21.4"

// testGeneratedAt pins the build timestamp so two builds are comparable.
var testGeneratedAt = time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)

// testOptions returns a fully specified build for the checked in fixtures.
func testOptions(t *testing.T, outDir string) Options {
	t.Helper()
	return Options{
		MinecraftVersion: testVersion,
		PackVersion:      "1.0.0",
		ReportsDir:       fixturePath(t, "reports"),
		ConstraintsDir:   realConstraintsDir,
		PacketSchemas:    []string{fixturePath(t, "packet-schema.json")},
		OutDir:           outDir,
		GeneratedAt:      testGeneratedAt,
		Generator:        "mc-spec-builder test",
	}
}

// buildFixture builds the core pack into a fresh temporary directory.
func buildFixture(t *testing.T, mutate func(*Options)) (Result, Options) {
	t.Helper()
	out := t.TempDir()
	opts := testOptions(t, out)
	if mutate != nil {
		mutate(&opts)
	}
	result, err := Build(context.Background(), opts)
	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	return result, opts
}

func TestLoadDatasetCounts(t *testing.T) {
	opts := testOptions(t, t.TempDir())
	ds, err := Load(context.Background(), opts)
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	want := Counts{
		Packets:           9,
		Registries:        13,
		RegistryKinds:     3,
		Commands:          2,
		Tags:              3,
		BlockStates:       5,
		PacketsWithSchema: 3,
	}
	if ds.Counts.Packets != want.Packets {
		t.Errorf("packets = %d, want %d", ds.Counts.Packets, want.Packets)
	}
	if ds.Counts.Registries != want.Registries {
		t.Errorf("registries = %d, want %d", ds.Counts.Registries, want.Registries)
	}
	if ds.Counts.RegistryKinds != want.RegistryKinds {
		t.Errorf("registry kinds = %d, want %d", ds.Counts.RegistryKinds, want.RegistryKinds)
	}
	if ds.Counts.Commands != want.Commands {
		t.Errorf("commands = %d, want %d", ds.Counts.Commands, want.Commands)
	}
	if ds.Counts.Tags != want.Tags {
		t.Errorf("tags = %d, want %d", ds.Counts.Tags, want.Tags)
	}
	if ds.Counts.BlockStates != want.BlockStates {
		t.Errorf("block states = %d, want %d", ds.Counts.BlockStates, want.BlockStates)
	}
	if ds.Counts.PacketsWithSchema != want.PacketsWithSchema {
		t.Errorf("packets with schema = %d, want %d", ds.Counts.PacketsWithSchema, want.PacketsWithSchema)
	}
	if ds.Counts.Constraints < 20 {
		t.Errorf("constraints = %d, want the curated library", ds.Counts.Constraints)
	}
	if err := ds.Validate(); err != nil {
		t.Errorf("Validate() = %v", err)
	}

	// Every row must carry the primary authority tier and the target version.
	for _, p := range ds.Packets {
		if p.AuthorityTier != schema.TierPrimary {
			t.Fatalf("packet %q tier = %q", p.Name, p.AuthorityTier)
		}
		if p.MinecraftVersion != testVersion {
			t.Fatalf("packet %q version = %q", p.Name, p.MinecraftVersion)
		}
	}
	for _, r := range ds.Registries {
		if r.AuthorityTier != schema.TierPrimary {
			t.Fatalf("registry %s/%s tier = %q", r.Registry, r.Key, r.AuthorityTier)
		}
	}
}

func TestBuildDeterministic(t *testing.T) {
	first, firstOpts := buildFixture(t, nil)
	second, _ := buildFixture(t, nil)

	if first.DatabaseSHA256 != second.DatabaseSHA256 {
		t.Fatalf("database digest differs between builds: %s vs %s", first.DatabaseSHA256, second.DatabaseSHA256)
	}
	if first.DatabaseSizeBytes != second.DatabaseSizeBytes {
		t.Fatalf("database size differs: %d vs %d", first.DatabaseSizeBytes, second.DatabaseSizeBytes)
	}
	if !schema.IsValidSHA256Hex(first.DatabaseSHA256) {
		t.Fatalf("digest %q is not a sha256 hex string", first.DatabaseSHA256)
	}

	// The checksum file must be sha256sum compatible and verify against the
	// database that is actually on disk.
	checksumPath := first.DatabasePath + ".sha256"
	raw, err := os.ReadFile(checksumPath)
	if err != nil {
		t.Fatalf("read checksum file: %v", err)
	}
	wantLine := first.DatabaseSHA256 + "  " + filepath.Base(first.DatabasePath) + "\n"
	if string(raw) != wantLine {
		t.Errorf("checksum file = %q, want %q", raw, wantLine)
	}
	if err := cache.VerifyFile(first.DatabasePath, first.DatabaseSHA256); err != nil {
		t.Fatalf("VerifyFile() = %v", err)
	}

	// The manifest must validate and point at the built database.
	data, err := os.ReadFile(first.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest schema.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("manifest.Validate() = %v", err)
	}
	artifact, ok := manifest.FindKind(schema.PackCore)
	if !ok {
		t.Fatal("manifest has no core artifact")
	}
	if artifact.SHA256 != first.DatabaseSHA256 {
		t.Errorf("manifest sha256 = %q, want %q", artifact.SHA256, first.DatabaseSHA256)
	}
	if artifact.SizeBytes != first.DatabaseSizeBytes {
		t.Errorf("manifest size = %d, want %d", artifact.SizeBytes, first.DatabaseSizeBytes)
	}
	if artifact.Path != filepath.Base(first.DatabasePath) {
		t.Errorf("manifest path = %q, want %q", artifact.Path, filepath.Base(first.DatabasePath))
	}
	if artifact.PackVersion != "1.0.0" {
		t.Errorf("manifest pack version = %q", artifact.PackVersion)
	}
	if manifest.Generator != "mc-spec-builder test" {
		t.Errorf("manifest generator = %q", manifest.Generator)
	}
	if !manifest.GeneratedAt.Equal(testGeneratedAt) {
		t.Errorf("manifest generated_at = %s, want %s", manifest.GeneratedAt, testGeneratedAt)
	}
	if manifest.MinecraftVersion != testVersion {
		t.Errorf("manifest version = %q", manifest.MinecraftVersion)
	}
	if got := firstOpts.OutDir; !strings.HasPrefix(first.DatabasePath, got) {
		t.Errorf("database %q is outside %q", first.DatabasePath, got)
	}

	// A second build must also produce the same manifest bytes.
	secondManifest, err := os.ReadFile(second.ManifestPath)
	if err != nil {
		t.Fatalf("read second manifest: %v", err)
	}
	if !bytes.Equal(data, secondManifest) {
		t.Error("manifest differs between two identical builds")
	}

	// No temporary file may survive a successful build.
	entries, err := os.ReadDir(filepath.Dir(first.DatabasePath))
	if err != nil {
		t.Fatalf("read output directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Errorf("temporary file %q left behind", entry.Name())
		}
	}
}

func TestBuildGzipDeterministic(t *testing.T) {
	first, _ := buildFixture(t, func(o *Options) { o.Gzip = true })
	second, _ := buildFixture(t, func(o *Options) { o.Gzip = true })

	if first.CompressedPath == "" || second.CompressedPath == "" {
		t.Fatal("gzip output was not produced")
	}
	if first.CompressedSHA256 != second.CompressedSHA256 {
		t.Fatalf("gzip digest differs between builds: %s vs %s", first.CompressedSHA256, second.CompressedSHA256)
	}
	if err := cache.VerifyFile(first.CompressedPath, first.CompressedSHA256); err != nil {
		t.Fatalf("VerifyFile(gzip) = %v", err)
	}
	if _, err := os.Stat(first.CompressedPath + ".sha256"); err != nil {
		t.Fatalf("missing gzip checksum file: %v", err)
	}
	if len(first.ChecksumPaths) != 2 {
		t.Errorf("checksum paths = %v, want two files", first.ChecksumPaths)
	}

	// The archive must decompress back to the exact database bytes.
	original, err := os.ReadFile(first.DatabasePath)
	if err != nil {
		t.Fatalf("read database: %v", err)
	}
	file, err := os.Open(first.CompressedPath)
	if err != nil {
		t.Fatalf("open gzip: %v", err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer reader.Close()
	if reader.Header.ModTime != (time.Time{}) {
		t.Errorf("gzip header carries a modification time: %s", reader.Header.ModTime)
	}
	restored, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("decompress: %v", err)
	}
	if !bytes.Equal(original, restored) {
		t.Error("decompressed archive does not match the database")
	}

	// The manifest describes the compressed artifact when --gzip is used.
	data, err := os.ReadFile(first.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest schema.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	artifact, ok := manifest.FindKind(schema.PackCore)
	if !ok {
		t.Fatal("manifest has no core artifact")
	}
	if artifact.Path != filepath.Base(first.CompressedPath) {
		t.Errorf("manifest path = %q, want %q", artifact.Path, filepath.Base(first.CompressedPath))
	}
	if artifact.SHA256 != first.CompressedSHA256 {
		t.Errorf("manifest sha256 = %q, want %q", artifact.SHA256, first.CompressedSHA256)
	}
}

func TestBuildEndToEndQueries(t *testing.T) {
	result, _ := buildFixture(t, nil)
	ctx := context.Background()

	handle, err := db.OpenReadOnly(result.DatabasePath)
	if err != nil {
		t.Fatalf("OpenReadOnly() = %v", err)
	}
	defer handle.Close()

	// Pack metadata.
	meta, err := handle.PackMetadata(ctx)
	if err != nil {
		t.Fatalf("PackMetadata() = %v", err)
	}
	if meta.PackKind != schema.PackCore {
		t.Errorf("pack kind = %q, want core", meta.PackKind)
	}
	if meta.AuthorityTier != schema.TierPrimary {
		t.Errorf("authority tier = %q, want primary", meta.AuthorityTier)
	}
	if meta.MinecraftVersion != testVersion {
		t.Errorf("version = %q, want %s", meta.MinecraftVersion, testVersion)
	}
	if meta.PackVersion != "1.0.0" {
		t.Errorf("pack version = %q", meta.PackVersion)
	}
	if meta.Generator != "mc-spec-builder test" {
		t.Errorf("generator = %q", meta.Generator)
	}
	if !meta.GeneratedAt.Equal(testGeneratedAt) {
		t.Errorf("generated at = %s, want %s", meta.GeneratedAt, testGeneratedAt)
	}
	if meta.LocalOnly {
		t.Error("core pack must not be marked local-only")
	}

	t.Run("packets", func(t *testing.T) {
		byID, err := handle.PacketByID(ctx, testVersion, DirectionServerToClient, 68)
		if err != nil {
			t.Fatalf("PacketByID() = %v", err)
		}
		if len(byID) != 1 {
			t.Fatalf("packets with id 68 = %d, want 1", len(byID))
		}
		packet := byID[0]
		if packet.Name != "minecraft:give_item" || packet.State != "play" {
			t.Errorf("packet = %+v", packet)
		}
		if packet.FieldCount != 6 {
			t.Errorf("field count = %d, want 6", packet.FieldCount)
		}
		if !strings.Contains(packet.FieldsJSON, "window_id") {
			t.Errorf("fields json = %q, want the give_item fields", packet.FieldsJSON)
		}
		if !strings.Contains(packet.Summary, "inventory slot") {
			t.Errorf("summary = %q, want the schema summary", packet.Summary)
		}
		if packet.AuthorityTier != schema.TierPrimary {
			t.Errorf("authority tier = %q", packet.AuthorityTier)
		}

		byName, err := handle.PacketByName(ctx, testVersion, "minecraft:give_item")
		if err != nil {
			t.Fatalf("PacketByName() = %v", err)
		}
		if len(byName) != 1 {
			t.Fatalf("packets named minecraft:give_item = %d, want 1", len(byName))
		}

		// A bare report name keeps its canonical form.
		bare, err := handle.PacketByName(ctx, testVersion, "chat")
		if err != nil {
			t.Fatalf("PacketByName(chat) = %v", err)
		}
		if len(bare) != 1 {
			t.Fatalf("packets named chat = %d, want 1", len(bare))
		}
		if bare[0].CanonicalName != "minecraft:chat" {
			t.Errorf("canonical name = %q, want minecraft:chat", bare[0].CanonicalName)
		}
		if bare[0].FieldsJSON != "[]" {
			t.Errorf("fields json = %q, want [] for a packet without a schema", bare[0].FieldsJSON)
		}

		hits, err := handle.SearchPackets(ctx, "inventory slot", 5)
		if err != nil {
			t.Fatalf("SearchPackets() = %v", err)
		}
		if len(hits) == 0 {
			t.Fatal("SearchPackets() returned no hits")
		}
		if hits[0].Item.Name != "minecraft:give_item" {
			t.Errorf("top hit = %q, want minecraft:give_item", hits[0].Item.Name)
		}
		if hits[0].Authority.Tier != schema.TierPrimary {
			t.Errorf("hit authority = %q", hits[0].Authority.Tier)
		}
	})

	t.Run("registries", func(t *testing.T) {
		log, err := handle.RegistryByKey(ctx, testVersion, RegistryBlocks, "minecraft:oak_log")
		if err != nil {
			t.Fatalf("RegistryByKey(oak_log) = %v", err)
		}
		if log.ProtocolID != 117 {
			t.Errorf("protocol id = %d, want 117", log.ProtocolID)
		}
		if log.Namespace != "minecraft" || log.Path != "oak_log" {
			t.Errorf("namespace/path = %q/%q", log.Namespace, log.Path)
		}

		var states []blockStateRecord
		if err := json.Unmarshal([]byte(log.BlockStatesJSON), &states); err != nil {
			t.Fatalf("decode block states: %v", err)
		}
		if len(states) != 3 {
			t.Fatalf("block states = %d, want 3", len(states))
		}
		if states[0].ID != 117 || states[2].ID != 119 {
			t.Errorf("block states not sorted: %+v", states)
		}
		var props blockPropertyRecord
		if err := json.Unmarshal([]byte(log.DefaultPropertiesJSON), &props); err != nil {
			t.Fatalf("decode default properties: %v", err)
		}
		if props.Default["axis"] != "y" {
			t.Errorf("default axis = %q, want y", props.Default["axis"])
		}
		if strings.Join(props.Properties["axis"], ",") != "x,y,z" {
			t.Errorf("axis values = %v", props.Properties["axis"])
		}
		if log.TagsJSON != `["minecraft:logs"]` {
			t.Errorf("tags json = %q, want [\"minecraft:logs\"]", log.TagsJSON)
		}
		if !strings.Contains(log.Summary, "oak_log") {
			t.Errorf("summary = %q", log.Summary)
		}

		stone, err := handle.RegistryByKey(ctx, testVersion, RegistryBlocks, "minecraft:stone")
		if err != nil {
			t.Fatalf("RegistryByKey(stone) = %v", err)
		}
		if stone.TagsJSON != `["minecraft:base_stone_overworld"]` {
			t.Errorf("stone tags json = %q", stone.TagsJSON)
		}

		tag, err := handle.RegistryByKey(ctx, testVersion, RegistryTagPrefix+"block", "minecraft:logs")
		if err != nil {
			t.Fatalf("RegistryByKey(tag logs) = %v", err)
		}
		var values []string
		if err := json.Unmarshal([]byte(tag.TagsJSON), &values); err != nil {
			t.Fatalf("decode tag values: %v", err)
		}
		if strings.Join(values, ",") != "#minecraft:base_stone_overworld,minecraft:oak_log" {
			t.Errorf("tag values = %v", values)
		}

		command, err := handle.RegistryByKey(ctx, testVersion, RegistryCommands, "give")
		if err != nil {
			t.Fatalf("RegistryByKey(command give) = %v", err)
		}
		var record commandRecord
		if err := json.Unmarshal([]byte(command.DefaultPropertiesJSON), &record); err != nil {
			t.Fatalf("decode command record: %v", err)
		}
		if len(record.Usages) != 2 {
			t.Errorf("command usages = %v, want 2 lines", record.Usages)
		}
		if record.Parsers["targets"] != "minecraft:entity" {
			t.Errorf("command parsers = %v", record.Parsers)
		}
		if !strings.Contains(command.Summary, "/give") {
			t.Errorf("command summary = %q", command.Summary)
		}

		hits, err := handle.SearchRegistries(ctx, "oak_log", 5)
		if err != nil {
			t.Fatalf("SearchRegistries() = %v", err)
		}
		if len(hits) == 0 {
			t.Fatal("SearchRegistries() returned no hits")
		}
	})

	t.Run("constraints", func(t *testing.T) {
		folia, err := handle.ConstraintsByCore(ctx, testVersion, "folia")
		if err != nil {
			t.Fatalf("ConstraintsByCore(folia) = %v", err)
		}
		if len(folia) == 0 {
			t.Fatal("no folia constraints found")
		}
		keys := map[string]schema.ConstraintRule{}
		for _, rule := range folia {
			keys[rule.ConstraintKey] = rule
			if rule.Core != "folia" {
				t.Errorf("rule %q core = %q, want folia", rule.ConstraintKey, rule.Core)
			}
		}
		if _, ok := keys["folia-teleport-async"]; !ok {
			t.Error("missing folia-teleport-async rule")
		}
		if _, ok := keys["folia-no-bukkit-scheduler"]; !ok {
			t.Error("missing folia-no-bukkit-scheduler rule")
		}

		category, err := handle.ConstraintsByCategory(ctx, testVersion, "folia-threading")
		if err != nil {
			t.Fatalf("ConstraintsByCategory() = %v", err)
		}
		if len(category) != len(folia) {
			t.Errorf("folia-threading rules = %d, want %d", len(category), len(folia))
		}

		vanilla, err := handle.ConstraintsByCore(ctx, testVersion, "vanilla")
		if err != nil {
			t.Fatalf("ConstraintsByCore(vanilla) = %v", err)
		}
		found := false
		for _, rule := range vanilla {
			if rule.ConstraintKey == "vanilla-itemstack-nbt-to-components" {
				found = true
				if rule.SinceVersion != "1.20.5" {
					t.Errorf("since version = %q, want 1.20.5", rule.SinceVersion)
				}
			}
		}
		if !found {
			t.Error("missing 1.20.5+ data component migration rule")
		}

		paper, err := handle.ConstraintsByCore(ctx, testVersion, "paper")
		if err != nil {
			t.Fatalf("ConstraintsByCore(paper) = %v", err)
		}
		if len(paper) == 0 {
			t.Error("no paper constraints found")
		}
		pumpkin, err := handle.ConstraintsByCore(ctx, testVersion, "pumpkinmc")
		if err != nil {
			t.Fatalf("ConstraintsByCore(pumpkinmc) = %v", err)
		}
		if len(pumpkin) == 0 {
			t.Error("no pumpkinmc constraints found")
		}

		hits, err := handle.SearchConstraints(ctx, "teleportAsync", 5)
		if err != nil {
			t.Fatalf("SearchConstraints() = %v", err)
		}
		if len(hits) == 0 {
			t.Fatal("SearchConstraints() returned no hits")
		}
		if hits[0].Item.ConstraintKey != "folia-teleport-async" {
			t.Errorf("top constraint hit = %q, want folia-teleport-async", hits[0].Item.ConstraintKey)
		}
		if hits[0].Authority.Tier != schema.TierPrimary {
			t.Errorf("constraint hit authority = %q", hits[0].Authority.Tier)
		}

		componentHits, err := handle.SearchConstraints(ctx, "data components", 10)
		if err != nil {
			t.Fatalf("SearchConstraints(data components) = %v", err)
		}
		if len(componentHits) == 0 {
			t.Fatal("no data component constraint hits")
		}
	})
}

func TestBuildWithoutPacketSchemas(t *testing.T) {
	result, _ := buildFixture(t, func(o *Options) { o.PacketSchemas = nil })
	if result.Counts.PacketsWithSchema != 0 {
		t.Errorf("packets with schema = %d, want 0", result.Counts.PacketsWithSchema)
	}
	if result.Counts.Packets != 9 {
		t.Errorf("packets = %d, want 9", result.Counts.Packets)
	}

	handle, err := db.OpenReadOnly(result.DatabasePath)
	if err != nil {
		t.Fatalf("OpenReadOnly() = %v", err)
	}
	defer handle.Close()
	packets, err := handle.PacketByName(context.Background(), testVersion, "minecraft:give_item")
	if err != nil {
		t.Fatalf("PacketByName() = %v", err)
	}
	if len(packets) != 1 {
		t.Fatalf("packets = %d, want 1", len(packets))
	}
	if packets[0].FieldCount != 0 || packets[0].FieldsJSON != "[]" {
		t.Errorf("packet without schema = %+v", packets[0])
	}
	if !strings.Contains(packets[0].Summary, "play clientbound packet minecraft:give_item") {
		t.Errorf("generated summary = %q", packets[0].Summary)
	}
}

func TestBuildRejectsInvalidOptions(t *testing.T) {
	base := func() Options {
		return testOptions(t, t.TempDir())
	}
	cases := map[string]func(*Options){
		"missing version":       func(o *Options) { o.MinecraftVersion = "" },
		"unsafe version":        func(o *Options) { o.MinecraftVersion = "../escape" },
		"missing reports":       func(o *Options) { o.ReportsDir = "" },
		"missing constraints":   func(o *Options) { o.ConstraintsDir = "" },
		"missing out":           func(o *Options) { o.OutDir = "" },
		"unsafe pack version":   func(o *Options) { o.PackVersion = "../1.0" },
		"absent reports dir":    func(o *Options) { o.ReportsDir = filepath.Join(t.TempDir(), "nope") },
		"reports is a file":     func(o *Options) { o.ReportsDir = fixturePath(t, "reports", ReportsPacketsFile) },
		"absent constraints":    func(o *Options) { o.ConstraintsDir = filepath.Join(t.TempDir(), "nope") },
		"absent packet schema":  func(o *Options) { o.PacketSchemas = []string{filepath.Join(t.TempDir(), "nope.json")} },
		"invalid packet schema": func(o *Options) { o.PacketSchemas = []string{fixturePath(t, "reports", ReportsPacketsFile)} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			opts := base()
			mutate(&opts)
			if _, err := Build(context.Background(), opts); err == nil {
				t.Fatal("Build() = nil error, want a failure")
			}
		})
	}
}

func TestBuildMissingReport(t *testing.T) {
	dir := t.TempDir()
	// Copy only registries.json so packets.json is missing.
	data, err := os.ReadFile(fixturePath(t, "reports", ReportsRegistriesFile))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ReportsRegistriesFile), data, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	opts := testOptions(t, t.TempDir())
	opts.ReportsDir = dir
	_, err = Build(context.Background(), opts)
	if !errors.Is(err, ErrMissingReport) {
		t.Fatalf("err = %v, want ErrMissingReport", err)
	}
	if !strings.Contains(err.Error(), ReportsPacketsFile) {
		t.Errorf("err = %v, want the missing file name", err)
	}
}

func TestWriteRejectsEmptyDataset(t *testing.T) {
	opts := testOptions(t, t.TempDir())
	if _, err := Write(context.Background(), Dataset{}, opts); !errors.Is(err, schema.ErrMissingField) {
		t.Fatalf("err = %v, want ErrMissingField", err)
	}
	ds := Dataset{MinecraftVersion: testVersion}
	if _, err := Write(context.Background(), ds, opts); !errors.Is(err, ErrEmptyDataset) {
		t.Fatalf("err = %v, want ErrEmptyDataset", err)
	}
}

func TestBuildHonoursSourceDateEpoch(t *testing.T) {
	t.Setenv(EnvSourceDateEpoch, "1735786445")
	opts := testOptions(t, t.TempDir())
	opts.GeneratedAt = time.Time{}
	if err := opts.normalize(); err != nil {
		t.Fatalf("normalize() = %v", err)
	}
	want := time.Unix(1735786445, 0).UTC()
	if !opts.GeneratedAt.Equal(want) {
		t.Fatalf("generated at = %s, want %s", opts.GeneratedAt, want)
	}
	if opts.Generator != "mc-spec-builder test" {
		t.Errorf("generator = %q", opts.Generator)
	}
}

func TestOptionsDefaults(t *testing.T) {
	opts := Options{
		MinecraftVersion: testVersion,
		ReportsDir:       fixturePath(t, "reports"),
		ConstraintsDir:   realConstraintsDir,
		OutDir:           t.TempDir(),
	}
	if err := opts.normalize(); err != nil {
		t.Fatalf("normalize() = %v", err)
	}
	if opts.PackVersion != DefaultPackVersion {
		t.Errorf("pack version = %q, want %q", opts.PackVersion, DefaultPackVersion)
	}
	if opts.Generator != DefaultGenerator {
		t.Errorf("generator = %q, want %q", opts.Generator, DefaultGenerator)
	}
	if opts.GeneratedAt.IsZero() {
		t.Error("generated at was not filled in")
	}
	if opts.GeneratedAt.Location() != time.UTC {
		t.Errorf("generated at location = %s, want UTC", opts.GeneratedAt.Location())
	}
}

func TestBuildIgnoresStaleOutputs(t *testing.T) {
	out := t.TempDir()
	opts := testOptions(t, out)
	// A leftover temporary database must not break the next build.
	stale := filepath.Join(out, ".tmp-"+testVersion+".db")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale file: %v", err)
	}
	if _, err := Build(context.Background(), opts); err != nil {
		t.Fatalf("Build() = %v", err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temporary file still present: %v", err)
	}
}
