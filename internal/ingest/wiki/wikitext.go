package wiki

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Cleaner converts MediaWiki wikitext into clean GitHub flavoured Markdown.
// The zero value is ready to use and safe for concurrent use.
type Cleaner struct{}

// NewCleaner returns the default cleaner.
func NewCleaner() *Cleaner { return &Cleaner{} }

// Placeholder delimiters protect literal blocks (code, math, nowiki) from the
// prose pipeline. The bytes are control characters so they never collide with
// real wikitext.
const (
	placeholderOpen  = "\x01"
	placeholderClose = "\x02"
)

// placeholderFor returns the marker that stands in for blocks[index].
func placeholderFor(index int) string {
	return placeholderOpen + strconv.Itoa(index) + placeholderClose
}

// Regular expressions shared by the cleaning pipeline.
var (
	reComment        = regexp.MustCompile("(?s)<!--(?:.*?-->|.*$)")
	reGalleryBlock   = regexp.MustCompile("(?is)<gallery\\b[^>]*>.*?</gallery\\s*>")
	reGallerySelf    = regexp.MustCompile("(?is)<gallery\\b[^>]*?/>")
	reRefBlock       = regexp.MustCompile("(?is)<ref\\b[^>]*>.*?</ref\\s*>")
	reRefSelf        = regexp.MustCompile("(?is)<ref\\b[^>]*?/>")
	reReferences     = regexp.MustCompile("(?is)<references\\b[^>]*?/?>")
	reTemplateStyles = regexp.MustCompile("(?is)<templatestyles\\b[^>]*?/?>")
	reMagicWord      = regexp.MustCompile("__[A-Z]{2,}__")
	reIncludeTag     = regexp.MustCompile("(?i)</?(?:noinclude|includeonly|onlyinclude)\\b[^>]*>")

	reSyntaxHighlight = regexp.MustCompile("(?is)<syntaxhighlight\\b([^>]*)>(.*?)</syntaxhighlight\\s*>")
	reSourceTag       = regexp.MustCompile("(?is)<source\\b([^>]*)>(.*?)</source\\s*>")
	rePreTag          = regexp.MustCompile("(?is)<pre\\b([^>]*)>(.*?)</pre\\s*>")
	reMathTag         = regexp.MustCompile("(?is)<math\\b([^>]*)>(.*?)</math\\s*>")
	reCodeTag         = regexp.MustCompile("(?is)<code\\b[^>]*>(.*?)</code\\s*>")
	reNowikiTag       = regexp.MustCompile("(?is)<nowiki\\b[^>]*>(.*?)</nowiki\\s*>")
	reSelfClosingCode = regexp.MustCompile("(?is)<(?:syntaxhighlight|source|pre|math)\\b[^>]*?/>")
	reLangAttr        = regexp.MustCompile("(?i)\\blang\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)'|([^\\s\"'>]+))")

	reEditionTemplate = regexp.MustCompile("(?i)\\{\\{\\s*(?:only|exclusive|in)\\s*\\|([^{}]*)\\}\\}")
	reHatnoteTemplate = regexp.MustCompile("(?i)\\{\\{\\s*(?:about|for|see|see also|main|hatnote|distinguish|redirect|other uses|further|details|confused)\\s*(?:\\|[^{}]*)?\\}\\}")

	reDropLink     = regexp.MustCompile("(?i)\\[\\[(?:category|file|image|media|template|help|special|user|user talk|talk|draft|module|portal)\\s*:[^\\[\\]]*\\]\\]")
	reInterwiki    = regexp.MustCompile("(?i)\\[\\[(?:[a-z]{2,3}(?:-[a-z]+)?|simple|zh-classical)\\s*:[^\\[\\]]*\\]\\]")
	reColonLink    = regexp.MustCompile("\\[\\[:[^\\[\\]]*\\]\\]")
	rePipedLink    = regexp.MustCompile("\\[\\[([^\\[\\]|]+)\\|([^\\[\\]]*)\\]\\]")
	rePlainLink    = regexp.MustCompile("\\[\\[([^\\[\\]]+)\\]\\]")
	reExternalLink = regexp.MustCompile("\\[(?:https?:)?//[^\\s\\]]+\\s*([^\\]]*)\\]")

	reBreak    = regexp.MustCompile("(?i)<br\\s*/?>")
	reRule     = regexp.MustCompile("(?i)<hr\\s*/?>")
	reListItem = regexp.MustCompile("(?i)<li\\b[^>]*>")
	reAnyTag   = regexp.MustCompile("</?[a-zA-Z][^>]*>")

	reHeading     = regexp.MustCompile("^(={1,6})\\s*(.+?)\\s*(={1,6})\\s*$")
	reDashes      = regexp.MustCompile("^-{4,}$")
	reOrderedList = regexp.MustCompile("^[0-9]+\\. ")
	reMDHeading   = regexp.MustCompile("^#{2,6} ")
	reSpaces      = regexp.MustCompile("[ \\t]{2,}")
	reBlankRuns   = regexp.MustCompile("\\n{3,}")
)

// maskRegexes are the regions whose content must never be read as markup.
var maskRegexes = []*regexp.Regexp{
	reComment,
	reGalleryBlock,
	reSyntaxHighlight,
	reSourceTag,
	rePreTag,
	reNowikiTag,
	reMathTag,
	reCodeTag,
}

// CleanBody converts the wikitext body of one section into Markdown.
func (c *Cleaner) CleanBody(wikitext string) string {
	s := wikitext
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = stripComments(s)

	blocks := make([]string, 0, 4)
	s = protectCodeBlocks(s, &blocks)

	s = reGalleryBlock.ReplaceAllString(s, "")
	s = reGallerySelf.ReplaceAllString(s, "")
	s = reRefBlock.ReplaceAllString(s, "")
	s = reRefSelf.ReplaceAllString(s, "")
	s = reReferences.ReplaceAllString(s, "")
	s = reTemplateStyles.ReplaceAllString(s, "")
	s = reMagicWord.ReplaceAllString(s, "")
	s = reIncludeTag.ReplaceAllString(s, "")

	s = filterEditions(s)
	s = c.stripTemplates(s)
	s = convertLinks(s)
	s = convertInlineHTML(s)
	s = convertLists(s)
	s = convertEmphasis(s)
	s = c.convertTables(s)
	s = tidyLines(s)
	s = normalizeMarkdown(s)
	s = restoreBlocks(s, blocks)
	s = reBlankRuns.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// stripComments removes HTML comments, including an unterminated one.
func stripComments(s string) string {
	return reComment.ReplaceAllString(s, "")
}

// protectCodeBlocks replaces code, math and nowiki regions with placeholders
// so that the prose pipeline cannot damage them.
func protectCodeBlocks(s string, blocks *[]string) string {
	s = protectMatches(s, blocks, reSyntaxHighlight, func(m []string) string {
		return fenceBlock(langFromAttrs(m[1]), m[2])
	})
	s = protectMatches(s, blocks, reSourceTag, func(m []string) string {
		return fenceBlock(langFromAttrs(m[1]), m[2])
	})
	s = protectMatches(s, blocks, rePreTag, func(m []string) string {
		return fenceBlock(langFromAttrs(m[1]), m[2])
	})
	s = protectMatches(s, blocks, reMathTag, func(m []string) string {
		body := strings.TrimSpace(m[2])
		if body == "" {
			return ""
		}
		if strings.Contains(strings.ToLower(m[1]), "block") {
			return fenceBlock("math", body)
		}
		return "$" + strings.Join(strings.Fields(body), " ") + "$"
	})
	s = protectMatches(s, blocks, reCodeTag, func(m []string) string {
		body := strings.TrimSpace(m[1])
		if body == "" {
			return ""
		}
		return "`" + body + "`"
	})
	s = protectMatches(s, blocks, reNowikiTag, func(m []string) string {
		return html.UnescapeString(m[1])
	})
	return reSelfClosingCode.ReplaceAllString(s, "")
}

// protectMatches replaces every match of re with a placeholder that stands for
// the rendered text.
func protectMatches(s string, blocks *[]string, re *regexp.Regexp, render func(m []string) string) string {
	return re.ReplaceAllStringFunc(s, func(match string) string {
		m := re.FindStringSubmatch(match)
		if m == nil {
			return ""
		}
		out := render(m)
		if out == "" {
			return ""
		}
		*blocks = append(*blocks, out)
		return placeholderFor(len(*blocks) - 1)
	})
}

// restoreBlocks puts the protected blocks back into the cleaned text.
func restoreBlocks(s string, blocks []string) string {
	for i := len(blocks) - 1; i >= 0; i-- {
		s = strings.ReplaceAll(s, placeholderFor(i), blocks[i])
	}
	return s
}

// fenceBlock renders a fenced code block. The fence grows when the payload
// itself contains backticks so that the block can never be closed early.
func fenceBlock(lang, body string) string {
	body = strings.Trim(body, "\n")
	fence := "```"
	for strings.Contains(body, fence) {
		fence += "`"
	}
	header := fence + lang
	if lang == "" {
		header = fence
	}
	return "\n" + header + "\n" + body + "\n" + fence + "\n"
}

// langFromAttrs extracts the lang attribute of a tag, if any.
func langFromAttrs(attrs string) string {
	m := reLangAttr.FindStringSubmatch(attrs)
	if m == nil {
		return ""
	}
	for _, candidate := range m[1:] {
		if candidate != "" {
			return strings.ToLower(strings.TrimSpace(candidate))
		}
	}
	return ""
}

// filterEditions drops Bedrock Edition only lines and expands Java Edition
// markers in place. A line that carries a Java marker is always kept, because
// dropping it would throw away Java Edition behaviour.
func filterEditions(s string) string {
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if reHatnoteTemplate.MatchString(line) {
			continue
		}
		out, keep := filterEditionLine(line)
		if !keep {
			continue
		}
		kept = append(kept, out)
	}
	return strings.Join(kept, "\n")
}

// filterEditionLine reports whether a single line survives the edition filter.
func filterEditionLine(line string) (string, bool) {
	matches := reEditionTemplate.FindAllStringSubmatch(line, -1)
	if len(matches) == 0 {
		return line, true
	}
	var java, bedrock bool
	for _, m := range matches {
		j, b := editionFamilies(m[1])
		java = java || j
		bedrock = bedrock || b
	}
	if bedrock && !java {
		return "", false
	}
	return reEditionTemplate.ReplaceAllString(line, ""), true
}

// editionFamilies classifies the edition arguments of a {{only}} style
// template.
func editionFamilies(args string) (java, bedrock bool) {
	for _, raw := range strings.Split(args, "|") {
		token := strings.ToLower(strings.TrimSpace(raw))
		token = strings.TrimSpace(strings.TrimPrefix(token, "edition"))
		token = strings.TrimSpace(strings.TrimPrefix(token, "="))
		switch token {
		case "":
		case "java", "je", "java edition":
			java = true
		case "bedrock", "be", "bedrock edition", "pe", "pocket edition", "console",
			"legacy console", "legacy console edition", "new3ds", "new nintendo 3ds",
			"new nintendo 3ds edition", "education", "education edition", "3ds":
			bedrock = true
		}
	}
	return java, bedrock
}

// stripTemplates removes MediaWiki template invocations. Templates that only
// wrap readable text are expanded, infoboxes become small tables and every
// other template (navigation, citations, maintenance banners) is dropped.
func (c *Cleaner) stripTemplates(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		rel := strings.Index(s[i:], "{{")
		if rel < 0 {
			b.WriteString(s[i:])
			break
		}
		start := i + rel
		b.WriteString(s[i:start])
		end := matchTemplateEnd(s, start)
		if end < 0 {
			// Unbalanced braces: drop the opening braces and keep scanning.
			i = start + 2
			continue
		}
		b.WriteString(c.renderTemplate(s[start+2 : end]))
		i = end + 2
	}
	return b.String()
}

// matchTemplateEnd returns the index of the closing braces of the template
// that opens at start, or -1 when the braces are unbalanced.
func matchTemplateEnd(s string, start int) int {
	depth := 0
	for i := start; i < len(s); i++ {
		if i+1 < len(s) && s[i] == '{' && s[i+1] == '{' {
			depth++
			i++
			continue
		}
		if i+1 < len(s) && s[i] == '}' && s[i+1] == '}' {
			depth--
			if depth == 0 {
				return i
			}
			i++
		}
	}
	return -1
}

// renderTemplate turns the inner text of one template into Markdown.
func (c *Cleaner) renderTemplate(inner string) string {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return ""
	}
	parts := splitTemplateArgs(inner)
	name := strings.ToLower(strings.TrimSpace(parts[0]))
	name = strings.TrimSpace(strings.TrimPrefix(name, "subst:"))
	name = strings.TrimSpace(strings.TrimPrefix(name, "safesubst:"))
	args := parts[1:]
	switch {
	case name == "!" || name == "pipe":
		return "|"
	case name == "=" || name == "equals":
		return "="
	case strings.HasPrefix(name, "infobox"):
		return c.renderInfobox(args)
	case name == "convert":
		return renderConvert(args)
	case isPassthroughTemplate(name):
		if arg, ok := firstPositionalArg(args); ok {
			return c.stripTemplates(arg)
		}
		return ""
	default:
		// Navigation boxes, history templates, citation markers and every
		// other template are noise for a specification index.
		return ""
	}
}

// passthroughTemplates lists the templates that only wrap readable text.
var passthroughTemplates = map[string]bool{
	"nowrap": true, "nobr": true, "nobreak": true, "small": true, "big": true,
	"sic": true, "strong": true, "var": true, "tt": true, "kbd": true, "samp": true,
	"mono": true, "nolink": true, "plainlist": true, "quote": true, "center": true,
	"left": true, "right": true, "abbr": true, "tooltip": true, "lang": true,
	"transl": true, "literal": true, "val": true, "formatnum": true, "ucfirst": true,
	"lc": true, "uc": true, "nobold": true, "linktext": true, "delink": true,
	"ca": true, "cx": true, "text": true, "resize": true, "math": true,
}

// isPassthroughTemplate reports whether a template name only wraps text.
func isPassthroughTemplate(name string) bool { return passthroughTemplates[name] }

// firstPositionalArg returns the first unnamed template argument.
func firstPositionalArg(args []string) (string, bool) {
	for _, arg := range args {
		if idx := strings.Index(arg, "="); idx > 0 && isPlainKey(arg[:idx]) {
			continue
		}
		if strings.TrimSpace(arg) == "" {
			continue
		}
		return arg, true
	}
	return "", false
}

// isPlainKey reports whether s can be a named template parameter.
func isPlainKey(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != ' ' {
			return false
		}
	}
	return true
}

// splitTemplateArgs splits the inside of a template on the top level pipe
// characters, ignoring pipes nested in links or other templates.
func splitTemplateArgs(inner string) []string {
	parts := make([]string, 0, 4)
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		if i+1 >= len(inner) {
			continue
		}
		switch {
		case inner[i] == '{' && inner[i+1] == '{', inner[i] == '[' && inner[i+1] == '[':
			depth++
			i++
		case inner[i] == '}' && inner[i+1] == '}', inner[i] == ']' && inner[i+1] == ']':
			if depth > 0 {
				depth--
			}
			i++
		case inner[i] == '|' && depth == 0:
			parts = append(parts, inner[start:i])
			start = i + 1
		}
	}
	parts = append(parts, inner[start:])
	return parts
}

// renderConvert renders {{convert|20|m|ft}} as "20 m (ft)".
func renderConvert(args []string) string {
	values := make([]string, 0, 4)
	for _, arg := range args {
		if idx := strings.Index(arg, "="); idx > 0 && isPlainKey(arg[:idx]) {
			continue
		}
		if strings.TrimSpace(arg) == "" {
			continue
		}
		values = append(values, strings.TrimSpace(arg))
	}
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return values[0]
	}
	out := values[0] + " " + values[1]
	if len(values) > 2 {
		out += " (" + strings.Join(values[2:], " ") + ")"
	}
	return out
}

// infoboxNoiseKeys lists the infobox parameters that carry presentation only.
var infoboxNoiseKeys = map[string]bool{
	"image": true, "images": true, "imagesize": true, "caption": true, "captions": true,
	"sprite": true, "icon": true, "sound": true, "sounds": true, "alt": true,
	"footer": true, "colspan": true, "nocat": true, "invslot": true,
}

// infoboxNoisePrefixes lists the indexed infobox parameters that carry
// presentation only, such as image2 or invimage-32.
var infoboxNoisePrefixes = []string{
	"image", "caption", "sprite", "icon", "sound", "invimage", "invslot", "footer",
}

// renderInfobox turns an infobox into a compact two column Markdown table. The
// property values (hardness, blast resistance, stackable, ...) are exactly the
// kind of facts the knowledge pack exists for, so they are preserved.
func (c *Cleaner) renderInfobox(args []string) string {
	type row struct{ key, value string }
	rows := make([]row, 0, len(args))
	for _, arg := range args {
		key, value, ok := splitAssignment(arg)
		if !ok {
			continue
		}
		if skipInfoboxKey(key) {
			continue
		}
		value = convertLinks(c.stripTemplates(value))
		value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
		value = collapseSpaces(value)
		value = strings.ReplaceAll(value, "|", "\\|")
		if value == "" {
			continue
		}
		rows = append(rows, row{key: prettifyKey(key), value: value})
	}
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n| Property | Value |\n| --- | --- |\n")
	for _, r := range rows {
		b.WriteString("| " + r.key + " | " + r.value + " |\n")
	}
	b.WriteString("\n")
	return b.String()
}

// skipInfoboxKey reports whether an infobox parameter is presentation only.
func skipInfoboxKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if infoboxNoiseKeys[k] {
		return true
	}
	for _, prefix := range infoboxNoisePrefixes {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// splitAssignment splits "key = value" template arguments.
func splitAssignment(arg string) (key, value string, ok bool) {
	idx := strings.Index(arg, "=")
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(arg[:idx])
	if key == "" || !isPlainKey(key) {
		return "", "", false
	}
	return key, arg[idx+1:], true
}

// prettifyKey turns a template parameter name into a readable label.
func prettifyKey(key string) string {
	key = collapseSpaces(strings.ReplaceAll(strings.TrimSpace(key), "_", " "))
	runes := []rune(key)
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// interwikiPrefixes lists the link prefixes whose target lives on another
// wiki. The readable label is kept and the prefix is dropped.
var interwikiPrefixes = map[string]bool{
	"wikipedia": true, "w": true, "wp": true, "mw": true, "commons": true,
	"wiktionary": true, "wikisource": true, "meta": true, "wikidata": true,
}

// convertLinks turns wiki links and external links into plain Markdown text and
// drops file, category and interlanguage links.
func convertLinks(s string) string {
	s = reDropLink.ReplaceAllString(s, "")
	s = reInterwiki.ReplaceAllString(s, "")
	s = reColonLink.ReplaceAllString(s, "")
	s = rePipedLink.ReplaceAllStringFunc(s, func(match string) string {
		m := rePipedLink.FindStringSubmatch(match)
		if m == nil {
			return ""
		}
		label := strings.TrimSpace(m[2])
		if label == "" {
			return stripInterwikiPrefix(strings.TrimSpace(m[1]))
		}
		return label
	})
	s = rePlainLink.ReplaceAllStringFunc(s, func(match string) string {
		m := rePlainLink.FindStringSubmatch(match)
		if m == nil {
			return ""
		}
		return stripInterwikiPrefix(strings.TrimSpace(m[1]))
	})
	return reExternalLink.ReplaceAllString(s, "$1")
}

// stripInterwikiPrefix drops a leading interwiki prefix such as "wikipedia:".
func stripInterwikiPrefix(target string) string {
	idx := strings.Index(target, ":")
	if idx <= 0 {
		return target
	}
	if !interwikiPrefixes[strings.ToLower(strings.TrimSpace(target[:idx]))] {
		return target
	}
	return strings.TrimSpace(target[idx+1:])
}

// convertInlineHTML flattens inline HTML: line breaks become newlines, and
// every other tag is dropped while its text content is kept.
func convertInlineHTML(s string) string {
	s = reBreak.ReplaceAllString(s, "\n")
	s = reRule.ReplaceAllString(s, "\n\n---\n\n")
	s = reListItem.ReplaceAllString(s, "\n- ")
	s = reAnyTag.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

// convertLists turns MediaWiki list markers into Markdown list items. It runs
// before emphasis conversion so that a bold line ("”'x”'") can never be
// mistaken for a nested list.
func convertLists(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			lines[i] = ""
			continue
		}
		if converted, ok := convertListLine(trimmed); ok {
			lines[i] = converted
		}
	}
	return strings.Join(lines, "\n")
}

// convertListLine converts one list or indented line. Markdown headings are
// left alone so that cleaning an already cleaned body is a no-op.
func convertListLine(line string) (string, bool) {
	if line == "" || reMDHeading.MatchString(line) {
		return "", false
	}
	depth := 0
	for depth < len(line) && (line[depth] == '*' || line[depth] == '#') {
		depth++
	}
	if depth > 0 {
		rest := strings.TrimSpace(line[depth:])
		if rest == "" {
			return "", true
		}
		indent := strings.Repeat("  ", depth-1)
		if line[depth-1] == '#' {
			return indent + "1. " + rest, true
		}
		return indent + "- " + rest, true
	}
	if line[0] == ';' || line[0] == ':' {
		rest := strings.TrimSpace(strings.TrimLeft(line, ";:"))
		if rest == "" {
			return "", true
		}
		return "- " + rest, true
	}
	return "", false
}

// convertEmphasis turns MediaWiki bold and italic markers into Markdown.
func convertEmphasis(s string) string {
	s = strings.ReplaceAll(s, "'''''", "***")
	s = strings.ReplaceAll(s, "'''", "**")
	s = strings.ReplaceAll(s, "''", "*")
	return s
}

// wikiTable accumulates one MediaWiki table while it is converted.
type wikiTable struct {
	caption string
	rows    []wikiTableRow
}

// wikiTableRow is one row of a MediaWiki table.
type wikiTableRow struct {
	header bool
	cells  []string
}

// addRow starts a new row.
func (t *wikiTable) addRow() {
	t.rows = append(t.rows, wikiTableRow{})
}

// addCells appends cells to the current row, splitting on the inline cell
// separator.
func (t *wikiTable) addCells(content, separator string, header bool) {
	if len(t.rows) == 0 {
		t.addRow()
	}
	row := &t.rows[len(t.rows)-1]
	if len(row.cells) == 0 {
		row.header = header
	}
	for _, raw := range strings.Split(content, separator) {
		row.cells = append(row.cells, cleanCell(raw))
	}
}

// appendToLastCell continues the last cell on a wrapped line.
func (t *wikiTable) appendToLastCell(text string) {
	if len(t.rows) == 0 || text == "" {
		return
	}
	row := &t.rows[len(t.rows)-1]
	if len(row.cells) == 0 {
		row.cells = append(row.cells, text)
		return
	}
	last := len(row.cells) - 1
	if row.cells[last] == "" {
		row.cells[last] = text
		return
	}
	row.cells[last] += " " + text
}

// render turns the table into Markdown table lines.
func (t *wikiTable) render() []string {
	cols := 0
	for _, row := range t.rows {
		if len(row.cells) > cols {
			cols = len(row.cells)
		}
	}
	if cols == 0 {
		return nil
	}
	out := make([]string, 0, len(t.rows)+5)
	out = append(out, "")
	if t.caption != "" {
		out = append(out, "**"+t.caption+"**", "")
	}
	header := make([]string, cols)
	hasHeader := false
	body := make([][]string, 0, len(t.rows))
	for _, row := range t.rows {
		cells := padCells(row.cells, cols)
		if row.header && !hasHeader {
			hasHeader = true
			copy(header, cells)
			continue
		}
		body = append(body, cells)
	}
	if !hasHeader {
		for i := range header {
			header[i] = "Column " + strconv.Itoa(i+1)
		}
	}
	separator := make([]string, cols)
	for i := range separator {
		separator[i] = "---"
	}
	out = append(out, renderTableRow(header), renderTableRow(separator))
	for _, cells := range body {
		out = append(out, renderTableRow(cells))
	}
	out = append(out, "")
	return out
}

// padCells pads or truncates a row to the table width.
func padCells(cells []string, cols int) []string {
	out := make([]string, cols)
	for i := 0; i < cols && i < len(cells); i++ {
		out[i] = cells[i]
	}
	return out
}

// renderTableRow renders one Markdown table row.
func renderTableRow(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |"
}

// convertTables rewrites every MediaWiki table of a body as a Markdown table.
func (c *Cleaner) convertTables(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	var table *wikiTable
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if table == nil {
			if strings.HasPrefix(trimmed, "{|") {
				table = &wikiTable{}
				continue
			}
			out = append(out, line)
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "|}"):
			out = append(out, table.render()...)
			table = nil
		case strings.HasPrefix(trimmed, "|-"):
			table.addRow()
		case strings.HasPrefix(trimmed, "|+"):
			table.caption = strings.TrimSpace(strings.TrimPrefix(trimmed, "|+"))
		case strings.HasPrefix(trimmed, "!"):
			table.addCells(strings.TrimPrefix(trimmed, "!"), "!!", true)
		case strings.HasPrefix(trimmed, "|"):
			table.addCells(strings.TrimPrefix(trimmed, "|"), "||", false)
		case trimmed == "":
			continue
		default:
			table.appendToLastCell(collapseSpaces(trimmed))
		}
	}
	if table != nil {
		out = append(out, table.render()...)
	}
	return strings.Join(out, "\n")
}

// cleanCell normalises one table cell: attributes are dropped and pipes are
// escaped so they cannot break the Markdown table.
func cleanCell(raw string) string {
	cell := strings.TrimSpace(raw)
	if idx := strings.Index(cell, "|"); idx >= 0 && looksLikeCellAttrs(cell[:idx]) {
		cell = strings.TrimSpace(cell[idx+1:])
	}
	cell = strings.ReplaceAll(cell, "\n", " ")
	cell = collapseSpaces(cell)
	cell = strings.ReplaceAll(cell, "|", "\\|")
	return strings.TrimSpace(cell)
}

// cellAttrKeywords lists the cell attribute names MediaWiki allows.
var cellAttrKeywords = []string{
	"align", "style", "class", "scope", "colspan", "rowspan", "width", "height",
	"valign", "bgcolor", "nowrap", "data-",
}

// looksLikeCellAttrs reports whether the text before a pipe is a list of cell
// attributes rather than cell content.
func looksLikeCellAttrs(prefix string) bool {
	p := strings.ToLower(strings.TrimSpace(prefix))
	if p == "" {
		return false
	}
	if strings.Contains(p, "=") {
		return true
	}
	for _, attr := range cellAttrKeywords {
		if strings.HasPrefix(p, attr) {
			return true
		}
	}
	return false
}

// tidyLines normalises every line: horizontal rules, headings and surrounding
// whitespace.
func tidyLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			lines[i] = ""
			continue
		}
		if reDashes.MatchString(trimmed) {
			lines[i] = "---"
			continue
		}
		if title, level, ok := parseHeading(trimmed); ok {
			lines[i] = strings.Repeat("#", level) + " " + title
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		body := strings.TrimRight(collapseSpaces(trimmed), " \t")
		if indent != "" && isMarkdownListLine(body) {
			lines[i] = indent + body
			continue
		}
		lines[i] = body
	}
	return strings.Join(lines, "\n")
}

// isMarkdownListLine reports whether a line is a Markdown list item whose
// indentation must be preserved.
func isMarkdownListLine(line string) bool {
	if strings.HasPrefix(line, "- ") {
		return true
	}
	return reOrderedList.MatchString(line)
}

// normalizeMarkdown collapses runs of blank lines.
func normalizeMarkdown(s string) string {
	return strings.TrimSpace(reBlankRuns.ReplaceAllString(s, "\n\n"))
}

// collapseSpaces collapses runs of spaces and tabs while preserving leading
// indentation.
func collapseSpaces(line string) string {
	lead := 0
	for lead < len(line) && (line[lead] == ' ' || line[lead] == '\t') {
		lead++
	}
	return line[:lead] + reSpaces.ReplaceAllString(line[lead:], " ")
}
