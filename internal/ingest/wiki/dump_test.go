package wiki

import (
	"errors"
	"strings"
	"testing"
)

// sampleDump is a small MediaWiki export used by the parser tests.
const sampleDump = `<?xml version="1.0" encoding="UTF-8"?>
<mediawiki xmlns="http://www.mediawiki.org/xml/export-0.11/" version="0.11" xml:lang="en">
  <siteinfo>
    <sitename>Minecraft Wiki</sitename>
  </siteinfo>
  <page>
    <title>Damage</title>
    <ns>0</ns>
    <id>10</id>
    <revision>
      <id>1001</id>
      <timestamp>2024-05-01T10:00:00Z</timestamp>
      <text bytes="41" xml:space="preserve">'''Damage''' is a [[mechanic]].</text>
    </revision>
  </page>
  <page>
    <title>Damage (old)</title>
    <ns>0</ns>
    <id>11</id>
    <redirect title="Damage" />
    <revision>
      <id>1002</id>
      <timestamp>2024-05-01T10:00:00Z</timestamp>
      <text bytes="26" xml:space="preserve">#REDIRECT [[Damage]]</text>
    </revision>
  </page>
  <page>
    <title>Talk:Damage</title>
    <ns>1</ns>
    <id>12</id>
    <revision>
      <id>1003</id>
      <timestamp>2024-05-01T10:00:00Z</timestamp>
      <text bytes="12" xml:space="preserve">Talk page.</text>
    </revision>
  </page>
  <page>
    <title>Bedrock Edition</title>
    <ns>0</ns>
    <id>13</id>
    <revision>
      <id>1004</id>
      <timestamp>2024-05-01T10:00:00Z</timestamp>
      <text bytes="30" xml:space="preserve">Bedrock Edition only page.</text>
    </revision>
  </page>
  <page>
    <title>Empty page</title>
    <ns>0</ns>
    <id>14</id>
    <revision>
      <id>1005</id>
      <timestamp>2024-05-01T10:00:00Z</timestamp>
      <text bytes="0" xml:space="preserve"></text>
    </revision>
  </page>
  <page>
    <title>Lava</title>
    <ns>0</ns>
    <id>15</id>
    <revision>
      <id>1006</id>
      <timestamp>2024-05-02T10:00:00Z</timestamp>
      <text bytes="19" xml:space="preserve">Lava burns you.</text>
    </revision>
  </page>
</mediawiki>`

// collect runs the parser and returns the emitted titles.
func collect(t *testing.T, dump string, opts DumpOptions) ([]Page, DumpStats) {
	t.Helper()
	var pages []Page
	stats, err := ParseDump(strings.NewReader(dump), opts, func(page Page) error {
		pages = append(pages, page)
		return nil
	})
	if err != nil {
		t.Fatalf("ParseDump() error = %v", err)
	}
	return pages, stats
}

func TestParseDumpFiltersPages(t *testing.T) {
	pages, stats := collect(t, sampleDump, DumpOptions{})

	if len(pages) != 2 {
		for _, page := range pages {
			t.Logf("emitted: %q", page.Title)
		}
		t.Fatalf("emitted %d pages, want 2", len(pages))
	}
	if pages[0].Title != "Damage" || pages[1].Title != "Lava" {
		t.Errorf("emitted titles = %q, %q", pages[0].Title, pages[1].Title)
	}
	if pages[0].PageID != 10 || pages[0].Revision != 1001 {
		t.Errorf("page identity = (%d, %d), want (10, 1001)", pages[0].PageID, pages[0].Revision)
	}
	if pages[0].Timestamp != "2024-05-01T10:00:00Z" {
		t.Errorf("timestamp = %q", pages[0].Timestamp)
	}
	if pages[0].Origin != OriginMinecraftWiki {
		t.Errorf("origin = %q, want %q", pages[0].Origin, OriginMinecraftWiki)
	}
	if !strings.Contains(pages[0].Wikitext, "Damage") {
		t.Errorf("wikitext = %q", pages[0].Wikitext)
	}

	want := DumpStats{
		PagesSeen:          6,
		PagesEmitted:       2,
		SkippedNamespace:   1,
		SkippedRedirect:    1,
		SkippedBedrockOnly: 1,
		SkippedEmpty:       1,
	}
	if stats != want {
		t.Errorf("stats = %+v, want %+v", stats, want)
	}
}

func TestParseDumpIncludeFlags(t *testing.T) {
	pages, stats := collect(t, sampleDump, DumpOptions{
		IncludeRedirects:         true,
		IncludeNonMainNamespaces: true,
		IncludeBedrockOnlyPages:  true,
	})
	if len(pages) != 5 {
		t.Fatalf("emitted %d pages, want 5", len(pages))
	}
	if stats.SkippedEmpty != 1 {
		t.Errorf("skipped empty = %d, want 1", stats.SkippedEmpty)
	}
	if stats.SkippedRedirect != 0 || stats.SkippedNamespace != 0 || stats.SkippedBedrockOnly != 0 {
		t.Errorf("unexpected skips: %+v", stats)
	}
}

func TestParseDumpMaxPages(t *testing.T) {
	pages, stats := collect(t, sampleDump, DumpOptions{MaxPages: 1})
	if len(pages) != 1 {
		t.Fatalf("emitted %d pages, want 1", len(pages))
	}
	if stats.PagesEmitted != 1 {
		t.Errorf("stats.PagesEmitted = %d, want 1", stats.PagesEmitted)
	}
}

func TestParseDumpKeepFilter(t *testing.T) {
	pages, _ := collect(t, sampleDump, DumpOptions{
		Keep: func(page Page) bool { return page.Title == "Lava" },
	})
	if len(pages) != 1 || pages[0].Title != "Lava" {
		t.Fatalf("Keep filter produced %d pages", len(pages))
	}
}

func TestParseDumpEmitError(t *testing.T) {
	sentinel := errors.New("stop")
	_, err := ParseDump(strings.NewReader(sampleDump), DumpOptions{}, func(Page) error {
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("ParseDump() error = %v, want the emit error", err)
	}
}

func TestParseDumpInvalidXML(t *testing.T) {
	if _, err := ParseDump(strings.NewReader("<mediawiki><page><title>x</title>"), DumpOptions{}, func(Page) error {
		return nil
	}); err == nil {
		t.Fatal("ParseDump() accepted a truncated dump")
	}
}

func TestParseDumpNilInputs(t *testing.T) {
	if _, err := ParseDump(nil, DumpOptions{}, func(Page) error { return nil }); err == nil {
		t.Fatal("ParseDump() accepted a nil reader")
	}
	if _, err := ParseDump(strings.NewReader(sampleDump), DumpOptions{}, nil); err == nil {
		t.Fatal("ParseDump() accepted a nil callback")
	}
}

func TestParseDumpEmptyDump(t *testing.T) {
	stats, err := ParseDump(strings.NewReader("<mediawiki></mediawiki>"), DumpOptions{}, func(Page) error {
		return nil
	})
	if err != nil {
		t.Fatalf("ParseDump() error = %v", err)
	}
	if stats != (DumpStats{}) {
		t.Fatalf("stats = %+v, want zero", stats)
	}
}
