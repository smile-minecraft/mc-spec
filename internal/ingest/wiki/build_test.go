package wiki

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// buildFixture writes the damage fixture into a pack and returns the result.
func buildFixture(t *testing.T, opts BuildOptions) (BuildResult, string) {
	t.Helper()
	dir := t.TempDir()
	if opts.OutputPath == "" {
		opts.OutputPath = filepath.Join(dir, "wiki.db")
	}
	if opts.MinecraftVersion == "" {
		opts.MinecraftVersion = "1.21"
	}
	if opts.PackVersion == "" {
		opts.PackVersion = "2026.01"
	}
	pages := []Page{
		{Title: "Damage", Wikitext: readFixture(t, "damage.wikitext")},
		{Title: "Java Edition protocol", Origin: OriginWikiVG, Wikitext: readFixture(t, "protocol.wikitext")},
	}
	result, err := Build(context.Background(), pages, opts)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	return result, opts.OutputPath
}

func TestBuildCreatesQueryablePack(t *testing.T) {
	result, path := buildFixture(t, BuildOptions{})

	if result.PageCount != 2 {
		t.Errorf("page count = %d, want 2", result.PageCount)
	}
	if result.SectionCount == 0 {
		t.Fatal("pack has no sections")
	}
	if result.SizeBytes <= 0 {
		t.Errorf("size = %d, want a non-empty pack", result.SizeBytes)
	}
	digest, err := cache.HashFile(path)
	if err != nil {
		t.Fatalf("HashFile() error = %v", err)
	}
	if digest != result.SHA256 {
		t.Errorf("SHA256 = %q, want %q", result.SHA256, digest)
	}

	// The pack must be a single file: no write ahead log or shared memory file.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + suffix); err == nil {
			t.Errorf("pack left a stray %s file behind", suffix)
		}
	}

	database, err := db.OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly() error = %v", err)
	}
	defer func() { _ = database.Close() }()

	meta, err := database.PackMetadata(context.Background())
	if err != nil {
		t.Fatalf("PackMetadata() error = %v", err)
	}
	if meta.PackKind != schema.PackWiki {
		t.Errorf("pack kind = %q, want %q", meta.PackKind, schema.PackWiki)
	}
	if meta.MinecraftVersion != "1.21" {
		t.Errorf("version = %q, want 1.21", meta.MinecraftVersion)
	}
	if meta.PackVersion != "2026.01" {
		t.Errorf("pack version = %q, want 2026.01", meta.PackVersion)
	}
	if meta.License != schema.LicenseWikiCCBYSA {
		t.Errorf("license = %q, want %q", meta.License, schema.LicenseWikiCCBYSA)
	}
	if meta.AuthorityTier != schema.TierSecondary {
		t.Errorf("tier = %q, want %q", meta.AuthorityTier, schema.TierSecondary)
	}
	if meta.MaxReadLines != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", meta.MaxReadLines, schema.DefaultMaxReadLines)
	}
	if meta.Generator != DefaultGenerator {
		t.Errorf("generator = %q, want %q", meta.Generator, DefaultGenerator)
	}
	if meta.LicenseURL != DefaultLicenseURL {
		t.Errorf("license url = %q, want %q", meta.LicenseURL, DefaultLicenseURL)
	}

	var count int
	if err := database.SQL().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+schema.TableWikiSections).Scan(&count); err != nil {
		t.Fatalf("count sections: %v", err)
	}
	if count != result.SectionCount {
		t.Errorf("pack holds %d sections, result reported %d", count, result.SectionCount)
	}

	var journal string
	if err := database.SQL().QueryRowContext(context.Background(), "PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatalf("journal mode: %v", err)
	}
	if strings.EqualFold(journal, "wal") {
		t.Errorf("pack journal mode = %q, want a single file mode", journal)
	}

	hits, err := database.SearchWikiSections(context.Background(), "armor defense", 5)
	if err != nil {
		t.Fatalf("SearchWikiSections() error = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("search returned no hits for the damage fixture")
	}
	found := false
	for _, hit := range hits {
		if hit.Item.Page == "Damage" && hit.Item.Section == "Armor defense" {
			found = true
			if hit.Item.License != schema.LicenseWikiCCBYSA {
				t.Errorf("hit license = %q, want %q", hit.Item.License, schema.LicenseWikiCCBYSA)
			}
			if hit.Item.AuthorityTier != schema.TierSecondary {
				t.Errorf("hit tier = %q, want %q", hit.Item.AuthorityTier, schema.TierSecondary)
			}
			if !strings.Contains(hit.Item.SourceURL, "https://minecraft.wiki/w/Damage") {
				t.Errorf("hit source url = %q", hit.Item.SourceURL)
			}
			if hit.Item.Summary == "" {
				t.Error("hit has no summary")
			}
		}
	}
	if !found {
		t.Errorf("search hits do not contain Damage > Armor defense: %+v", hits)
	}

	row, err := database.WikiSection(context.Background(), "1.21", "Damage", "Armor defense")
	if err != nil {
		t.Fatalf("WikiSection() error = %v", err)
	}
	if !strings.Contains(row.Content, "CombatRules.getDamageAfterAbsorb") {
		t.Errorf("stored section lost its code sample:\n%s", row.Content)
	}
	if strings.Contains(row.Content, "Bedrock") {
		t.Errorf("stored section leaked Bedrock content:\n%s", row.Content)
	}
}

func TestBuildFromDumpStreamsPages(t *testing.T) {
	dir := t.TempDir()
	result, err := BuildFromDump(context.Background(), strings.NewReader(sampleDump), DumpOptions{}, BuildOptions{
		OutputPath:       filepath.Join(dir, "wiki.db"),
		MinecraftVersion: "1.21",
		PackVersion:      "2026.01",
	})
	if err != nil {
		t.Fatalf("BuildFromDump() error = %v", err)
	}
	if result.DumpStats == nil {
		t.Fatal("BuildFromDump() did not report dump stats")
	}
	if result.DumpStats.PagesEmitted != 2 {
		t.Errorf("emitted = %d pages, want 2", result.DumpStats.PagesEmitted)
	}
	if result.PageCount != 2 {
		t.Errorf("page count = %d, want 2", result.PageCount)
	}
	if result.SectionCount != 2 {
		t.Errorf("section count = %d, want 2 (one lead section per page)", result.SectionCount)
	}
	if _, err := os.Stat(result.OutputPath); err != nil {
		t.Fatalf("pack was not written: %v", err)
	}
}

func TestBuildVacuumCompressesThePack(t *testing.T) {
	vacuumed, vacuumedPath := buildFixture(t, BuildOptions{})
	raw, rawPath := buildFixture(t, BuildOptions{SkipVacuum: true})
	if vacuumed.SizeBytes > raw.SizeBytes {
		t.Errorf("vacuumed pack is %d bytes, larger than the raw pack (%d bytes)", vacuumed.SizeBytes, raw.SizeBytes)
	}
	for _, path := range []string{vacuumedPath, rawPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing pack %s: %v", path, err)
		}
	}
}

func TestBuildBatchesSections(t *testing.T) {
	dir := t.TempDir()
	result, err := Build(context.Background(), []Page{
		{Title: "Damage", Wikitext: readFixture(t, "damage.wikitext")},
		{Title: "Java Edition protocol", Origin: OriginWikiVG, Wikitext: readFixture(t, "protocol.wikitext")},
	}, BuildOptions{
		OutputPath:       filepath.Join(dir, "wiki.db"),
		MinecraftVersion: "1.21",
		PackVersion:      "2026.01",
		BatchSize:        1,
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if result.SectionCount < 5 {
		t.Fatalf("section count = %d, want every section of both fixtures", result.SectionCount)
	}
}

func TestBuildValidationErrors(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		opts BuildOptions
	}{
		{"no output path", BuildOptions{MinecraftVersion: "1.21", PackVersion: "1"}},
		{"no minecraft version", BuildOptions{OutputPath: filepath.Join(dir, "a.db"), PackVersion: "1"}},
		{"no pack version", BuildOptions{OutputPath: filepath.Join(dir, "b.db"), MinecraftVersion: "1.21"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Build(context.Background(), nil, tc.opts); err == nil {
				t.Fatal("Build() accepted invalid options")
			}
		})
	}
}

func TestBuildPropagatesFeedErrors(t *testing.T) {
	dir := t.TempDir()
	_, err := BuildFromDump(context.Background(), strings.NewReader("<mediawiki><page>"), DumpOptions{}, BuildOptions{
		OutputPath:       filepath.Join(dir, "wiki.db"),
		MinecraftVersion: "1.21",
		PackVersion:      "2026.01",
	})
	if err == nil {
		t.Fatal("BuildFromDump() accepted a truncated dump")
	}
}
