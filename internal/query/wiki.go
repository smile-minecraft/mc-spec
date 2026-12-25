package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
	"github.com/smile-minecraft/mc-spec/internal/wiki"
)

// WikiQuery configures the first stage lookup over the wiki pack.
type WikiQuery struct {
	// Query is the free text search over the cleaned wiki sections.
	Query string
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Limit caps the number of section summaries returned.
	Limit int
}

// WikiResult is the answer of a wiki search: Top-K section summaries, each
// carrying its source page, section title and the CC BY-SA 3.0 attribution.
type WikiResult struct {
	Query       string                   `json:"query"`
	Version     string                   `json:"version"`
	Limit       int                      `json:"limit"`
	Count       int                      `json:"count"`
	Hits        []wiki.Result            `json:"hits"`
	Attribution string                   `json:"attribution"`
	Notice      string                   `json:"notice,omitempty"`
	Authority   schema.AuthorityMetadata `json:"authority"`
}

// WikiAttribution is the attribution every wiki response must carry.
const WikiAttribution = "minecraft.wiki content, licensed " + schema.LicenseWikiCCBYSA

// SearchWiki answers a wiki lookup with Top-K section summaries. The section
// bodies are only ever returned by ReadWikiSection.
func (e *Engine) SearchWiki(ctx context.Context, q WikiQuery) (*WikiResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, err := e.wikiStore()
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(q.Query)
	if query == "" {
		return nil, ErrEmptyQuery
	}
	limit := clampLimit(q.Limit)
	hits, err := store.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	meta := store.Metadata()
	authority := store.Authority()
	// The wiki pack is secondary and CC BY-SA 3.0 no matter what the pack row
	// claims: a caller must never mistake it for authoritative game data.
	authority.Tier = schema.TierSecondary
	if strings.TrimSpace(authority.License) == "" {
		authority.License = schema.LicenseWikiCCBYSA
	}
	result := &WikiResult{
		Query:       query,
		Version:     e.versionOf(q.Version),
		Limit:       limit,
		Count:       len(hits),
		Hits:        hits,
		Attribution: WikiAttribution,
		Notice:      versionNotice(meta.MinecraftVersion, e.versionOf(q.Version)),
		Authority:   authority,
	}
	if result.Hits == nil {
		result.Hits = []wiki.Result{}
	}
	return result, nil
}

// WikiSectionQuery configures the second stage drill-down over the wiki pack.
type WikiSectionQuery struct {
	// Page is the wiki page title, for example "Java Edition protocol".
	Page string
	// Section is the section title inside the page.
	Section string
	// MaxLines overrides the drill-down budget, clamped to the engine ceiling.
	MaxLines int
}

// ReadWikiSection returns one cleaned wiki section under the drill-down budget.
// The result always carries the source page, the section title and the
// CC BY-SA 3.0 attribution.
func (e *Engine) ReadWikiSection(ctx context.Context, q WikiSectionQuery) (*wiki.Section, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, err := e.wikiStore()
	if err != nil {
		return nil, err
	}
	page := strings.TrimSpace(q.Page)
	if page == "" {
		return nil, fmt.Errorf("%w: wiki page is required", ErrEmptyQuery)
	}
	section, err := store.ReadSection(ctx, page, strings.TrimSpace(q.Section), e.clampLines(q.MaxLines))
	if err != nil {
		return nil, err
	}
	// Attribution is forced on the way out as well, so a section can never be
	// returned without its license and source page.
	if strings.TrimSpace(section.License) == "" {
		section.License = schema.LicenseWikiCCBYSA
	}
	if section.Authority.Tier != schema.TierSecondary {
		section.Authority.Tier = schema.TierSecondary
	}
	if strings.TrimSpace(section.Authority.License) == "" {
		section.Authority.License = schema.LicenseWikiCCBYSA
	}
	if section.Authority.PackKind == "" {
		section.Authority.PackKind = schema.PackWiki
	}
	return &section, nil
}
