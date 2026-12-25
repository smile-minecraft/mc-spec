package query

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/docs"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// APIQuery configures the first stage lookup over the docs pack.
type APIQuery struct {
	// Query is the free text search over the API symbols.
	Query string
	// Module restricts the result to one ecosystem: paper, folia, adventure,
	// minimessage or pumpkin.
	Module string
	// Deprecated restricts the result to deprecated (true) or current (false)
	// symbols. Nil keeps both.
	Deprecated *bool
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Limit caps the number of digests returned.
	Limit int
}

// APIResult is the answer of an API lookup: compact symbol digests only, never
// a documentation body.
type APIResult struct {
	Query     string                   `json:"query"`
	Module    string                   `json:"module,omitempty"`
	Version   string                   `json:"version"`
	Limit     int                      `json:"limit"`
	Count     int                      `json:"count"`
	Hits      []docs.Summary           `json:"hits"`
	Notice    string                   `json:"notice,omitempty"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// LookupAPI answers a docs lookup with Top-K symbol digests. The full
// documentation body is only ever returned by ReadSymbol.
func (e *Engine) LookupAPI(ctx context.Context, q APIQuery) (*APIResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	index, err := e.docsIndex()
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(q.Query)
	if query == "" {
		return nil, ErrEmptyQuery
	}
	limit := clampLimit(q.Limit)
	meta := index.Metadata()

	hits, err := index.LookupAPI(ctx, query, docs.LookupOptions{
		Limit:      limit,
		Module:     strings.ToLower(strings.TrimSpace(q.Module)),
		Deprecated: q.Deprecated,
	})
	if err != nil {
		if errors.Is(err, docs.ErrEmptyQuery) {
			return nil, ErrEmptyQuery
		}
		return nil, err
	}

	authority := meta.Authority()
	if !authority.Tier.Valid() {
		authority.Tier = schema.TierSecondary
	}
	if authority.PackKind == "" {
		authority.PackKind = schema.PackDocs
	}
	result := &APIResult{
		Query:     query,
		Module:    strings.ToLower(strings.TrimSpace(q.Module)),
		Version:   e.versionOf(q.Version),
		Limit:     limit,
		Count:     len(hits),
		Hits:      hits,
		Notice:    versionNotice(meta.MinecraftVersion, e.versionOf(q.Version)),
		Authority: authority,
	}
	if result.Hits == nil {
		result.Hits = []docs.Summary{}
	}
	return result, nil
}

// SymbolQuery configures the second stage drill-down over the docs pack.
type SymbolQuery struct {
	// Ref is a numeric symbol id, a signature or a simple name.
	Ref string
	// Module disambiguates a reference that matches several modules.
	Module string
	// MaxLines overrides the drill-down budget, clamped to the engine ceiling.
	MaxLines int
	// Offset starts the returned body at this line so a long document can be
	// paged through.
	Offset int
}

// ReadSymbol returns the documentation of one symbol. The body is capped by the
// drill-down budget (120 lines by default) and the result always carries the
// authority tier and the truncation state.
func (e *Engine) ReadSymbol(ctx context.Context, q SymbolQuery) (*docs.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	index, err := e.docsIndex()
	if err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(q.Ref)
	if ref == "" {
		return nil, fmt.Errorf("%w: symbol reference is required", ErrEmptyQuery)
	}
	doc, err := index.ReadSymbol(ctx, ref, docs.ReadOptions{
		Module:   strings.ToLower(strings.TrimSpace(q.Module)),
		MaxLines: e.clampLines(q.MaxLines),
		Offset:   q.Offset,
	})
	if err != nil {
		return nil, err
	}
	return &doc, nil
}
