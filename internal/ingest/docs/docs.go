// Package docs builds the docs knowledge pack from vendor documentation.
//
// Three source formats are supported:
//
//	Javadoc HTML   Paper / Folia / Adventure API references
//	Markdown       Paper / Folia / Adventure / MiniMessage / PumpkinMC guides
//	Rustdoc JSON   PumpkinMC (rustdoc --output-format json)
//
// Every parser produces the same Symbol model. The builder turns those symbols
// into api_symbols rows, keeping the compact signature digest (doc_summary) and
// the full documentation text (doc_body) in separate columns so the query layer
// can answer a lookup without reading the whole page.
package docs

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Module identifies the ecosystem a documentation source belongs to. It is
// stored in the core column of api_symbols.
type Module string

// Supported documentation modules.
const (
	// ModulePaper is the Paper server API and documentation.
	ModulePaper Module = "paper"
	// ModuleFolia is the Folia regionised scheduler API and documentation.
	ModuleFolia Module = "folia"
	// ModuleAdventure is the Kyori Adventure API and documentation.
	ModuleAdventure Module = "adventure"
	// ModuleMiniMessage is the Adventure MiniMessage user guide.
	ModuleMiniMessage Module = "minimessage"
	// ModulePumpkin is the PumpkinMC server documentation and Rust API.
	ModulePumpkin Module = "pumpkin"
)

// AllModules lists every supported documentation module in a stable order.
func AllModules() []Module {
	return []Module{ModulePaper, ModuleFolia, ModuleAdventure, ModuleMiniMessage, ModulePumpkin}
}

// Valid reports whether the module is one of the supported ecosystems.
func (m Module) Valid() bool {
	for _, known := range AllModules() {
		if m == known {
			return true
		}
	}
	return false
}

// String implements fmt.Stringer.
func (m Module) String() string { return string(m) }

// ParseModule maps a directory or label onto a Module. It accepts the common
// spellings used by the upstream repositories ("papermc", "kyori", ...).
func ParseModule(s string) (Module, bool) {
	key := strings.ToLower(strings.TrimSpace(s))
	key = strings.TrimSuffix(key, ".git")
	key = strings.TrimSuffix(key, "-docs")
	switch key {
	case "paper", "papermc", "paper-api", "paperapi":
		return ModulePaper, true
	case "folia":
		return ModuleFolia, true
	case "adventure", "kyori", "kyori-adventure", "adventure-api":
		return ModuleAdventure, true
	case "minimessage", "mini-message", "mm", "minimessage-docs":
		return ModuleMiniMessage, true
	case "pumpkin", "pumpkinmc", "pumpkin-mc", "pumpkin-docs":
		return ModulePumpkin, true
	default:
		return "", false
	}
}

// Format identifies the wire format of a documentation source.
type Format string

// Supported source formats.
const (
	// FormatJavadoc is a Javadoc HTML page.
	FormatJavadoc Format = "javadoc"
	// FormatMarkdown is a Markdown documentation page.
	FormatMarkdown Format = "markdown"
	// FormatRustdoc is a rustdoc JSON crate description.
	FormatRustdoc Format = "rustdoc"
)

// Source is one documentation file to parse.
type Source struct {
	// Path is the file name or relative path the content came from.
	Path string
	// Module is the ecosystem the file documents.
	Module Module
	// CoreVersion is the upstream release the file was taken from.
	CoreVersion string
	// SourceURL is the canonical URL of the page, when one is known.
	SourceURL string
	// Format overrides the format inferred from Path when set.
	Format Format
	// Content is the raw file content.
	Content []byte
}

// InferFormat guesses the source format from a file name.
func InferFormat(path string) Format {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".json"):
		return FormatRustdoc
	case strings.HasSuffix(lower, ".html"), strings.HasSuffix(lower, ".htm"):
		return FormatJavadoc
	case strings.HasSuffix(lower, ".md"), strings.HasSuffix(lower, ".markdown"):
		return FormatMarkdown
	default:
		return ""
	}
}

// Parse dispatches to the parser that matches the source format.
func Parse(in Source) ([]Symbol, error) {
	format := in.Format
	if format == "" {
		format = InferFormat(in.Path)
	}
	switch format {
	case FormatJavadoc:
		return ParseJavadoc(in)
	case FormatMarkdown:
		return ParseMarkdown(in)
	case FormatRustdoc:
		return ParseRustdoc(in)
	default:
		return nil, fmt.Errorf("docs: unsupported source format %q for %q", format, in.Path)
	}
}

// Parameter is one declared parameter of a method or function signature.
type Parameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Symbol is one documentation record extracted from a source file, before it
// is written to the docs pack.
//
// Summary is the compact digest surfaced by a lookup; Body is the complete
// documentation text surfaced only by a drill-down. Deprecation information is
// kept verbatim in Body and repeated in the structured fields so migration
// advice survives a lookup that never reads Body.
type Symbol struct {
	Module          Module
	CoreVersion     string
	Kind            string
	Package         string
	Owner           string
	Name            string
	Signature       string
	ReturnType      string
	Parameters      []Parameter
	Summary         string
	Body            string
	Deprecated      bool
	DeprecatedSince string
	Replacement     string
	ForRemoval      bool
	SourceURL       string
}

// SummaryLimit is the maximum length in runes of a compact symbol digest.
const SummaryLimit = 240

// CollapseWhitespace trims text and collapses every whitespace run, including
// the non breaking spaces Javadoc emits, into a single ASCII space.
func CollapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Summarize returns the first sentence of a documentation text as a compact one
// line digest. Long sentences are cut at the last word boundary.
func Summarize(text string) string {
	flat := CollapseWhitespace(text)
	if flat == "" {
		return ""
	}
	runes := []rune(flat)
	end := len(runes)
	for i, r := range runes {
		if r != '.' && r != '!' && r != '?' && r != '。' && r != '！' && r != '？' {
			continue
		}
		if i+1 >= len(runes) || unicode.IsSpace(runes[i+1]) {
			end = i + 1
			break
		}
	}
	out := strings.TrimSpace(string(runes[:end]))
	digest := []rune(out)
	if len(digest) > SummaryLimit {
		cut := SummaryLimit
		for i := cut; i > 0; i-- {
			if unicode.IsSpace(digest[i]) {
				cut = i
				break
			}
		}
		out = strings.TrimSpace(string(digest[:cut])) + "…"
	}
	return out
}

// inlineTagPattern matches the Javadoc inline tags ({@link X}, {@code X}, ...).
var inlineTagPattern = regexp.MustCompile(`\{@(\w+)\s+([^}]*)\}`)

// StripInlineTags replaces Javadoc inline tags with the text they wrap. Link
// style tags keep their target because that target is the API name a caller
// needs, while code and literal tags keep their content verbatim.
func StripInlineTags(text string) string {
	if !strings.Contains(text, "{@") {
		return text
	}
	return inlineTagPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := inlineTagPattern.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		tag := strings.ToLower(parts[1])
		body := strings.TrimSpace(parts[2])
		switch tag {
		case "code", "literal":
			return body
		case "link", "linkplain", "value":
			fields := strings.Fields(body)
			if len(fields) == 0 {
				return ""
			}
			return fields[0]
		default:
			return body
		}
	})
}

// replacementPatterns describe the phrasings upstream documentation uses to
// recommend a replacement API, most specific first.
var replacementPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\buse\s+([^.;]+?)\s+instead\b`),
	regexp.MustCompile(`(?i)\binstead\s*,?\s+use\s+([^.;]+)`),
	regexp.MustCompile(`(?i)\breplaced\s+by\s+([^.;]+)`),
	regexp.MustCompile(`(?i)\bmigrate\s+to\s+([^.;]+)`),
	regexp.MustCompile(`(?i)\bswitch\s+to\s+([^.;]+)`),
	regexp.MustCompile(`(?i)\bprefer\s+([^.;]+)`),
	regexp.MustCompile(`(?i)\bsee\s+([^.;]+)`),
}

// ExtractReplacement returns the migration advice contained in a deprecation
// message. When no explicit "use X instead" style sentence is present the
// cleaned message itself is returned if fallback is true, otherwise the empty
// string is returned.
func ExtractReplacement(text string, fallback bool) string {
	clean := CollapseWhitespace(StripInlineTags(text))
	if clean == "" {
		return ""
	}
	for _, re := range replacementPatterns {
		if m := re.FindStringSubmatch(clean); len(m) == 2 {
			if v := tidyReplacement(m[1]); v != "" {
				return v
			}
		}
	}
	if fallback {
		return tidyReplacement(clean)
	}
	return ""
}

// tidyReplacement trims the sentence punctuation that surrounds a replacement
// suggestion.
func tidyReplacement(s string) string {
	s = CollapseWhitespace(s)
	s = strings.Trim(s, " .,;:")
	s = strings.TrimPrefix(s, "the ")
	return strings.TrimSpace(s)
}

// sincePattern matches "since=1.19", "since: 1.20.4" and similar version pins.
var sincePattern = regexp.MustCompile(`(?i)since\s*[=:]\s*"?([0-9][0-9A-Za-z.+_-]*)"?`)

// ParseSince extracts a version pin from a deprecation message.
func ParseSince(text string) string {
	m := sincePattern.FindStringSubmatch(text)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// normalize fills the fields every symbol needs and trims the rest.
func (s *Symbol) normalize() {
	s.Kind = strings.TrimSpace(s.Kind)
	s.Package = strings.TrimSpace(s.Package)
	s.Owner = strings.TrimSpace(s.Owner)
	s.Name = strings.TrimSpace(s.Name)
	s.Signature = CollapseWhitespace(s.Signature)
	s.ReturnType = CollapseWhitespace(s.ReturnType)
	s.CoreVersion = strings.TrimSpace(s.CoreVersion)
	s.DeprecatedSince = strings.TrimSpace(s.DeprecatedSince)
	s.Replacement = strings.TrimSpace(s.Replacement)
	s.Body = strings.TrimRight(strings.TrimSpace(s.Body), "\n")
	s.Summary = strings.TrimSpace(s.Summary)
	if s.Kind == "" {
		s.Kind = "section"
	}
	if s.Name == "" && s.Signature != "" {
		s.Name = s.Signature
	}
	if s.Signature == "" {
		s.Signature = s.Name
	}
	if s.Owner == "" {
		s.Owner = s.Package
	}
	if s.Owner == "" {
		s.Owner = s.Name
	}
	if s.Summary == "" {
		s.Summary = Summarize(s.Body)
	}
}

// key is the uniqueness key of a symbol inside one pack.
func (s Symbol) key() string {
	return strings.Join([]string{string(s.Module), s.Owner, s.Name, s.Signature}, "\x00")
}

// SortSymbols orders symbols deterministically by module, owner, name and
// signature.
func SortSymbols(symbols []Symbol) {
	sort.SliceStable(symbols, func(i, j int) bool {
		a, b := symbols[i], symbols[j]
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		if a.Owner != b.Owner {
			return a.Owner < b.Owner
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Signature != b.Signature {
			return a.Signature < b.Signature
		}
		return a.Kind < b.Kind
	})
}

// DedupeSymbols keeps one symbol per uniqueness key. When a source repeats a
// symbol the record with the longest documentation body wins, and ties keep the
// first occurrence so the result stays deterministic.
func DedupeSymbols(symbols []Symbol) []Symbol {
	SortSymbols(symbols)
	out := make([]Symbol, 0, len(symbols))
	index := make(map[string]int, len(symbols))
	for _, s := range symbols {
		key := s.key()
		if at, seen := index[key]; seen {
			if len(s.Body) > len(out[at].Body) {
				out[at] = s
			}
			continue
		}
		index[key] = len(out)
		out = append(out, s)
	}
	return out
}
