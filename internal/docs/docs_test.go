package docs

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ingestdocs "github.com/smile-minecraft/mc-spec/internal/ingest/docs"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// javadocFixture is a trimmed Folia Javadoc page.
const javadocFixture = `<html><body>
<div class="sub-title">Package io.papermc.paper.threadedregions.scheduler</div>
<div class="type-signature"><span class="modifiers">public interface </span><span class="element-name type-name-label">RegionScheduler</span></div>
<section class="class-description"><div class="block">Schedules tasks on a region thread.</div></section>
<section class="detail" id="run()">
<h3>run</h3>
<div class="member-signature"><span class="modifiers">public abstract </span><span class="return-type">void</span>&nbsp;<span class="element-name">run</span><span class="parameters">(Runnable task)</span></div>
<div class="block">Runs the task on the owning region thread.</div>
</section>
<section class="detail" id="getScheduler()">
<h3>getScheduler</h3>
<div class="member-signature"><span class="modifiers">public abstract </span><span class="return-type">BukkitScheduler</span>&nbsp;<span class="element-name">getScheduler</span>()</div>
<div class="deprecation-block"><span class="deprecated-label">Deprecated.</span> <div class="deprecation-comment">Use {@link RegionScheduler} instead.</div></div>
<div class="block">Gets the legacy scheduler.</div>
</section>
</body></html>`

// paperGuide is a Paper Markdown page.
const paperGuide = `---
title: Region Threads
---

# Region Threads

Region threads run tasks for one region at a time.

## Overview

Overview of the region thread model.
`

// foliaGuide is a Folia Markdown page that reuses the Overview heading.
const foliaGuide = `---
title: Folia Overview
---

# Folia Overview

Folia splits the world into regions.

## Overview

Overview of the folia region model.
`

// longGuideBody returns a Markdown page whose section body has lines lines.
func longGuideBody(lines int) string {
	var sb strings.Builder
	sb.WriteString("# Long Guide\n\n")
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&sb, "Line %d of the long guide.\n", i)
	}
	return sb.String()
}

// buildFixturePack parses every fixture and writes a docs pack to a temporary
// directory, returning the pack path.
func buildFixturePack(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	sources := []ingestdocs.Source{
		{Path: "RegionScheduler.html", Module: ingestdocs.ModuleFolia, CoreVersion: "1.20.4", Content: []byte(javadocFixture)},
		{Path: "region-threads.md", Module: ingestdocs.ModulePaper, CoreVersion: "1.20.4", Content: []byte(paperGuide)},
		{Path: "folia-overview.md", Module: ingestdocs.ModuleFolia, CoreVersion: "1.20.4", Content: []byte(foliaGuide)},
		{Path: "long-guide.md", Module: ingestdocs.ModuleAdventure, CoreVersion: "1.20.4", Content: []byte(longGuideBody(200))},
	}
	var symbols []ingestdocs.Symbol
	for _, source := range sources {
		parsed, err := ingestdocs.Parse(source)
		if err != nil {
			t.Fatalf("Parse(%s): %v", source.Path, err)
		}
		symbols = append(symbols, parsed...)
	}

	output := filepath.Join(t.TempDir(), "docs", "1.20.4.db")
	if _, err := ingestdocs.Build(ctx, symbols, ingestdocs.BuildOptions{
		MinecraftVersion: "1.20.4",
		PackVersion:      "docs-2026.01",
		OutputPath:       output,
		GeneratedAt:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Generator:        "mc-spec docs builder",
	}); err != nil {
		t.Fatalf("Build: %v", err)
	}
	return output
}

// openFixtureIndex opens the fixture pack for the duration of one test.
func openFixtureIndex(t *testing.T) *Index {
	t.Helper()
	index, err := Open(buildFixturePack(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := index.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return index
}

func TestOpenReportsSecondaryAuthority(t *testing.T) {
	index := openFixtureIndex(t)
	if got := index.Metadata().PackKind; got != schema.PackDocs {
		t.Errorf("pack kind = %q, want docs", got)
	}
	if got := index.Authority().Tier; got != schema.TierSecondary {
		t.Errorf("authority tier = %q, want secondary", got)
	}
	if got := index.Metadata().MaxReadLines; got != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", got, schema.DefaultMaxReadLines)
	}
}

func TestLookupAPIReturnsCompactDigests(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	hits, err := index.LookupAPI(ctx, "region thread", LookupOptions{Limit: 5})
	if err != nil {
		t.Fatalf("LookupAPI: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("LookupAPI returned no digests")
	}
	for _, hit := range hits {
		if hit.ID == 0 {
			t.Errorf("digest without id: %+v", hit)
		}
		if hit.Signature == "" {
			t.Errorf("digest without signature: %+v", hit)
		}
		if hit.AuthorityTier != string(schema.TierSecondary) {
			t.Errorf("digest tier = %q, want secondary", hit.AuthorityTier)
		}
		if len([]rune(hit.Digest)) > ingestdocs.SummaryLimit+1 {
			t.Errorf("digest is not compact: %d runes", len([]rune(hit.Digest)))
		}
	}

	found := false
	for _, hit := range hits {
		if hit.Module == string(ingestdocs.ModuleFolia) && hit.Name == "RegionScheduler" {
			found = true
			if hit.Kind != "interface" {
				t.Errorf("kind = %q, want interface", hit.Kind)
			}
			if hit.Digest != "Schedules tasks on a region thread." {
				t.Errorf("digest = %q", hit.Digest)
			}
		}
	}
	if !found {
		t.Errorf("the Folia RegionScheduler digest is missing from %+v", hits)
	}
}

func TestLookupAPISurfacesDeprecation(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	hits, err := index.LookupAPI(ctx, "scheduler", LookupOptions{Limit: 10, Deprecated: boolPtr(true)})
	if err != nil {
		t.Fatalf("LookupAPI: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("no deprecated digests returned")
	}
	found := false
	for _, hit := range hits {
		if !hit.Deprecated {
			t.Errorf("digest %q is not deprecated", hit.Signature)
		}
		if hit.Name == "getScheduler" {
			found = true
			if hit.Replacement != "RegionScheduler" {
				t.Errorf("replacement = %q, want RegionScheduler", hit.Replacement)
			}
		}
	}
	if !found {
		t.Errorf("the deprecated getScheduler digest is missing from %+v", hits)
	}

	current, err := index.LookupAPI(ctx, "scheduler", LookupOptions{Limit: 10, Deprecated: boolPtr(false)})
	if err != nil {
		t.Fatalf("LookupAPI: %v", err)
	}
	for _, hit := range current {
		if hit.Deprecated {
			t.Errorf("digest %q must not be deprecated", hit.Signature)
		}
	}
}

func TestLookupAPIModuleFilter(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	hits, err := index.LookupAPI(ctx, "region thread", LookupOptions{Limit: 10, Module: string(ingestdocs.ModulePaper)})
	if err != nil {
		t.Fatalf("LookupAPI: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("no Paper digests returned")
	}
	for _, hit := range hits {
		if hit.Module != string(ingestdocs.ModulePaper) {
			t.Errorf("module = %q, want paper", hit.Module)
		}
	}
}

func TestLookupAPIRejectsEmptyQuery(t *testing.T) {
	index := openFixtureIndex(t)
	if _, err := index.LookupAPI(context.Background(), "   ", LookupOptions{}); !errors.Is(err, ErrEmptyQuery) {
		t.Fatalf("LookupAPI with a blank query = %v, want ErrEmptyQuery", err)
	}
}

func TestReadSymbolReturnsFullDocumentation(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	doc, err := index.ReadSymbol(ctx, "getScheduler", ReadOptions{})
	if err != nil {
		t.Fatalf("ReadSymbol: %v", err)
	}
	if doc.Owner != "RegionScheduler" {
		t.Errorf("owner = %q, want RegionScheduler", doc.Owner)
	}
	if doc.Kind != "method" {
		t.Errorf("kind = %q, want method", doc.Kind)
	}
	if doc.Module != string(ingestdocs.ModuleFolia) {
		t.Errorf("module = %q, want folia", doc.Module)
	}
	if !doc.Deprecated {
		t.Error("the drill-down must keep the deprecation flag")
	}
	if doc.Replacement != "RegionScheduler" {
		t.Errorf("replacement = %q, want RegionScheduler", doc.Replacement)
	}
	if !strings.Contains(doc.Body, "Gets the legacy scheduler.") {
		t.Errorf("body = %q", doc.Body)
	}
	if !strings.Contains(doc.Body, "Use RegionScheduler instead.") {
		t.Errorf("body lost the official replacement advice: %q", doc.Body)
	}
	if doc.Truncated {
		t.Error("a short body must not be truncated")
	}
	if doc.MaxReadLines != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", doc.MaxReadLines, schema.DefaultMaxReadLines)
	}
	if doc.Authority.Tier != schema.TierSecondary {
		t.Errorf("authority tier = %q, want secondary", doc.Authority.Tier)
	}
	if !strings.Contains(doc.Notice, "secondary") {
		t.Errorf("notice = %q, want the authority tier", doc.Notice)
	}
	if doc.MinecraftVersion != "1.20.4" {
		t.Errorf("minecraft version = %q", doc.MinecraftVersion)
	}
}

func TestReadSymbolByIDMatchesLookup(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	hits, err := index.LookupAPI(ctx, "region thread", LookupOptions{Limit: 5})
	if err != nil {
		t.Fatalf("LookupAPI: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("no digests returned")
	}
	for _, hit := range hits {
		doc, err := index.ReadSymbol(ctx, fmt.Sprintf("%d", hit.ID), ReadOptions{})
		if err != nil {
			t.Fatalf("ReadSymbol(%d): %v", hit.ID, err)
		}
		if doc.ID != hit.ID || doc.Signature != hit.Signature {
			t.Errorf("drill-down %d = %+v, want the digest of id %d", doc.ID, doc.Signature, hit.ID)
		}
	}
}

func TestReadSymbolTruncatesAndPages(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	doc, err := index.ReadSymbol(ctx, "Long Guide", ReadOptions{})
	if err != nil {
		t.Fatalf("ReadSymbol: %v", err)
	}
	if !doc.Truncated {
		t.Fatalf("a 200 line body must be truncated at %d lines", schema.DefaultMaxReadLines)
	}
	if doc.Lines != schema.DefaultMaxReadLines {
		t.Errorf("lines = %d, want %d", doc.Lines, schema.DefaultMaxReadLines)
	}
	if doc.TotalLines != 200 {
		t.Errorf("total lines = %d, want 200", doc.TotalLines)
	}
	if doc.NextOffset != schema.DefaultMaxReadLines {
		t.Errorf("next offset = %d, want %d", doc.NextOffset, schema.DefaultMaxReadLines)
	}
	if !strings.Contains(doc.Notice, "truncated") {
		t.Errorf("notice = %q, want a truncation warning", doc.Notice)
	}
	if strings.Contains(doc.Body, "Line 200 of the long guide.") {
		t.Error("the truncated body must not contain the last line")
	}

	rest, err := index.ReadSymbol(ctx, "Long Guide", ReadOptions{Offset: doc.NextOffset})
	if err != nil {
		t.Fatalf("ReadSymbol with offset: %v", err)
	}
	if rest.Truncated {
		t.Errorf("the second page must not be truncated: %d of %d lines", rest.Lines, rest.TotalLines)
	}
	if !strings.Contains(rest.Body, "Line 200 of the long guide.") {
		t.Errorf("the second page must reach the end of the body")
	}
	if rest.Lines+doc.Lines != doc.TotalLines {
		t.Errorf("pages cover %d of %d lines", rest.Lines+doc.Lines, doc.TotalLines)
	}

	budgeted, err := index.ReadSymbol(ctx, "Long Guide", ReadOptions{MaxLines: 10})
	if err != nil {
		t.Fatalf("ReadSymbol with a custom budget: %v", err)
	}
	if budgeted.Lines != 10 || !budgeted.Truncated || budgeted.MaxReadLines != 10 {
		t.Errorf("custom budget ignored: %+v", budgeted)
	}
}

func TestReadSymbolResolvesAmbiguousReferences(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	if _, err := index.ReadSymbol(ctx, "Overview", ReadOptions{}); !errors.Is(err, ErrAmbiguousRef) {
		t.Fatalf("ReadSymbol(Overview) = %v, want ErrAmbiguousRef", err)
	}
	doc, err := index.ReadSymbol(ctx, "Overview", ReadOptions{Module: string(ingestdocs.ModulePaper)})
	if err != nil {
		t.Fatalf("ReadSymbol(Overview, paper): %v", err)
	}
	if doc.Module != string(ingestdocs.ModulePaper) {
		t.Errorf("module = %q, want paper", doc.Module)
	}
	if !strings.Contains(doc.Body, "Overview of the region thread model.") {
		t.Errorf("body = %q", doc.Body)
	}
}

func TestReadSymbolRejectsUnknownReferences(t *testing.T) {
	ctx := context.Background()
	index := openFixtureIndex(t)

	if _, err := index.ReadSymbol(ctx, "doesNotExist", ReadOptions{}); !errors.Is(err, ErrSymbolNotFound) {
		t.Errorf("ReadSymbol(unknown) = %v, want ErrSymbolNotFound", err)
	}
	if _, err := index.ReadSymbol(ctx, "999999", ReadOptions{}); !errors.Is(err, ErrSymbolNotFound) {
		t.Errorf("ReadSymbol(unknown id) = %v, want ErrSymbolNotFound", err)
	}
	if _, err := index.ReadSymbol(ctx, "  ", ReadOptions{}); !errors.Is(err, ErrEmptyRef) {
		t.Errorf("ReadSymbol(empty) = %v, want ErrEmptyRef", err)
	}
}

// boolPtr returns a pointer to value so a filter can be set inline.
func boolPtr(value bool) *bool { return &value }
