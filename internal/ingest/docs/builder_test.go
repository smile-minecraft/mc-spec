package docs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// buildFixtureSymbols parses one source of every supported format so the
// builder test covers the whole pipeline.
func buildFixtureSymbols(t *testing.T) []Symbol {
	t.Helper()
	sources := []Source{
		{Path: "RegionScheduler.html", Module: ModuleFolia, CoreVersion: "1.20.4", Content: []byte(modernJavadoc)},
		{Path: "folia/scheduling-tasks.md", Module: ModuleFolia, CoreVersion: "1.20.4", Content: []byte(paperDocs)},
		{Path: "pumpkin.json", Module: ModulePumpkin, CoreVersion: "0.2.0", Content: []byte(rustdocSample)},
	}
	var symbols []Symbol
	for _, source := range sources {
		parsed, err := Parse(source)
		if err != nil {
			t.Fatalf("Parse(%s): %v", source.Path, err)
		}
		symbols = append(symbols, parsed...)
	}
	return symbols
}

func TestBuildDocsPack(t *testing.T) {
	ctx := context.Background()
	output := filepath.Join(t.TempDir(), "docs", "1.20.4.db")
	generated := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	result, err := Build(ctx, buildFixtureSymbols(t), BuildOptions{
		MinecraftVersion: "1.20.4",
		PackVersion:      "docs-2026.01",
		OutputPath:       output,
		GeneratedAt:      generated,
		Generator:        "mc-spec docs builder",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if result.Symbols != 14 {
		t.Fatalf("symbols = %d, want 14", result.Symbols)
	}
	if result.Deprecated != 3 {
		t.Errorf("deprecated = %d, want 3", result.Deprecated)
	}
	wantModules := []Module{ModuleFolia, ModulePumpkin}
	if len(result.Modules) != len(wantModules) {
		t.Fatalf("modules = %v, want %v", result.Modules, wantModules)
	}
	for i, want := range wantModules {
		if result.Modules[i] != want {
			t.Errorf("module %d = %q, want %q", i, result.Modules[i], want)
		}
	}

	checksum, err := cache.HashFile(output)
	if err != nil {
		t.Fatalf("HashFile: %v", err)
	}
	if result.SHA256 != checksum {
		t.Errorf("checksum = %q, want %q", result.SHA256, checksum)
	}
	if err := result.Artifact.Validate(); err != nil {
		t.Errorf("artifact invalid: %v", err)
	}
	if result.Artifact.SHA256 != checksum || result.Artifact.Kind != schema.PackDocs {
		t.Errorf("artifact = %+v", result.Artifact)
	}

	handle, err := db.OpenReadOnly(output)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer handle.Close()

	meta, err := handle.PackMetadata(ctx)
	if err != nil {
		t.Fatalf("PackMetadata: %v", err)
	}
	if meta.PackKind != schema.PackDocs {
		t.Errorf("pack kind = %q, want docs", meta.PackKind)
	}
	if meta.AuthorityTier != schema.TierSecondary {
		t.Errorf("authority tier = %q, want secondary", meta.AuthorityTier)
	}
	if meta.MaxReadLines != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", meta.MaxReadLines, schema.DefaultMaxReadLines)
	}
	if meta.PackVersion != "docs-2026.01" || meta.MinecraftVersion != "1.20.4" {
		t.Errorf("pack identity = %+v", meta)
	}
	if !meta.GeneratedAt.Equal(generated) {
		t.Errorf("generated at = %s, want %s", meta.GeneratedAt, generated)
	}
	if meta.License == "" || meta.Source == "" {
		t.Errorf("provenance missing: %+v", meta)
	}

	// The pack must be queryable through the shared FTS5 index.
	hits, err := handle.SearchAPISymbols(ctx, "region scheduler", 10)
	if err != nil {
		t.Fatalf("SearchAPISymbols: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("no search hits for region scheduler")
	}
	for _, hit := range hits {
		if hit.Item.AuthorityTier != schema.TierSecondary {
			t.Errorf("hit tier = %q, want secondary", hit.Item.AuthorityTier)
		}
		if hit.Item.MinecraftVersion != "1.20.4" {
			t.Errorf("hit version = %q", hit.Item.MinecraftVersion)
		}
	}

	// A deprecated symbol keeps its replacement advice and separates the
	// compact digest from the full documentation body.
	deprecated, err := handle.APISymbolsByName(ctx, "1.20.4", string(ModuleFolia), "getScheduler")
	if err != nil {
		t.Fatalf("APISymbolsByName: %v", err)
	}
	if len(deprecated) != 1 {
		t.Fatalf("got %d getScheduler symbols, want 1", len(deprecated))
	}
	symbol := deprecated[0]
	if !symbol.Deprecated {
		t.Error("getScheduler must be stored as deprecated")
	}
	if symbol.Replacement != "RegionScheduler" {
		t.Errorf("replacement = %q, want RegionScheduler", symbol.Replacement)
	}
	if symbol.DocSummary == "" || symbol.DocSummary == symbol.DocBody {
		t.Errorf("summary and body must be stored separately: summary=%q body=%q", symbol.DocSummary, symbol.DocBody)
	}
	if len(symbol.DocBody) <= len(symbol.DocSummary) {
		t.Errorf("body (%d bytes) must be longer than the summary (%d bytes)", len(symbol.DocBody), len(symbol.DocSummary))
	}

	// VACUUM leaves no free pages behind.
	var free int
	if err := handle.SQL().QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free); err != nil {
		t.Fatalf("freelist_count: %v", err)
	}
	if free != 0 {
		t.Errorf("freelist_count = %d after VACUUM, want 0", free)
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	generated := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	options := func(name string) BuildOptions {
		return BuildOptions{
			MinecraftVersion: "1.20.4",
			PackVersion:      "docs-2026.01",
			OutputPath:       filepath.Join(dir, name),
			GeneratedAt:      generated,
			Generator:        "mc-spec docs builder",
		}
	}

	symbols := buildFixtureSymbols(t)
	first, err := Build(ctx, symbols, options("first.db"))
	if err != nil {
		t.Fatalf("first Build: %v", err)
	}
	// Reverse the input order: the pack must still be byte identical.
	reversed := make([]Symbol, 0, len(symbols))
	for i := len(symbols) - 1; i >= 0; i-- {
		reversed = append(reversed, symbols[i])
	}
	second, err := Build(ctx, reversed, options("second.db"))
	if err != nil {
		t.Fatalf("second Build: %v", err)
	}
	if first.SHA256 != second.SHA256 {
		t.Errorf("checksums differ: %s vs %s", first.SHA256, second.SHA256)
	}
	if first.SizeBytes != second.SizeBytes {
		t.Errorf("sizes differ: %d vs %d", first.SizeBytes, second.SizeBytes)
	}
}

func TestBuildRejectsIncompleteOptions(t *testing.T) {
	ctx := context.Background()
	symbols := buildFixtureSymbols(t)

	cases := map[string]struct {
		options BuildOptions
		want    error
	}{
		"missing version": {BuildOptions{PackVersion: "1", OutputPath: "x.db"}, ErrMissingVersion},
		"missing pack":    {BuildOptions{MinecraftVersion: "1.20.4", OutputPath: "x.db"}, ErrMissingPackVersion},
		"missing output":  {BuildOptions{MinecraftVersion: "1.20.4", PackVersion: "1"}, ErrMissingOutput},
	}
	for name, tc := range cases {
		if _, err := Build(ctx, symbols, tc.options); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := Build(ctx, nil, BuildOptions{
		MinecraftVersion: "1.20.4", PackVersion: "1", OutputPath: filepath.Join(t.TempDir(), "empty.db"),
	}); err == nil {
		t.Error("expected an error when there is nothing to package")
	}
}

func TestBuildDeduplicatesSymbols(t *testing.T) {
	ctx := context.Background()
	symbols := buildFixtureSymbols(t)
	duplicate := append([]Symbol{}, symbols...)
	// The same page parsed twice must not produce two rows.
	duplicate = append(duplicate, symbols...)

	result, err := Build(ctx, duplicate, BuildOptions{
		MinecraftVersion: "1.20.4",
		PackVersion:      "docs-2026.01",
		OutputPath:       filepath.Join(t.TempDir(), "docs.db"),
		GeneratedAt:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if result.Symbols != 14 {
		t.Errorf("symbols = %d, want 14 after deduplication", result.Symbols)
	}
}

func TestCollectDir(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	write("api/RegionScheduler.html", modernJavadoc)
	write("guides/scheduling-tasks.md", paperDocs)
	write("crate.json", rustdocSample)
	write("notes.txt", "ignored")

	symbols, err := CollectDir(ctx, root, CollectOptions{
		Module:      ModuleFolia,
		CoreVersion: "1.20.4",
		BaseURL:     "https://docs.papermc.io/folia/",
	})
	if err != nil {
		t.Fatalf("CollectDir: %v", err)
	}
	if len(symbols) != 14 {
		t.Fatalf("symbols = %d, want 14", len(symbols))
	}
	foundURL := false
	for _, symbol := range symbols {
		if symbol.Module != ModuleFolia {
			t.Errorf("module = %q, want %q", symbol.Module, ModuleFolia)
		}
		if symbol.SourceURL == "https://docs.papermc.io/folia/api/RegionScheduler.html" {
			foundURL = true
		}
	}
	if !foundURL {
		t.Error("CollectDir did not derive the source URL of a collected page")
	}

	if _, err := CollectDir(ctx, filepath.Join(root, "missing"), CollectOptions{Module: ModulePaper}); err == nil {
		t.Error("expected an error for a missing directory")
	}
}
