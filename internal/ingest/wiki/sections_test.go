package wiki

import (
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// chunk is a test helper that chunks one page with the default options.
func chunk(t *testing.T, page Page, opts ChunkOptions) []schema.WikiSection {
	t.Helper()
	if opts.MinecraftVersion == "" {
		opts.MinecraftVersion = "1.21"
	}
	return NewCleaner().Chunk(page, opts)
}

func TestSplitSections(t *testing.T) {
	wikitext := strings.Join([]string{
		"Lead text.",
		"== Damage types ==",
		"Table goes here.",
		"=== Armor defense ===",
		"Formula goes here.",
		"<syntaxhighlight lang=\"java\">",
		"== not a heading ==",
		"</syntaxhighlight>",
		"== Trivia ==",
		"* Nothing.",
	}, "\n")

	sections := SplitSections(wikitext)
	if len(sections) != 4 {
		t.Fatalf("SplitSections() returned %d sections, want 4", len(sections))
	}
	wantTitles := []string{"", "Damage types", "Armor defense", "Trivia"}
	wantLevels := []int{0, 2, 3, 2}
	for i, section := range sections {
		if section.Title != wantTitles[i] || section.Level != wantLevels[i] {
			t.Errorf("section %d = (%q, %d), want (%q, %d)", i, section.Title, section.Level, wantTitles[i], wantLevels[i])
		}
	}
	if !strings.Contains(sections[2].Body, "== not a heading ==") {
		t.Errorf("heading inside a code block was split out:\n%s", sections[2].Body)
	}
}

func TestChunkBuildsHierarchy(t *testing.T) {
	page := Page{
		Title: "Damage",
		Wikitext: strings.Join([]string{
			"Lead line.",
			"",
			"== Armor defense ==",
			"Armor reduces damage.",
			"",
			"=== Toughness ===",
			"Toughness helps.",
		}, "\n"),
	}

	sections := chunk(t, page, ChunkOptions{})
	if len(sections) != 3 {
		t.Fatalf("Chunk() returned %d sections, want 3", len(sections))
	}

	want := []struct {
		section string
		anchor  string
		url     string
		depth   int
		ordinal int
		summary string
	}{
		{"", "", "https://minecraft.wiki/w/Damage", 0, 0, "Lead line."},
		{"Armor defense", "Armor_defense", "https://minecraft.wiki/w/Damage#Armor_defense", 1, 1, "Armor reduces damage."},
		{"Armor defense > Toughness", "Toughness", "https://minecraft.wiki/w/Damage#Toughness", 2, 2, "Toughness helps."},
	}
	for i, wantSection := range want {
		got := sections[i]
		if got.Section != wantSection.section {
			t.Errorf("section %d = %q, want %q", i, got.Section, wantSection.section)
		}
		if got.Anchor != wantSection.anchor {
			t.Errorf("section %d anchor = %q, want %q", i, got.Anchor, wantSection.anchor)
		}
		if got.SourceURL != wantSection.url {
			t.Errorf("section %d url = %q, want %q", i, got.SourceURL, wantSection.url)
		}
		if got.Depth != wantSection.depth {
			t.Errorf("section %d depth = %d, want %d", i, got.Depth, wantSection.depth)
		}
		if got.Ordinal != wantSection.ordinal {
			t.Errorf("section %d ordinal = %d, want %d", i, got.Ordinal, wantSection.ordinal)
		}
		if got.Summary != wantSection.summary {
			t.Errorf("section %d summary = %q, want %q", i, got.Summary, wantSection.summary)
		}
		if got.Page != "Damage" {
			t.Errorf("section %d page = %q, want Damage", i, got.Page)
		}
		if got.License != schema.LicenseWikiCCBYSA {
			t.Errorf("section %d license = %q, want %q", i, got.License, schema.LicenseWikiCCBYSA)
		}
		if got.AuthorityTier != schema.TierSecondary {
			t.Errorf("section %d tier = %q, want %q", i, got.AuthorityTier, schema.TierSecondary)
		}
		if got.MinecraftVersion != "1.21" {
			t.Errorf("section %d version = %q, want 1.21", i, got.MinecraftVersion)
		}
		if got.Source != SourceName {
			t.Errorf("section %d source = %q, want %q", i, got.Source, SourceName)
		}
		if got.LineCount != 1 {
			t.Errorf("section %d line count = %d, want 1", i, got.LineCount)
		}
	}
}

func TestChunkDropsNoiseSections(t *testing.T) {
	page := Page{
		Title: "Damage",
		Wikitext: strings.Join([]string{
			"Lead line.",
			"== Mechanics ==",
			"Damage is applied every tick.",
			"== Bedrock Edition ==",
			"Bedrock only body.",
			"== Trivia ==",
			"* Creepers were added in Alpha.",
			"== Gallery ==",
			"<gallery>",
			"File:Heart.png|A health bar",
			"</gallery>",
			"=== Nested gallery note ===",
			"This subsection belongs to the gallery.",
			"== History ==",
			"{| class=\"wikitable\"",
			"! Version !! Change",
			"|-",
			"| 1.0 || Added armor",
			"|}",
			"== Issues ==",
			"{{issue list}}",
			"== References ==",
			"<references />",
			"== External links ==",
			"* [https://example.com Example]",
			"== Navigation ==",
			"{{Navbox mechanics}}",
		}, "\n"),
	}

	sections := chunk(t, page, ChunkOptions{})
	if len(sections) != 2 {
		for _, section := range sections {
			t.Logf("kept section: %q", section.Section)
		}
		t.Fatalf("Chunk() returned %d sections, want 2", len(sections))
	}
	if sections[1].Section != "Mechanics" {
		t.Fatalf("kept section = %q, want Mechanics", sections[1].Section)
	}
	body := sections[1].Content
	if body != "Damage is applied every tick." {
		t.Fatalf("Mechanics body = %q", body)
	}
	all := sections[0].Content + sections[1].Content
	for _, needle := range []string{"Bedrock", "Trivia", "Creepers", "Heart.png", "History", "Added armor", "Issues", "References", "Example", "Navbox"} {
		if strings.Contains(all, needle) {
			t.Errorf("noise %q survived chunking", needle)
		}
	}
}

func TestChunkSkipsEmptySections(t *testing.T) {
	page := Page{
		Title:    "Damage",
		Wikitext: "== Empty ==\n\n== Filled ==\nReal content.\n",
	}
	sections := chunk(t, page, ChunkOptions{})
	if len(sections) != 1 {
		t.Fatalf("Chunk() returned %d sections, want 1", len(sections))
	}
	if sections[0].Section != "Filled" {
		t.Fatalf("section = %q, want Filled", sections[0].Section)
	}
}

func TestChunkSplitsLongSections(t *testing.T) {
	body := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		body = append(body, "- line "+strings.Repeat("x", 4))
	}
	page := Page{
		Title:    "Damage",
		Wikitext: "== Formula ==\n" + strings.Join(body, "\n") + "\n",
	}

	sections := chunk(t, page, ChunkOptions{MaxChunkLines: 10})
	if len(sections) != 3 {
		t.Fatalf("Chunk() returned %d sections, want 3 parts", len(sections))
	}
	wantNames := []string{"Formula (part 1)", "Formula (part 2)", "Formula (part 3)"}
	wantLines := []int{10, 10, 5}
	for i, section := range sections {
		if section.Section != wantNames[i] {
			t.Errorf("part %d name = %q, want %q", i, section.Section, wantNames[i])
		}
		if section.LineCount != wantLines[i] {
			t.Errorf("part %d lines = %d, want %d", i, section.LineCount, wantLines[i])
		}
		if section.Ordinal != i {
			t.Errorf("part %d ordinal = %d, want %d", i, section.Ordinal, i)
		}
		if section.Depth != 1 {
			t.Errorf("part %d depth = %d, want 1", i, section.Depth)
		}
		if section.License != schema.LicenseWikiCCBYSA {
			t.Errorf("part %d lost its license", i)
		}
	}
}

func TestChunkMarksWikiVGOrigin(t *testing.T) {
	page := Page{
		Title:    "Java Edition protocol",
		Origin:   OriginWikiVG,
		Wikitext: "== Data types ==\nBoolean is one byte.\n",
	}
	sections := chunk(t, page, ChunkOptions{})
	if len(sections) != 1 {
		t.Fatalf("Chunk() returned %d sections, want 1", len(sections))
	}
	if sections[0].Source != SourceNameWikiVG {
		t.Fatalf("source = %q, want %q", sections[0].Source, SourceNameWikiVG)
	}
}

func TestIsNoiseHeading(t *testing.T) {
	noise := []string{"Trivia", "Trivia (disambiguation)", "Gallery", "History", "History of damage", "Issues", "References", "External links", "Navigation", "Bedrock Edition", "Legacy Console Edition"}
	for _, heading := range noise {
		if !isNoiseHeading(heading) {
			t.Errorf("isNoiseHeading(%q) = false, want true", heading)
		}
	}
	keep := []string{"Damage types", "Armor defense", "Java Edition", "Data values", "Sounds", "Advancements"}
	for _, heading := range keep {
		if isNoiseHeading(heading) {
			t.Errorf("isNoiseHeading(%q) = true, want false", heading)
		}
	}
}

func TestSummarize(t *testing.T) {
	cases := []struct {
		name    string
		content string
		max     int
		want    string
	}{
		{"prose", "Armor reduces damage.\n\nMore text.", 240, "Armor reduces damage."},
		{"table", "| Source | Damage |\n| --- | --- |\n| Lava | 4 |", 240, "Table: Source, Damage"},
		{"code", "```java\nint armor = 20;\n```", 240, "Code sample"},
		{"empty", "", 240, ""},
		{"decorated", "**Damage** is *applied* with `code`.", 240, "Damage is applied with code."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Summarize(tc.content, tc.max); got != tc.want {
				t.Errorf("Summarize() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSummarizeTruncatesOnWordBoundary(t *testing.T) {
	content := strings.Repeat("armor ", 60)
	got := Summarize(content, 40)
	runes := []rune(got)
	if len(runes) > 40 {
		t.Fatalf("summary is %d runes, want <= 40", len(runes))
	}
	if !strings.HasSuffix(got, "\u2026") {
		t.Fatalf("truncated summary %q has no ellipsis", got)
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "\u2026"), "armo") {
		t.Fatalf("summary %q was cut mid word", got)
	}
}

func TestChunkRequiresTitle(t *testing.T) {
	sections := NewCleaner().Chunk(Page{Wikitext: "Lead."}, ChunkOptions{MinecraftVersion: "1.21"})
	if len(sections) != 0 {
		t.Fatalf("Chunk() without a title returned %d sections, want 0", len(sections))
	}
}

func TestIsRedirectText(t *testing.T) {
	if !IsRedirectText("#REDIRECT [[Damage]]") {
		t.Error("IsRedirectText() missed a redirect")
	}
	if !IsRedirectText("  <!-- c --> #redirect [[Damage]]") {
		t.Error("IsRedirectText() missed a redirect behind a comment")
	}
	if IsRedirectText("Damage is a mechanic.") {
		t.Error("IsRedirectText() flagged normal prose")
	}
}

func TestBedrockOnlyTitle(t *testing.T) {
	if !IsBedrockOnlyTitle("Bedrock Edition") {
		t.Error("IsBedrockOnlyTitle() missed Bedrock Edition")
	}
	if !IsBedrockOnlyTitle("Pocket Edition") {
		t.Error("IsBedrockOnlyTitle() missed Pocket Edition")
	}
	if IsBedrockOnlyTitle("Java Edition") {
		t.Error("IsBedrockOnlyTitle() flagged Java Edition")
	}
}

func TestCountLines(t *testing.T) {
	if got := CountLines(""); got != 0 {
		t.Errorf("CountLines(\"\") = %d, want 0", got)
	}
	if got := CountLines("a\nb\nc"); got != 3 {
		t.Errorf("CountLines() = %d, want 3", got)
	}
}
