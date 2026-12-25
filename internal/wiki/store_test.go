package wiki

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/db"
	ingest "github.com/smile-minecraft/mc-spec/internal/ingest/wiki"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// fixturePage reads one wikitext fixture of the ingest package.
func fixturePage(t *testing.T, name, title string, origin ingest.Origin) ingest.Page {
	t.Helper()
	path := filepath.Join("..", "ingest", "wiki", "testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return ingest.Page{Title: title, Origin: origin, Wikitext: string(data)}
}

// buildPack writes a small wiki pack and opens it with a Store.
func buildPack(t *testing.T, pages []ingest.Page) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wiki.db")
	if _, err := ingest.Build(context.Background(), pages, ingest.BuildOptions{
		OutputPath:       path,
		MinecraftVersion: "1.21",
		PackVersion:      "2026.01",
	}); err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestStoreSearchReturnsAttributedSummaries(t *testing.T) {
	store := buildPack(t, []ingest.Page{
		fixturePage(t, "damage.wikitext", "Damage", ingest.OriginMinecraftWiki),
		fixturePage(t, "protocol.wikitext", "Java Edition protocol", ingest.OriginWikiVG),
	})

	results, err := store.Search(context.Background(), "armor defense", 5)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(results) == 0 {
		t.Fatal("Search() returned no results")
	}

	found := false
	for _, result := range results {
		if result.Page == "" {
			t.Errorf("result lost its attribution: %+v", result)
		}
		if result.License != License {
			t.Errorf("result license = %q, want %q", result.License, License)
		}
		if result.Authority.Tier != AuthorityTier {
			t.Errorf("result tier = %q, want %q", result.Authority.Tier, AuthorityTier)
		}
		if result.Authority.License != License {
			t.Errorf("authority license = %q, want %q", result.Authority.License, License)
		}
		if result.Authority.Source == "" {
			t.Error("result has no authority source")
		}
		if !strings.HasPrefix(result.SourceURL, "https://minecraft.wiki/w/") {
			t.Errorf("result source url = %q", result.SourceURL)
		}
		if result.Summary == "" {
			t.Errorf("result %q has no summary", result.Path)
		}
		if result.Page == "Damage" && result.Section == "Armor defense" {
			found = true
			if result.Path != "Damage > Armor defense" {
				t.Errorf("path = %q, want Damage > Armor defense", result.Path)
			}
			if result.Anchor != "Armor_defense" {
				t.Errorf("anchor = %q, want Armor_defense", result.Anchor)
			}
		}
	}
	if !found {
		t.Fatalf("search did not return Damage > Armor defense: %+v", results)
	}
}

func TestStoreReadSectionReturnsCleanedMarkdown(t *testing.T) {
	store := buildPack(t, []ingest.Page{
		fixturePage(t, "damage.wikitext", "Damage", ingest.OriginMinecraftWiki),
	})

	section, err := store.ReadSection(context.Background(), "Damage", "Armor defense", 0)
	if err != nil {
		t.Fatalf("ReadSection() error = %v", err)
	}
	if section.Path != "Damage > Armor defense" {
		t.Errorf("path = %q", section.Path)
	}
	if section.MaxLines != DefaultMaxReadLines {
		t.Errorf("max lines = %d, want %d", section.MaxLines, DefaultMaxReadLines)
	}
	if section.Truncated {
		t.Error("a short section must not be truncated")
	}
	if section.TotalLines <= 0 {
		t.Errorf("total lines = %d, want the full line count", section.TotalLines)
	}
	if got := strings.Count(section.Content, "\n") + 1; got != section.TotalLines {
		t.Errorf("content has %d lines, want %d", got, section.TotalLines)
	}
	for _, want := range []string{"CombatRules.getDamageAfterAbsorb", "damage = damage \\times", "```java"} {
		if !strings.Contains(section.Content, want) {
			t.Errorf("content is missing %q:\n%s", want, section.Content)
		}
	}
	for _, unwanted := range []string{"Bedrock", "Trivia", "Gallery", "History"} {
		if strings.Contains(section.Content, unwanted) {
			t.Errorf("content leaked %q:\n%s", unwanted, section.Content)
		}
	}
	if section.License != License {
		t.Errorf("license = %q, want %q", section.License, License)
	}
	if section.Authority.Tier != AuthorityTier {
		t.Errorf("tier = %q, want %q", section.Authority.Tier, AuthorityTier)
	}
	if section.Authority.License != License {
		t.Errorf("authority license = %q, want %q", section.Authority.License, License)
	}
	if section.Authority.SourceURL != section.SourceURL {
		t.Errorf("authority source url = %q, want %q", section.Authority.SourceURL, section.SourceURL)
	}
}

func TestStoreReadSectionTruncates(t *testing.T) {
	body := make([]string, 0, 200)
	for i := 0; i < 200; i++ {
		body = append(body, "- rule "+strings.Repeat("x", 3))
	}
	store := buildPack(t, []ingest.Page{{
		Title:    "Long page",
		Wikitext: "== Rules ==\n" + strings.Join(body, "\n") + "\n",
	}})

	section, err := store.ReadSection(context.Background(), "Long page", "Rules", 10)
	if err != nil {
		t.Fatalf("ReadSection() error = %v", err)
	}
	if !section.Truncated {
		t.Fatal("a long section must be reported as truncated")
	}
	if section.MaxLines != 10 {
		t.Errorf("max lines = %d, want 10", section.MaxLines)
	}
	if got := strings.Count(section.Content, "\n") + 1; got != 10 {
		t.Errorf("content has %d lines, want 10", got)
	}
	if section.TotalLines <= 10 {
		t.Errorf("total lines = %d, want the untruncated line count", section.TotalLines)
	}
	if section.License != License {
		t.Errorf("truncated result lost its license: %q", section.License)
	}

	defaultBudget, err := store.ReadSection(context.Background(), "Long page", "Rules", 0)
	if err != nil {
		t.Fatalf("ReadSection() error = %v", err)
	}
	if defaultBudget.MaxLines != DefaultMaxReadLines {
		t.Errorf("default max lines = %d, want %d", defaultBudget.MaxLines, DefaultMaxReadLines)
	}
	if !defaultBudget.Truncated {
		t.Error("a 200 line section must be truncated at the default budget")
	}
}

func TestStoreReadSectionNotFound(t *testing.T) {
	store := buildPack(t, []ingest.Page{
		fixturePage(t, "damage.wikitext", "Damage", ingest.OriginMinecraftWiki),
	})
	if _, err := store.ReadSection(context.Background(), "Damage", "Nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if _, err := store.ReadSection(context.Background(), "Nope", "", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if _, err := store.ReadSection(context.Background(), "  ", "", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound for an empty page", err)
	}
}

func TestStoreSearchRejectsEmptyQuery(t *testing.T) {
	store := buildPack(t, []ingest.Page{
		fixturePage(t, "damage.wikitext", "Damage", ingest.OriginMinecraftWiki),
	})
	if _, err := store.Search(context.Background(), "   ", 5); !errors.Is(err, ErrEmptyQuery) {
		t.Fatalf("error = %v, want ErrEmptyQuery", err)
	}
}

func TestStoreExposesPackMetadata(t *testing.T) {
	store := buildPack(t, []ingest.Page{
		fixturePage(t, "damage.wikitext", "Damage", ingest.OriginMinecraftWiki),
	})
	meta := store.Metadata()
	if meta.PackKind != schema.PackWiki {
		t.Errorf("pack kind = %q", meta.PackKind)
	}
	if meta.License != schema.LicenseWikiCCBYSA {
		t.Errorf("license = %q", meta.License)
	}
	if store.MaxReadLines() != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", store.MaxReadLines(), schema.DefaultMaxReadLines)
	}
	authority := store.Authority()
	if authority.Tier != AuthorityTier {
		t.Errorf("authority tier = %q, want %q", authority.Tier, AuthorityTier)
	}
	if authority.License != License {
		t.Errorf("authority license = %q, want %q", authority.License, License)
	}
}

func TestStoreRejectsNonWikiPack(t *testing.T) {
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory() error = %v", err)
	}
	defer func() { _ = database.Close() }()
	meta := schema.NewPackMetadata(schema.PackCore, "1.21", "2026.01")
	if err := database.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata() error = %v", err)
	}
	if _, err := New(database); !errors.Is(err, ErrNotWikiPack) {
		t.Fatalf("error = %v, want ErrNotWikiPack", err)
	}
}

func TestNewRejectsNilHandle(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("New(nil) must fail")
	}
}

func TestOpenMissingPack(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("Open() accepted a missing pack")
	}
}

func TestSourceURLFallsBackToThePageURL(t *testing.T) {
	store := &Store{meta: schema.NewPackMetadata(schema.PackWiki, "1.21", "2026.01")}
	got := store.sourceURL(schema.WikiSection{Page: "Java Edition protocol", Anchor: "Data_types"})
	want := "https://minecraft.wiki/w/Java_Edition_protocol#Data_types"
	if got != want {
		t.Errorf("sourceURL() = %q, want %q", got, want)
	}
	if got := store.sourceURL(schema.WikiSection{Page: "Damage"}); got != "https://minecraft.wiki/w/Damage" {
		t.Errorf("sourceURL() = %q, want the bare page url", got)
	}
	if got := licenseOf(""); got != License {
		t.Errorf("licenseOf(\"\") = %q, want %q", got, License)
	}
	if got := licenseOf("CC0"); got != "CC0" {
		t.Errorf("licenseOf() rewrote an explicit license: %q", got)
	}
}

func TestPath(t *testing.T) {
	if got := Path("Damage", "Armor defense"); got != "Damage > Armor defense" {
		t.Errorf("Path() = %q", got)
	}
	if got := Path("Damage", ""); got != "Damage" {
		t.Errorf("Path() = %q", got)
	}
}
