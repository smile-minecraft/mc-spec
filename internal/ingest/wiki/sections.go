package wiki

import (
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Chunking defaults.
const (
	// DefaultMaxSummaryRunes caps the search summary of one section.
	DefaultMaxSummaryRunes = 240
	// DefaultMaxChunkLines splits a section that is longer than this.
	DefaultMaxChunkLines = 200
	// DefaultMinContentRunes drops sections with less content than this.
	DefaultMinContentRunes = 1
)

// ChunkOptions configures section level chunking.
type ChunkOptions struct {
	// MinecraftVersion pins the version every record is built for. It is
	// required: a wiki pack without a version cannot be queried.
	MinecraftVersion string
	// MaxSummaryRunes caps the length of the section summary. Zero selects
	// DefaultMaxSummaryRunes.
	MaxSummaryRunes int
	// MaxChunkLines splits a section longer than this many lines into numbered
	// parts. Zero selects DefaultMaxChunkLines, a negative value disables
	// splitting.
	MaxChunkLines int
	// MinContentRunes drops sections whose cleaned body is shorter. Zero
	// selects DefaultMinContentRunes.
	MinContentRunes int
}

// withDefaults fills the zero valued options.
func (o ChunkOptions) withDefaults() ChunkOptions {
	if o.MaxSummaryRunes <= 0 {
		o.MaxSummaryRunes = DefaultMaxSummaryRunes
	}
	switch {
	case o.MaxChunkLines == 0:
		o.MaxChunkLines = DefaultMaxChunkLines
	case o.MaxChunkLines < 0:
		o.MaxChunkLines = 0
	}
	if o.MinContentRunes <= 0 {
		o.MinContentRunes = DefaultMinContentRunes
	}
	return o
}

// RawSection is one heading delimited slice of a page: either the lead section
// (Level 0) or a section introduced by a heading of the given level.
type RawSection struct {
	Title string
	Level int
	Body  string
}

// SplitSections splits wikitext into the lead section and every heading
// section. Headings inside comments, galleries and code blocks are ignored.
func SplitSections(wikitext string) []RawSection {
	normalized := strings.ReplaceAll(wikitext, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	masked := strings.Split(maskProtectedRegions(normalized), "\n")

	sections := make([]RawSection, 0, 16)
	current := RawSection{}
	body := make([]string, 0, 32)
	flush := func() {
		current.Body = strings.Join(body, "\n")
		sections = append(sections, current)
		body = body[:0]
	}
	for i, line := range lines {
		if i < len(masked) {
			if title, level, ok := parseHeading(strings.TrimSpace(masked[i])); ok {
				flush()
				current = RawSection{Title: title, Level: level}
				continue
			}
		}
		body = append(body, line)
	}
	flush()
	return sections
}

// maskProtectedRegions blanks out comments, galleries, code, math and nowiki
// regions while keeping the line structure intact, so that heading detection
// never fires inside them.
func maskProtectedRegions(s string) string {
	for _, re := range maskRegexes {
		s = re.ReplaceAllStringFunc(s, func(match string) string {
			return strings.Repeat("\n", strings.Count(match, "\n"))
		})
	}
	return s
}

// parseHeading parses a MediaWiki heading line.
func parseHeading(line string) (string, int, bool) {
	if !strings.HasPrefix(line, "=") {
		return "", 0, false
	}
	m := reHeading.FindStringSubmatch(line)
	if m == nil || len(m[1]) != len(m[3]) {
		return "", 0, false
	}
	title := strings.TrimSpace(m[2])
	if title == "" {
		return "", 0, false
	}
	return title, len(m[1]), true
}

// noiseHeadings lists the section titles that never help an agent and only
// burn context: trivia, galleries, history logs, issue lists, references and
// navigation blocks.
var noiseHeadings = map[string]bool{
	"trivia":               true,
	"gallery":              true,
	"history":              true,
	"issues":               true,
	"issue":                true,
	"bugs":                 true,
	"known bugs":           true,
	"references":           true,
	"reference":            true,
	"footnotes":            true,
	"notes and references": true,
	"external links":       true,
	"external link":        true,
	"navigation":           true,
	"navbox":               true,
	"see also":             true,
	"video":                true,
	"videos":               true,
	"screenshots":          true,
	"trophies":             true,
	"credits":              true,
}

// noiseHeadingPrefixes lists title prefixes that always mark a noise section.
var noiseHeadingPrefixes = []string{
	"gallery", "history", "trivia", "external link", "see also",
}

// isNoiseHeading reports whether a section heading is dropped by the cleaner.
func isNoiseHeading(heading string) bool {
	normalized := normalizeHeading(heading)
	if normalized == "" {
		return false
	}
	if noiseHeadings[normalized] {
		return true
	}
	for _, prefix := range noiseHeadingPrefixes {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	return IsBedrockOnlyTitle(normalized)
}

// normalizeHeading lower cases a heading and drops parenthetical suffixes.
func normalizeHeading(heading string) string {
	h := strings.ToLower(strings.TrimSpace(heading))
	h = strings.ReplaceAll(h, "_", " ")
	if idx := strings.Index(h, "("); idx >= 0 {
		h = strings.TrimSpace(h[:idx])
	}
	return collapseSpaces(h)
}

// Chunk cleans a page and splits it into Page > Section records. Every record
// carries the source page, the section path, the source URL and the CC BY-SA
// 3.0 attribution.
func (c *Cleaner) Chunk(page Page, opts ChunkOptions) []schema.WikiSection {
	opts = opts.withDefaults()
	title := NormalizeTitle(page.Title)
	if title == "" {
		return nil
	}

	type ancestor struct {
		level int
		title string
	}

	raw := SplitSections(page.Wikitext)
	out := make([]schema.WikiSection, 0, len(raw))
	stack := make([]ancestor, 0, 8)
	dropLevel := 0
	ordinal := 0
	source := page.Source()

	emit := func(name string, depth int, content string) {
		parts := splitChunks(content, opts.MaxChunkLines)
		for i, part := range parts {
			sectionName := name
			if len(parts) > 1 {
				if name == "" {
					sectionName = fmt.Sprintf("Introduction (part %d)", i+1)
				} else {
					sectionName = fmt.Sprintf("%s (part %d)", name, i+1)
				}
			}
			anchor := AnchorFor(lastSegment(sectionName))
			out = append(out, schema.WikiSection{
				Page:             title,
				Section:          sectionName,
				Anchor:           anchor,
				Ordinal:          ordinal,
				Depth:            depth,
				Content:          part,
				LineCount:        CountLines(part),
				Summary:          Summarize(part, opts.MaxSummaryRunes),
				SourceURL:        SectionURL(title, anchor),
				License:          schema.LicenseWikiCCBYSA,
				MinecraftVersion: opts.MinecraftVersion,
				Source:           source,
				AuthorityTier:    schema.TierSecondary,
			})
			ordinal++
		}
	}

	for _, section := range raw {
		if section.Level == 0 {
			body := c.CleanBody(section.Body)
			if len([]rune(body)) < opts.MinContentRunes {
				continue
			}
			emit("", 0, body)
			continue
		}
		if dropLevel > 0 {
			if section.Level > dropLevel {
				continue
			}
			dropLevel = 0
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= section.Level {
			stack = stack[:len(stack)-1]
		}
		heading := strings.TrimSpace(section.Title)
		if isNoiseHeading(heading) {
			dropLevel = section.Level
			continue
		}
		path := make([]string, 0, len(stack)+1)
		for _, entry := range stack {
			path = append(path, entry.title)
		}
		path = append(path, heading)
		stack = append(stack, ancestor{level: section.Level, title: heading})

		body := c.CleanBody(section.Body)
		if len([]rune(body)) < opts.MinContentRunes {
			continue
		}
		emit(strings.Join(path, sectionPathSeparator), len(path), body)
	}
	return out
}

// sectionPathSeparator joins the heading hierarchy of a section path.
const sectionPathSeparator = " > "

// lastSegment returns the last component of a section path.
func lastSegment(path string) string {
	if idx := strings.LastIndex(path, sectionPathSeparator); idx >= 0 {
		return path[idx+len(sectionPathSeparator):]
	}
	return path
}

// splitChunks splits a long Markdown body into parts of at most maxLines lines,
// preferring blank line boundaries. maxLines <= 0 keeps the body intact.
func splitChunks(content string, maxLines int) []string {
	if content == "" {
		return nil
	}
	if maxLines <= 0 {
		return []string{content}
	}
	lines := strings.Split(content, "\n")
	if len(lines) <= maxLines {
		return []string{content}
	}
	parts := make([]string, 0, len(lines)/maxLines+1)
	start := 0
	for start < len(lines) {
		end := start + maxLines
		if end >= len(lines) {
			parts = append(parts, strings.TrimSpace(strings.Join(lines[start:], "\n")))
			break
		}
		cut := end
		for i := end; i > start+maxLines/2; i-- {
			if strings.TrimSpace(lines[i-1]) == "" {
				cut = i
				break
			}
		}
		parts = append(parts, strings.TrimSpace(strings.Join(lines[start:cut], "\n")))
		start = cut
	}
	out := parts[:0]
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// CountLines returns the number of lines of a Markdown body.
func CountLines(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(content, "\n") + 1
}

// Summarize returns a one line summary of a cleaned section, used by the first
// stage of the two stage lookup. It prefers the first prose line and falls back
// to the first table or code sample.
func Summarize(content string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = DefaultMaxSummaryRunes
	}
	fallback := ""
	inFence := false
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			if fallback == "" {
				fallback = "Code sample"
			}
			continue
		}
		if inFence || line == "" || line == "---" {
			continue
		}
		if strings.HasPrefix(line, "|") {
			if fallback == "" {
				if cells := tableHeaderCells(line); len(cells) > 0 {
					fallback = "Table: " + strings.Join(cells, ", ")
				}
			}
			continue
		}
		cleaned := stripSummaryDecorations(line)
		if cleaned == "" {
			continue
		}
		return truncateRunes(cleaned, maxRunes)
	}
	return truncateRunes(fallback, maxRunes)
}

// tableHeaderCells returns the non separator cells of a Markdown table row.
func tableHeaderCells(line string) []string {
	fields := strings.Split(strings.Trim(line, "|"), "|")
	cells := make([]string, 0, len(fields))
	for _, field := range fields {
		cell := strings.TrimSpace(field)
		if cell == "" || strings.Trim(cell, "-: ") == "" {
			continue
		}
		cells = append(cells, cell)
	}
	return cells
}

// stripSummaryDecorations removes Markdown markup from a summary line.
func stripSummaryDecorations(line string) string {
	replacer := strings.NewReplacer(
		"**", "", "*", "", "`", "", "$", "", "\\|", "|",
	)
	line = replacer.Replace(line)
	line = strings.TrimSpace(line)
	for _, marker := range []string{"- ", "1. ", "#"} {
		if strings.HasPrefix(line, marker) {
			line = strings.TrimSpace(strings.TrimPrefix(line, marker))
		}
	}
	return collapseSpaces(line)
}

// truncateRunes truncates s to at most max runes on a word boundary.
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	cut := max - 1
	for i := cut; i > 0; i-- {
		if runes[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimRight(string(runes[:cut]), " ,;:") + "\u2026"
}
