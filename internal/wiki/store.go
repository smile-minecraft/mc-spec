// Package wiki is the read side of the wiki knowledge pack.
//
// It exposes the two stage lookup the MCP and CLI surfaces share: Search
// returns Top-K section summaries, ReadSection drills into one Page > Section
// chunk under a bounded line budget. Every result carries the source page, the
// section title, the authority tier and the CC BY-SA 3.0 attribution required
// by minecraft.wiki.
package wiki

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Attribution and budget constants carried by every wiki result.
const (
	// License is the license every wiki record is published under.
	License = schema.LicenseWikiCCBYSA
	// AuthorityTier is the trust level of wiki content: useful context that
	// never overrides primary game data.
	AuthorityTier = schema.TierSecondary
	// DefaultMaxReadLines is the drill-down budget of one section.
	DefaultMaxReadLines = schema.DefaultMaxReadLines
	// DefaultSearchLimit is used when a caller passes a non-positive limit.
	DefaultSearchLimit = db.DefaultSearchLimit
	// MaxSearchLimit caps the number of summaries one search may return.
	MaxSearchLimit = db.MaxSearchLimit
	// PageBaseURL is the canonical page URL prefix of minecraft.wiki.
	PageBaseURL = "https://minecraft.wiki/w/"
	// SectionSeparator joins the page and section parts of a result path.
	SectionSeparator = " > "
)

// Errors returned by this package.
var (
	// ErrNotWikiPack is returned when a database is not a wiki pack.
	ErrNotWikiPack = errors.New("wiki: database is not a wiki pack")
	// ErrNotFound is returned when a page or section does not exist.
	ErrNotFound = db.ErrNotFound
	// ErrEmptyQuery is returned when a search query has no searchable token.
	ErrEmptyQuery = db.ErrEmptyQuery
)

// Store is a handle on one wiki knowledge pack.
type Store struct {
	database *db.DB
	meta     schema.PackMetadata
	ownsDB   bool
}

// Open opens an existing wiki pack in read-only mode.
func Open(path string) (*Store, error) {
	database, err := db.OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	store, err := New(database)
	if err != nil {
		_ = database.Close()
		return nil, err
	}
	store.ownsDB = true
	return store, nil
}

// New wraps an already opened database handle. The handle must carry wiki pack
// metadata.
func New(database *db.DB) (*Store, error) {
	if database == nil {
		return nil, errors.New("wiki: nil database handle")
	}
	meta, err := database.PackMetadata(context.Background())
	if err != nil {
		return nil, err
	}
	if meta.PackKind != schema.PackWiki {
		return nil, fmt.Errorf("%w: pack kind is %q", ErrNotWikiPack, meta.PackKind)
	}
	return &Store{database: database, meta: meta}, nil
}

// Close releases the underlying handle when the store opened it.
func (s *Store) Close() error {
	if s == nil || s.database == nil || !s.ownsDB {
		return nil
	}
	return s.database.Close()
}

// Metadata returns the pack metadata row.
func (s *Store) Metadata() schema.PackMetadata { return s.meta }

// MaxReadLines returns the drill-down budget of the pack.
func (s *Store) MaxReadLines() int {
	if s.meta.MaxReadLines > 0 {
		return s.meta.MaxReadLines
	}
	return DefaultMaxReadLines
}

// Authority returns the pack level attribution.
func (s *Store) Authority() schema.AuthorityMetadata {
	authority := s.meta.Authority()
	if !authority.Tier.Valid() {
		authority.Tier = AuthorityTier
	}
	if authority.License == "" {
		authority.License = License
	}
	return authority
}

// Result is one hit of the first stage search: a compact summary plus the
// attribution of the section it came from.
type Result struct {
	Page      string                   `json:"page"`
	Section   string                   `json:"section"`
	Path      string                   `json:"path"`
	Summary   string                   `json:"summary"`
	Score     float64                  `json:"score"`
	Anchor    string                   `json:"anchor,omitempty"`
	SourceURL string                   `json:"source_url"`
	License   string                   `json:"license"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// Section is the second stage drill-down payload of one Page > Section chunk.
type Section struct {
	Page       string                   `json:"page"`
	Section    string                   `json:"section"`
	Path       string                   `json:"path"`
	Anchor     string                   `json:"anchor,omitempty"`
	Ordinal    int                      `json:"ordinal"`
	Depth      int                      `json:"depth"`
	Content    string                   `json:"content"`
	TotalLines int                      `json:"total_lines"`
	Truncated  bool                     `json:"truncated"`
	MaxLines   int                      `json:"max_lines"`
	Summary    string                   `json:"summary"`
	SourceURL  string                   `json:"source_url"`
	License    string                   `json:"license"`
	Authority  schema.AuthorityMetadata `json:"authority"`
}

// Path joins a page and a section into the canonical Page > Section path.
func Path(page, section string) string {
	if section == "" {
		return page
	}
	return page + SectionSeparator + section
}

// Search runs a BM25 full text search over the pack and returns the Top-K
// section summaries. Only summaries are returned: the caller drills into a hit
// with ReadSection.
func (s *Store) Search(ctx context.Context, query string, limit int) ([]Result, error) {
	if strings.TrimSpace(query) == "" {
		return nil, ErrEmptyQuery
	}
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	hits, err := s.database.SearchWikiSections(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(hits))
	for _, hit := range hits {
		item := hit.Item
		results = append(results, Result{
			Page:      item.Page,
			Section:   item.Section,
			Path:      Path(item.Page, item.Section),
			Summary:   item.Summary,
			Score:     hit.Score,
			Anchor:    item.Anchor,
			SourceURL: s.sourceURL(item),
			License:   licenseOf(item.License),
			Authority: s.authority(item),
		})
	}
	return results, nil
}

// ReadSection returns one cleaned section. The content is truncated to
// maxLines lines; a non-positive budget selects the pack default of 120 lines.
// Truncated and TotalLines always tell the caller what was cut.
func (s *Store) ReadSection(ctx context.Context, page, section string, maxLines int) (Section, error) {
	page = strings.TrimSpace(page)
	if page == "" {
		return Section{}, fmt.Errorf("%w: empty page name", ErrNotFound)
	}
	if maxLines <= 0 {
		maxLines = s.MaxReadLines()
	}
	row, err := s.database.WikiSection(ctx, s.meta.MinecraftVersion, page, strings.TrimSpace(section))
	if err != nil {
		return Section{}, err
	}

	content := row.Content
	total := 0
	truncated := false
	if content != "" {
		lines := strings.Split(content, "\n")
		total = len(lines)
		if total > maxLines {
			content = strings.Join(lines[:maxLines], "\n")
			truncated = true
		}
	}

	return Section{
		Page:       row.Page,
		Section:    row.Section,
		Path:       Path(row.Page, row.Section),
		Anchor:     row.Anchor,
		Ordinal:    row.Ordinal,
		Depth:      row.Depth,
		Content:    content,
		TotalLines: total,
		Truncated:  truncated,
		MaxLines:   maxLines,
		Summary:    row.Summary,
		SourceURL:  s.sourceURL(row),
		License:    licenseOf(row.License),
		Authority:  s.authority(row),
	}, nil
}

// sourceURL returns the section URL, falling back to the canonical page URL.
func (s *Store) sourceURL(item schema.WikiSection) string {
	if item.SourceURL != "" {
		return item.SourceURL
	}
	base := PageBaseURL
	if s.meta.SourceURL != "" {
		base = strings.TrimRight(s.meta.SourceURL, "/") + "/w/"
	}
	link := base + escapeTitle(item.Page)
	if item.Anchor != "" {
		link += "#" + item.Anchor
	}
	return link
}

// authority returns the attribution of one row, filling every missing field
// from the pack metadata so a result can never lose its tier or license.
func (s *Store) authority(item schema.WikiSection) schema.AuthorityMetadata {
	tier := item.AuthorityTier
	if !tier.Valid() {
		tier = AuthorityTier
	}
	source := item.Source
	if source == "" {
		source = s.meta.Source
	}
	link := item.SourceURL
	if link == "" {
		link = s.sourceURL(item)
	}
	version := item.MinecraftVersion
	if version == "" {
		version = s.meta.MinecraftVersion
	}
	return schema.AuthorityMetadata{
		Tier:             tier,
		Source:           source,
		PackKind:         schema.PackWiki,
		License:          licenseOf(item.License),
		SourceURL:        link,
		MinecraftVersion: version,
	}
}

// licenseOf forces the CC BY-SA 3.0 attribution when a row has none.
func licenseOf(license string) string {
	if strings.TrimSpace(license) == "" {
		return License
	}
	return license
}

// escapeTitle percent-encodes a page title, keeping subpage slashes readable.
func escapeTitle(title string) string {
	segments := strings.Split(strings.TrimSpace(title), "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(strings.ReplaceAll(segment, " ", "_"))
	}
	return strings.Join(segments, "/")
}
