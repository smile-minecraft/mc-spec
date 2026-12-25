package docs

import (
	"strings"
	"testing"
)

// paperDocs is a trimmed Paper documentation page. The %FENCE% placeholder
// stands for a triple backtick code fence, which a Go raw string cannot hold.
var paperDocs = strings.ReplaceAll(`
---
title: Scheduling Tasks
description: How to schedule work on Folia.
tags:
  - folia
---

# Scheduling Tasks

Folia uses regionised schedulers. Every region owns exactly one thread.

## Using the Region Scheduler

Use the region scheduler to run code on a region thread.

%FENCE%java
RegionScheduler scheduler = Bukkit.getRegionScheduler();
%FENCE%

### Choosing a region

Pick the region that owns the target location.

## Deprecated API

> Deprecated: BukkitScheduler#runTaskTimer is deprecated. Use RegionScheduler instead.

Legacy code should migrate to the region scheduler.
`, "%FENCE%", "```")

// pumpkinDocs is a trimmed PumpkinMC guide page that marks the whole page as
// deprecated in its frontmatter.
const pumpkinDocs = `---
title: Deprecated Blocks API
deprecated: true
deprecated_since: 0.2.0
---

# Deprecated Blocks API

The block mutation helpers are deprecated.
`

func TestParseMarkdownPaperPage(t *testing.T) {
	symbols, err := ParseMarkdown(Source{
		Path:        "folia/scheduling-tasks.md",
		Module:      ModuleFolia,
		CoreVersion: "1.20.4",
		SourceURL:   "https://docs.papermc.io/folia/scheduling-tasks",
		Content:     []byte(paperDocs),
	})
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	if len(symbols) != 4 {
		t.Fatalf("got %d symbols, want 4 sections: %+v", len(symbols), symbols)
	}

	page := findSymbol(t, symbols, "Scheduling Tasks", "Scheduling Tasks")
	if page.Kind != "page" {
		t.Errorf("page kind = %q, want page", page.Kind)
	}
	if page.Module != ModuleFolia {
		t.Errorf("page module = %q, want %q", page.Module, ModuleFolia)
	}
	if page.Signature != "Scheduling Tasks" {
		t.Errorf("page signature = %q", page.Signature)
	}
	if page.Summary != "How to schedule work on Folia." {
		t.Errorf("page summary = %q, want the frontmatter description", page.Summary)
	}
	if strings.Contains(page.Body, "title:") || strings.Contains(page.Body, "tags:") {
		t.Errorf("frontmatter leaked into the page body: %q", page.Body)
	}
	if page.Deprecated {
		t.Error("the page must not be marked deprecated by a subsection")
	}

	section := findSymbol(t, symbols, "Scheduling Tasks", "Using the Region Scheduler")
	if section.Kind != "section" {
		t.Errorf("section kind = %q, want section", section.Kind)
	}
	if section.Signature != "Scheduling Tasks > Using the Region Scheduler" {
		t.Errorf("section signature = %q", section.Signature)
	}
	if !strings.Contains(section.Body, "RegionScheduler scheduler = Bukkit.getRegionScheduler();") {
		t.Errorf("section body lost the fenced code block: %q", section.Body)
	}
	if section.Deprecated {
		t.Error("a healthy section must not be marked deprecated")
	}

	sub := findSymbol(t, symbols, "Scheduling Tasks", "Choosing a region")
	if sub.Signature != "Scheduling Tasks > Using the Region Scheduler > Choosing a region" {
		t.Errorf("subsection signature = %q", sub.Signature)
	}

	deprecated := findSymbol(t, symbols, "Scheduling Tasks", "Deprecated API")
	if !deprecated.Deprecated {
		t.Error("the deprecated section must be flagged")
	}
	if deprecated.Replacement != "RegionScheduler" {
		t.Errorf("deprecated replacement = %q, want RegionScheduler", deprecated.Replacement)
	}
	if !strings.Contains(deprecated.Body, "BukkitScheduler#runTaskTimer") {
		t.Errorf("deprecated body lost the warning: %q", deprecated.Body)
	}
}

func TestParseMarkdownPumpkinPage(t *testing.T) {
	symbols, err := ParseMarkdown(Source{
		Path:        "pumpkin/blocks.md",
		Module:      ModulePumpkin,
		CoreVersion: "0.2.0",
		Content:     []byte(pumpkinDocs),
	})
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("got %d symbols, want 1", len(symbols))
	}
	symbol := symbols[0]
	if symbol.Module != ModulePumpkin {
		t.Errorf("module = %q, want %q", symbol.Module, ModulePumpkin)
	}
	if symbol.Owner != "Deprecated Blocks API" {
		t.Errorf("owner = %q, want the frontmatter title", symbol.Owner)
	}
	if !symbol.Deprecated {
		t.Error("frontmatter deprecated flag must be honoured")
	}
	if symbol.DeprecatedSince != "0.2.0" {
		t.Errorf("deprecated since = %q, want 0.2.0", symbol.DeprecatedSince)
	}
}

func TestParseMarkdownWithoutTitleFallsBackToFileName(t *testing.T) {
	symbols, err := ParseMarkdown(Source{
		Path:    "guides/adventure/getting-started.md",
		Module:  ModuleAdventure,
		Content: []byte("## Audiences\n\nAudiences render components.\n"),
	})
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("got %d symbols, want 1", len(symbols))
	}
	if symbols[0].Owner != "getting-started" {
		t.Errorf("owner = %q, want the file stem", symbols[0].Owner)
	}
	if symbols[0].Name != "Audiences" {
		t.Errorf("name = %q, want Audiences", symbols[0].Name)
	}
	if symbols[0].Summary != "Audiences render components." {
		t.Errorf("summary = %q", symbols[0].Summary)
	}
}

func TestParseMarkdownIgnoresHeadingsInsideCodeFences(t *testing.T) {
	body := strings.ReplaceAll("## Example\n\n%FENCE%bash\n# not a heading\n%FENCE%\n\nAfter.\n", "%FENCE%", "```")
	symbols, err := ParseMarkdown(Source{Path: "example.md", Module: ModuleMiniMessage, Content: []byte(body)})
	if err != nil {
		t.Fatalf("ParseMarkdown: %v", err)
	}
	if len(symbols) != 1 {
		t.Fatalf("got %d symbols, want 1", len(symbols))
	}
	if !strings.Contains(symbols[0].Body, "# not a heading") {
		t.Errorf("the fenced comment must stay in the section body: %q", symbols[0].Body)
	}
}
