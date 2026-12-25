package wiki

import (
	"net/url"
	"strings"
)

// Origin identifies the upstream collection a page was read from. The wiki pack
// merges minecraft.wiki pages with the protocol documentation that was
// originally hosted on wiki.vg and is now part of minecraft.wiki.
type Origin string

// Known page origins.
const (
	OriginMinecraftWiki Origin = "minecraft.wiki"
	OriginWikiVG        Origin = "wiki.vg"
)

// Provenance constants written on every wiki record.
const (
	// SourceName is the source of cleaned minecraft.wiki pages.
	SourceName = "minecraft.wiki (cleaned)"
	// SourceNameWikiVG is the source of the integrated wiki.vg protocol pages.
	SourceNameWikiVG = "wiki.vg (integrated into minecraft.wiki)"
	// PageBaseURL is the canonical base URL of page views.
	PageBaseURL = "https://minecraft.wiki/w/"
)

// Page is one wiki page in wikitext form, independent of how it was fetched.
type Page struct {
	PageID    int64  `json:"page_id,omitempty"`
	Title     string `json:"title"`
	Namespace int    `json:"namespace"`
	Revision  int64  `json:"revision,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
	Wikitext  string `json:"wikitext"`
	Origin    Origin `json:"origin,omitempty"`
	Redirect  bool   `json:"redirect,omitempty"`
}

// Source returns the provenance string stored on the records of the page.
func (p Page) Source() string {
	if p.Origin == OriginWikiVG {
		return SourceNameWikiVG
	}
	return SourceName
}

// URL returns the canonical page URL.
func (p Page) URL() string { return PageURL(p.Title) }

// IsRedirect reports whether the page is a MediaWiki redirect. Redirects carry
// no content of their own and are never indexed.
func (p Page) IsRedirect() bool {
	if p.Redirect {
		return true
	}
	return IsRedirectText(p.Wikitext)
}

// IsBedrockOnly reports whether the page documents Bedrock Edition only
// behaviour and therefore must not be indexed.
func (p Page) IsBedrockOnly() bool { return IsBedrockOnlyTitle(p.Title) }

// IsRedirectText reports whether wikitext is a redirect.
func IsRedirectText(wikitext string) bool {
	trimmed := strings.TrimLeft(stripComments(wikitext), " \t\r\n")
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "#redirect") || strings.HasPrefix(lower, "#redir")
}

// IsBedrockOnlyTitle reports whether a page title documents an edition other
// than Java Edition. Such pages would teach the model Bedrock rules, so the
// ETL pipeline never indexes them.
func IsBedrockOnlyTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	for _, marker := range bedrockTitleMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// bedrockTitleMarkers lists the page title fragments that identify a
// non-Java Edition page.
var bedrockTitleMarkers = []string{
	"bedrock edition",
	"bedrock",
	"pocket edition",
	"legacy console edition",
	"new nintendo 3ds edition",
	"education edition",
}

// NormalizeTitle turns a MediaWiki title into its canonical display form:
// underscores become spaces and surrounding whitespace is trimmed.
func NormalizeTitle(title string) string {
	title = strings.ReplaceAll(title, "_", " ")
	return strings.TrimSpace(title)
}

// PageURL returns the canonical URL of a page title.
func PageURL(title string) string {
	return PageBaseURL + escapeTitle(NormalizeTitle(title))
}

// SectionURL returns the canonical URL of a section inside a page. An empty
// anchor returns the bare page URL.
func SectionURL(page, anchor string) string {
	base := PageURL(page)
	if anchor == "" {
		return base
	}
	return base + "#" + anchor
}

// AnchorFor returns the MediaWiki anchor fragment of a section heading.
func AnchorFor(heading string) string {
	heading = strings.TrimSpace(heading)
	if heading == "" {
		return ""
	}
	replaced := strings.ReplaceAll(heading, " ", "_")
	return escapeTitle(replaced)
}

// escapeTitle percent-encodes a page title while keeping the subpage slash
// separator readable.
func escapeTitle(title string) string {
	segments := strings.Split(title, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(strings.ReplaceAll(segment, " ", "_"))
	}
	return strings.Join(segments, "/")
}
