package docs

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

// markdownHeadingPattern matches an ATX heading line.
var markdownHeadingPattern = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

// markdownDeprecationPattern matches the wording upstream guides use to flag a
// deprecated API or workflow.
var markdownDeprecationPattern = regexp.MustCompile(`(?i)deprecat(?:ed|ion|es)?`)

// markdownSection is one heading delimited chunk of a Markdown page.
type markdownSection struct {
	level   int
	heading string
	anchor  string
	path    []string
	content string
}

// ParseMarkdown splits one Markdown documentation page into one symbol per
// heading section. The leading YAML frontmatter is stripped before the page is
// chunked, and the frontmatter title becomes the owner of every section so that
// symbols of different pages never collide.
func ParseMarkdown(in Source) ([]Symbol, error) {
	meta, body := splitFrontMatter(string(in.Content))
	sections := splitMarkdownSections(body)

	title := meta["title"]
	if title == "" {
		for _, section := range sections {
			if section.level == 1 && section.heading != "" {
				title = section.heading
				break
			}
		}
	}
	if title == "" {
		title = strings.TrimSuffix(path.Base(in.Path), path.Ext(in.Path))
	}
	if title == "" {
		title = "untitled"
	}

	pageDeprecated := isTruthy(meta["deprecated"])
	pageSince := meta["deprecated_since"]
	if pageSince == "" {
		pageSince = meta["since"]
	}

	symbols := make([]Symbol, 0, len(sections))
	for _, section := range sections {
		if section.heading == "" {
			continue
		}
		own := ownContent(section.content)
		dep := detectMarkdownDeprecation(section.heading, own)
		if pageDeprecated && section.level == 1 {
			dep.deprecated = true
			if dep.since == "" {
				dep.since = pageSince
			}
		}
		summary := Summarize(own)
		if section.level == 1 && meta["description"] != "" {
			summary = Summarize(meta["description"])
		}

		kind := "section"
		if section.level == 1 {
			kind = "page"
		}

		sym := Symbol{
			Module:          in.Module,
			CoreVersion:     in.CoreVersion,
			Kind:            kind,
			Owner:           title,
			Name:            section.heading,
			Signature:       strings.Join(section.path, " > "),
			Summary:         summary,
			Body:            section.content,
			Deprecated:      dep.deprecated,
			DeprecatedSince: dep.since,
			Replacement:     dep.replacement,
			ForRemoval:      dep.forRemoval,
			SourceURL:       in.SourceURL,
		}
		sym.normalize()
		symbols = append(symbols, sym)
	}
	return symbols, nil
}

// splitMarkdownSections chunks a Markdown body at its ATX headings. The content
// of a section runs until the next heading of the same or a higher level, so a
// parent section keeps its subsections in the drill-down text. Headings inside
// fenced code blocks are ignored.
func splitMarkdownSections(body string) []markdownSection {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")

	type heading struct {
		line  int
		level int
		text  string
	}
	var heads []heading
	inFence := false
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			switch {
			case !inFence:
				inFence, fence = true, marker
			case strings.HasPrefix(trimmed, fence):
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if m := markdownHeadingPattern.FindStringSubmatch(line); len(m) == 3 {
			heads = append(heads, heading{line: i, level: len(m[1]), text: strings.TrimSpace(m[2])})
		}
	}

	sections := make([]markdownSection, 0, len(heads))
	stack := make([]heading, 0, 8)
	for idx, head := range heads {
		for len(stack) > 0 && stack[len(stack)-1].level >= head.level {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, head)
		breadcrumb := make([]string, 0, len(stack))
		for _, entry := range stack {
			breadcrumb = append(breadcrumb, entry.text)
		}
		end := len(lines)
		for _, next := range heads[idx+1:] {
			if next.level <= head.level {
				end = next.line
				break
			}
		}
		content := ""
		if end > head.line+1 {
			content = strings.TrimSpace(strings.Join(lines[head.line+1:end], "\n"))
		}
		sections = append(sections, markdownSection{
			level:   head.level,
			heading: head.text,
			anchor:  slugify(head.text),
			path:    breadcrumb,
			content: content,
		})
	}
	return sections
}

// ownContent returns the part of a section body that belongs to the section
// itself, dropping the subsections it keeps for context.
func ownContent(content string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inFence := false
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			marker := trimmed[:3]
			switch {
			case !inFence:
				inFence, fence = true, marker
			case strings.HasPrefix(trimmed, fence):
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if markdownHeadingPattern.MatchString(line) {
			return strings.TrimSpace(strings.Join(lines[:i], "\n"))
		}
	}
	return content
}

// detectMarkdownDeprecation extracts the deprecation notice of a Markdown
// section from its heading and every line that mentions deprecation.
func detectMarkdownDeprecation(heading, content string) deprecationInfo {
	var lines []string
	if markdownDeprecationPattern.MatchString(heading) {
		lines = append(lines, heading)
	}
	for _, line := range strings.Split(content, "\n") {
		if !markdownDeprecationPattern.MatchString(line) {
			continue
		}
		cleaned := strings.TrimSpace(line)
		cleaned = strings.TrimSpace(strings.TrimLeft(cleaned, ">#*-"))
		if cleaned == "" {
			continue
		}
		lines = append(lines, cleaned)
	}
	if len(lines) == 0 {
		return deprecationInfo{}
	}
	text := strings.Join(lines, " ")
	lower := strings.ToLower(text)
	info := deprecationInfo{
		deprecated:  true,
		comment:     text,
		forRemoval:  strings.Contains(lower, "for removal") || strings.Contains(lower, "will be removed"),
		since:       ParseSince(text),
		replacement: ExtractReplacement(text, false),
	}
	return info
}

// splitFrontMatter strips a leading YAML frontmatter block and returns the flat
// key/value pairs it declares.
func splitFrontMatter(src string) (map[string]string, string) {
	meta := make(map[string]string)
	trimmed := strings.TrimLeft(strings.TrimPrefix(src, "\ufeff"), " \t\r\n")
	if !strings.HasPrefix(trimmed, "---") {
		return meta, src
	}
	lines := strings.Split(trimmed[3:], "\n")
	end := -1
	for i, line := range lines {
		closing := strings.TrimSpace(line)
		if closing == "---" || closing == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return meta, src
	}
	for _, line := range lines[:end] {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			continue
		}
		meta[key] = strings.Trim(strings.TrimSpace(value), "\"'")
	}
	return meta, strings.Join(lines[end+1:], "\n")
}

// isTruthy reports whether a frontmatter value means "yes".
func isTruthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "1", "on":
		return true
	default:
		return false
	}
}

// slugify renders a heading as a GitHub style anchor.
func slugify(s string) string {
	var sb strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			sb.WriteRune(r)
			prevDash = false
		case r == '-':
			if !prevDash {
				sb.WriteRune('-')
				prevDash = true
			}
		default:
			if !prevDash && sb.Len() > 0 {
				sb.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(sb.String(), "-")
}
