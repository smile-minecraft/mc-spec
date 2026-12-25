package wiki

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DumpOptions configures the MediaWiki XML dump parser.
type DumpOptions struct {
	// Origin marks where the dump was collected from.
	Origin Origin
	// IncludeRedirects keeps redirect pages. They are dropped by default
	// because they carry no content of their own.
	IncludeRedirects bool
	// IncludeNonMainNamespaces keeps talk, user, template and category pages.
	// Only the main namespace is indexed by default.
	IncludeNonMainNamespaces bool
	// IncludeBedrockOnlyPages keeps pages that document Bedrock Edition only
	// behaviour. They are dropped by default.
	IncludeBedrockOnlyPages bool
	// MaxPages stops after this many pages were emitted. Zero means no limit.
	MaxPages int
	// Keep filters pages after the built in rules. Returning false skips the
	// page.
	Keep func(Page) bool
}

// DumpStats reports what the parser saw and what it skipped.
type DumpStats struct {
	PagesSeen          int `json:"pages_seen"`
	PagesEmitted       int `json:"pages_emitted"`
	SkippedNamespace   int `json:"skipped_namespace"`
	SkippedRedirect    int `json:"skipped_redirect"`
	SkippedBedrockOnly int `json:"skipped_bedrock_only"`
	SkippedEmpty       int `json:"skipped_empty"`
}

// xmlPage mirrors one <page> element of a MediaWiki export.
type xmlPage struct {
	Title    string        `xml:"title"`
	NS       int           `xml:"ns"`
	ID       int64         `xml:"id"`
	Redirect *xmlRedirect  `xml:"redirect"`
	Revision []xmlRevision `xml:"revision"`
}

// xmlRedirect marks a redirect page.
type xmlRedirect struct {
	Title string `xml:"title,attr"`
}

// xmlRevision mirrors one <revision> element.
type xmlRevision struct {
	ID        int64   `xml:"id"`
	Timestamp string  `xml:"timestamp"`
	Text      xmlText `xml:"text"`
}

// xmlText carries the wikitext of a revision.
type xmlText struct {
	Bytes int    `xml:"bytes,attr"`
	Value string `xml:",chardata"`
}

// Skip reasons reported by shouldSkipDumpPage.
const (
	skipNone = iota
	skipNamespace
	skipRedirect
	skipBedrock
	skipEmpty
)

// ParseDump streams a MediaWiki XML dump and calls emit for every page that
// survives the filters. The dump is never loaded into memory as a whole.
func ParseDump(r io.Reader, opts DumpOptions, emit func(Page) error) (DumpStats, error) {
	if r == nil {
		return DumpStats{}, errors.New("wiki: nil dump reader")
	}
	if emit == nil {
		return DumpStats{}, errors.New("wiki: nil dump callback")
	}
	origin := opts.Origin
	if origin == "" {
		origin = OriginMinecraftWiki
	}

	decoder := xml.NewDecoder(r)
	decoder.Strict = false

	var stats DumpStats
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return stats, nil
		}
		if err != nil {
			return stats, fmt.Errorf("wiki: parse dump: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "page" {
			continue
		}
		var raw xmlPage
		if err := decoder.DecodeElement(&raw, &start); err != nil {
			return stats, fmt.Errorf("wiki: decode page: %w", err)
		}
		stats.PagesSeen++

		page := convertXMLPage(raw, origin)
		if skip, reason := shouldSkipDumpPage(page, opts); skip {
			switch reason {
			case skipNamespace:
				stats.SkippedNamespace++
			case skipRedirect:
				stats.SkippedRedirect++
			case skipBedrock:
				stats.SkippedBedrockOnly++
			default:
				stats.SkippedEmpty++
			}
			continue
		}
		if opts.Keep != nil && !opts.Keep(page) {
			continue
		}
		if err := emit(page); err != nil {
			return stats, err
		}
		stats.PagesEmitted++
		if opts.MaxPages > 0 && stats.PagesEmitted >= opts.MaxPages {
			return stats, nil
		}
	}
}

// convertXMLPage turns a decoded <page> element into a Page.
func convertXMLPage(raw xmlPage, origin Origin) Page {
	page := Page{
		PageID:    raw.ID,
		Title:     NormalizeTitle(raw.Title),
		Namespace: raw.NS,
		Origin:    origin,
		Redirect:  raw.Redirect != nil,
	}
	if len(raw.Revision) > 0 {
		rev := raw.Revision[len(raw.Revision)-1]
		page.Revision = rev.ID
		page.Timestamp = strings.TrimSpace(rev.Timestamp)
		page.Wikitext = rev.Text.Value
	}
	return page
}

// shouldSkipDumpPage applies the built in dump filters.
func shouldSkipDumpPage(page Page, opts DumpOptions) (bool, int) {
	if page.Namespace != 0 && !opts.IncludeNonMainNamespaces {
		return true, skipNamespace
	}
	if page.IsRedirect() && !opts.IncludeRedirects {
		return true, skipRedirect
	}
	if page.IsBedrockOnly() && !opts.IncludeBedrockOnlyPages {
		return true, skipBedrock
	}
	if strings.TrimSpace(page.Wikitext) == "" {
		return true, skipEmpty
	}
	return false, skipNone
}
