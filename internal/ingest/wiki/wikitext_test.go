package wiki

import (
	"strings"
	"testing"
)

// clean is a test helper that runs the cleaner over one body.
func clean(t *testing.T, wikitext string) string {
	t.Helper()
	return NewCleaner().CleanBody(wikitext)
}

// mustContain fails when any needle is missing from the cleaned body.
func mustContain(t *testing.T, got string, needles ...string) {
	t.Helper()
	for _, needle := range needles {
		if !strings.Contains(got, needle) {
			t.Errorf("cleaned body is missing %q\n--- got ---\n%s", needle, got)
		}
	}
}

// mustNotContain fails when any needle survives in the cleaned body.
func mustNotContain(t *testing.T, got string, needles ...string) {
	t.Helper()
	for _, needle := range needles {
		if strings.Contains(got, needle) {
			t.Errorf("cleaned body still contains %q\n--- got ---\n%s", needle, got)
		}
	}
}

func TestCleanBodyDropsBedrockOnlyLines(t *testing.T) {
	in := strings.Join([]string{
		"{{only|bedrock}} Bedrock only statement.",
		"{{only|be}} Pocket edition statement.",
		"{{exclusive|bedrock}} Exclusive statement.",
		"{{exclusive|bedrock|In Bedrock Edition}} Another exclusive statement.",
		"{{only|bedrock|edition=bedrock}} Edition keyed statement.",
		"{{in|bedrock}} In bedrock statement.",
		"Java statement survives.",
	}, "\n")

	got := clean(t, in)
	if got != "Java statement survives." {
		t.Fatalf("CleanBody() = %q, want only the Java statement", got)
	}
	mustNotContain(t, got, "Bedrock", "Pocket", "Exclusive")
}

func TestCleanBodyExpandsJavaMarkers(t *testing.T) {
	in := "Damage is applied in ticks.{{only|java}}\nPlayers have 20 health.{{exclusive|java|edition=java}}\n"
	got := clean(t, in)
	want := "Damage is applied in ticks.\nPlayers have 20 health."
	if got != want {
		t.Fatalf("CleanBody() = %q, want %q", got, want)
	}
	mustNotContain(t, got, "{{", "}}")
}

func TestCleanBodyKeepsSharedEditionLines(t *testing.T) {
	in := "Both editions behave the same.{{only|java|bedrock}}\n"
	got := clean(t, in)
	if got != "Both editions behave the same." {
		t.Fatalf("CleanBody() = %q, want the shared statement with the marker removed", got)
	}
}

func TestCleanBodyDropsHatnoteTemplates(t *testing.T) {
	in := strings.Join([]string{
		"{{about|the damage mechanic|the status effect|Damage (status effect)}}",
		"{{main|Damage types}}",
		"{{see also|Health}}",
		"{{formatnum|1000}} damage is a lot.",
	}, "\n")
	got := clean(t, in)
	if got != "1000 damage is a lot." {
		t.Fatalf("CleanBody() = %q, want only the prose line", got)
	}
}

func TestCleanBodyDropsGalleriesAndReferences(t *testing.T) {
	in := strings.Join([]string{
		"Damage is a mechanic.<ref>See the [[manual]].</ref>",
		"<gallery>",
		"File:Heart.png|A health bar",
		"File:Damage.png|Damage particles",
		"</gallery>",
		"<references />",
		"Trailing prose.",
	}, "\n")
	got := clean(t, in)
	mustContain(t, got, "Damage is a mechanic.", "Trailing prose.")
	mustNotContain(t, got, "gallery", "Heart.png", "Damage.png", "<ref", "references", "See the")
}

func TestCleanBodyDropsNavigationAndCategoryLinks(t *testing.T) {
	in := strings.Join([]string{
		"Damage is a mechanic.",
		"{{Navbox mechanics}}",
		"{{issue list}}",
		"[[Category:Mechanics]]",
		"[[zh:伤害]]",
		"[[wikipedia:Health (gaming)|health]]",
	}, "\n")
	got := clean(t, in)
	mustContain(t, got, "Damage is a mechanic.")
	mustNotContain(t, got, "Navbox", "issue", "Category", "zh:", "wikipedia")
}

func TestCleanBodyConvertsLinks(t *testing.T) {
	in := "[[Damage|damage]] from [[Lava]] [[File:x.png|thumb|caption]] [https://example.com Example] [[Armor toughness]]\n"
	got := clean(t, in)
	if got != "damage from Lava Example Armor toughness" {
		t.Fatalf("CleanBody() = %q", got)
	}
}

func TestCleanBodyPreservesMath(t *testing.T) {
	in := "The reduction is <math>damage = damage * (1 - armor / 25)</math> per hit.\n"
	got := clean(t, in)
	mustContain(t, got, "$damage = damage * (1 - armor / 25)$")

	block := "<math display=\"block\">armor = 2 + toughness</math>\n"
	gotBlock := clean(t, block)
	mustContain(t, gotBlock, "```math", "armor = 2 + toughness", "```")
}

func TestCleanBodyPreservesCodeBlocks(t *testing.T) {
	in := strings.Join([]string{
		"Implementation:",
		"<syntaxhighlight lang=\"java\">",
		"public float getDamage(float damage) {",
		"    return damage * 0.5F;",
		"}",
		"</syntaxhighlight>",
	}, "\n")
	got := clean(t, in)
	mustContain(t, got, "```java", "    return damage * 0.5F;", "public float getDamage(float damage) {")
	// The indentation of the sample must survive untouched.
	if !strings.Contains(got, "    return damage") {
		t.Fatalf("code indentation was lost:\n%s", got)
	}
}

func TestCleanBodyPreservesInlineCodeAndNowiki(t *testing.T) {
	in := "Use <code>armor + 4 * toughness</code> and <nowiki>{{not a template}}</nowiki>.\n"
	got := clean(t, in)
	mustContain(t, got, "`armor + 4 * toughness`", "{{not a template}}")
}

func TestCleanBodyConvertsWikiTables(t *testing.T) {
	in := strings.Join([]string{
		"{| class=\"wikitable sortable\"",
		"|+ Damage sources",
		"|-",
		"! Source !! Damage !! Bypasses armor",
		"|-",
		"| [[Fall damage]] || 1 per block || No",
		"|-",
		"| [[Void]] || 4 per tick || Yes",
		"|}",
	}, "\n")
	got := clean(t, in)
	want := strings.Join([]string{
		"**Damage sources**",
		"",
		"| Source | Damage | Bypasses armor |",
		"| --- | --- | --- |",
		"| Fall damage | 1 per block | No |",
		"| Void | 4 per tick | Yes |",
	}, "\n")
	if got != want {
		t.Fatalf("CleanBody() table =\n%s\n--- want ---\n%s", got, want)
	}
	mustNotContain(t, got, "{|", "|}", "|-", "!!")
}

func TestCleanBodyConvertsListsAndEmphasis(t *testing.T) {
	in := strings.Join([]string{
		"* Protection reduces damage by 4% per level.",
		"** The cap is 80% at level 20.",
		"# Blast protection is additive.",
		"",
		"'''Damage''' is ''applied'' every tick.",
	}, "\n")
	got := clean(t, in)
	want := strings.Join([]string{
		"- Protection reduces damage by 4% per level.",
		"  - The cap is 80% at level 20.",
		"1. Blast protection is additive.",
		"",
		"**Damage** is *applied* every tick.",
	}, "\n")
	if got != want {
		t.Fatalf("CleanBody() lists =\n%s\n--- want ---\n%s", got, want)
	}
}

func TestCleanBodyConvertsInfoboxToTable(t *testing.T) {
	in := strings.Join([]string{
		"{{Infobox block",
		"| image = Stone.png",
		"| caption = A stone block",
		"| hardness = 1.5",
		"| blast_resistance = 6",
		"| stackable = Yes",
		"}}",
	}, "\n")
	got := clean(t, in)
	mustContain(t, got,
		"| Property | Value |",
		"| --- | --- |",
		"| Hardness | 1.5 |",
		"| Blast resistance | 6 |",
		"| Stackable | Yes |",
	)
	mustNotContain(t, got, "Stone.png", "A stone block", "Infobox")
}

func TestCleanBodyExpandsConvertAndPassthroughTemplates(t *testing.T) {
	in := "{{convert|20|m|ft}} of falling and {{nowrap|no wrap}} text.\n"
	got := clean(t, in)
	if got != "20 m (ft) of falling and no wrap text." {
		t.Fatalf("CleanBody() = %q", got)
	}
}

func TestCleanBodyDropsComments(t *testing.T) {
	in := "Damage<!-- hidden note --> is applied.<!-- unterminated\nmore hidden\n"
	got := clean(t, in)
	if got != "Damage is applied." {
		t.Fatalf("CleanBody() = %q", got)
	}
}

func TestCleanBodyNormalisesWhitespace(t *testing.T) {
	in := "Line one\n\n\n\nLine   two   with    spaces\n"
	got := clean(t, in)
	if got != "Line one\n\nLine two with spaces" {
		t.Fatalf("CleanBody() = %q", got)
	}
}

func TestCleanBodyConvertsHTMLBreaks(t *testing.T) {
	in := "First line<br/>Second line<br>Third line\n"
	got := clean(t, in)
	want := "First line\nSecond line\nThird line"
	if got != want {
		t.Fatalf("CleanBody() = %q, want %q", got, want)
	}
}

func TestCleanBodyConvertsTableAttributesAndWrappedCells(t *testing.T) {
	in := strings.Join([]string{
		"{| class=\"wikitable\"",
		"! scope=\"col\" | Packet ID !! scope=\"col\" | Notes",
		"|-",
		"| rowspan=\"2\" | 0x00",
		"| A note that wraps",
		"onto a second line.",
		"|}",
	}, "\n")
	got := clean(t, in)
	want := strings.Join([]string{
		"| Packet ID | Notes |",
		"| --- | --- |",
		"| 0x00 | A note that wraps onto a second line. |",
	}, "\n")
	if got != want {
		t.Fatalf("CleanBody() table =\n%s\n--- want ---\n%s", got, want)
	}
	mustNotContain(t, got, "rowspan", "scope=")
}

func TestCleanBodyStripsPlainInterwikiLinks(t *testing.T) {
	in := "See [[wikipedia:Health]] and [[zh:伤害]] for more.\n"
	got := clean(t, in)
	if got != "See Health and for more." {
		t.Fatalf("CleanBody() = %q", got)
	}
	mustNotContain(t, got, "wikipedia", "zh:")
}

func TestPageURL(t *testing.T) {
	page := Page{Title: "Java Edition protocol"}
	if got := page.URL(); got != "https://minecraft.wiki/w/Java_Edition_protocol" {
		t.Errorf("URL() = %q", got)
	}
	if got := SectionURL("Damage", "Armor_defense"); got != "https://minecraft.wiki/w/Damage#Armor_defense" {
		t.Errorf("SectionURL() = %q", got)
	}
	if got := AnchorFor("Armor defense"); got != "Armor_defense" {
		t.Errorf("AnchorFor() = %q", got)
	}
}

func TestCleanBodyIsIdempotentOnCleanMarkdown(t *testing.T) {
	first := clean(t, "== Ignored ==\nDamage is applied.\n\n* one\n* two\n")
	second := clean(t, first)
	if first != second {
		t.Fatalf("CleanBody() is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}
