package wiki

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// updateGolden rewrites the golden files instead of comparing them.
var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata")

// readFixture loads one wikitext fixture.
func readFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return string(data)
}

// renderGolden renders the chunk list as a reviewable manifest.
func renderGolden(sections []schema.WikiSection) string {
	var b strings.Builder
	for _, section := range sections {
		fmt.Fprintf(&b, "\n=== SECTION %d ===\n", section.Ordinal)
		fmt.Fprintf(&b, "path: %s\n", pathOf(section.Page, section.Section))
		fmt.Fprintf(&b, "section: %s\n", section.Section)
		fmt.Fprintf(&b, "anchor: %s\n", section.Anchor)
		fmt.Fprintf(&b, "depth: %d\n", section.Depth)
		fmt.Fprintf(&b, "lines: %d\n", section.LineCount)
		fmt.Fprintf(&b, "summary: %s\n", section.Summary)
		fmt.Fprintf(&b, "source: %s\n", section.Source)
		fmt.Fprintf(&b, "source_url: %s\n", section.SourceURL)
		fmt.Fprintf(&b, "license: %s\n", section.License)
		fmt.Fprintf(&b, "tier: %s\n", section.AuthorityTier)
		b.WriteString("--- content ---\n")
		b.WriteString(section.Content)
		b.WriteString("\n--- end ---\n")
	}
	return strings.TrimLeft(b.String(), "\n")
}

// pathOf renders the Page > Section path of a chunk.
func pathOf(page, section string) string {
	if section == "" {
		return page
	}
	return page + sectionPathSeparator + section
}

// compareGolden compares got against testdata/name, rewriting it on -update.
func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		t.Logf("updated %s", path)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	if string(want) != got {
		t.Fatalf("golden %s does not match the cleaned output.\nRun go test ./internal/ingest/wiki -update to refresh it.\n--- got ---\n%s", name, got)
	}
}

func TestGoldenDamagePage(t *testing.T) {
	page := Page{Title: "Damage", Wikitext: readFixture(t, "damage.wikitext")}
	sections := chunk(t, page, ChunkOptions{})
	if len(sections) == 0 {
		t.Fatal("chunking the damage fixture produced no sections")
	}

	compareGolden(t, "damage.golden.md", renderGolden(sections))

	wantPaths := []string{
		"Damage",
		"Damage > Damage types",
		"Damage > Armor defense",
		"Damage > Armor defense > Toughness",
		"Damage > Armor defense > Protection enchantment",
	}
	if len(sections) != len(wantPaths) {
		for _, section := range sections {
			t.Logf("section: %q", pathOf(section.Page, section.Section))
		}
		t.Fatalf("got %d sections, want %d", len(sections), len(wantPaths))
	}
	for i, want := range wantPaths {
		if got := pathOf(sections[i].Page, sections[i].Section); got != want {
			t.Errorf("section %d path = %q, want %q", i, got, want)
		}
	}

	joined := joinSections(sections)
	// Noise sections are gone.
	for _, needle := range []string{
		"Bedrock", "Pocket", "Trivia", "Gallery", "Heart.png", "Damage particles",
		"History", "Added armor toughness", "issue list", "references", "Navbox",
		"Category:Mechanics", "zh:", "about|the damage mechanic",
	} {
		if strings.Contains(joined, needle) {
			t.Errorf("noise %q survived the cleaning pipeline", needle)
		}
	}
	// Java Edition mechanics, formulas and technical tables are kept.
	for _, needle := range []string{
		"**Damage** is the means by which health is reduced",
		"| Property | Value |",
		"| Hardness | 2 |",
		"| Source | Damage | Bypasses armor |",
		"| Lava | 4 per half second | No |",
		"damage = damage \\times",
		"```java",
		"CombatRules.getDamageAfterAbsorb",
		"`armor + 4 * toughness`",
		"- Protection reduces damage by 4% per level.",
	} {
		if !strings.Contains(joined, needle) {
			t.Errorf("technical content %q is missing from the cleaned output", needle)
		}
	}

	// Every chunk carries its attribution.
	for i, section := range sections {
		if section.License != schema.LicenseWikiCCBYSA {
			t.Errorf("section %d license = %q", i, section.License)
		}
		if section.AuthorityTier != schema.TierSecondary {
			t.Errorf("section %d tier = %q", i, section.AuthorityTier)
		}
		if section.Page != "Damage" {
			t.Errorf("section %d page = %q", i, section.Page)
		}
		if section.SourceURL == "" || !strings.HasPrefix(section.SourceURL, PageBaseURL) {
			t.Errorf("section %d source url = %q", i, section.SourceURL)
		}
		if section.Summary == "" {
			t.Errorf("section %d has no summary", i)
		}
	}
}

func TestGoldenProtocolPage(t *testing.T) {
	page := Page{Title: "Java Edition protocol", Origin: OriginWikiVG, Wikitext: readFixture(t, "protocol.wikitext")}
	sections := chunk(t, page, ChunkOptions{})
	if len(sections) == 0 {
		t.Fatal("chunking the protocol fixture produced no sections")
	}

	compareGolden(t, "protocol.golden.md", renderGolden(sections))

	joined := joinSections(sections)
	for _, needle := range []string{"History", "Added packet compression", "Bedrock", "RakNet", "Protocol navigation", "Category:Protocol"} {
		if strings.Contains(joined, needle) {
			t.Errorf("noise %q survived the cleaning pipeline", needle)
		}
	}
	for _, needle := range []string{
		"| Type | Size | Notes |",
		"| VarInt | 1-5 bytes | Variable length integer |",
		"| Packet ID | State | Bound To | Field Name | Field Type | Notes |",
		"```python",
		"def handshake(protocol, host, port):",
		"zlib",
	} {
		if !strings.Contains(joined, needle) {
			t.Errorf("protocol content %q is missing from the cleaned output", needle)
		}
	}
	for _, section := range sections {
		if section.Source != SourceNameWikiVG {
			t.Errorf("section %q source = %q, want %q", section.Section, section.Source, SourceNameWikiVG)
		}
	}
}

// joinSections concatenates every cleaned chunk of a page.
func joinSections(sections []schema.WikiSection) string {
	var b strings.Builder
	for _, section := range sections {
		b.WriteString(section.Content)
		b.WriteString("\n")
	}
	return b.String()
}
