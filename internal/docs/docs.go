// Package docs exposes the two stage query interface over a built docs
// knowledge pack.
//
// The first stage, LookupAPI, answers with compact symbol digests: signature,
// owning module, deprecation flag and the official replacement suggestion, but
// never the full documentation text. The second stage, ReadSymbol, returns the
// complete documentation of one symbol on demand, capped by the read budget of
// the pack and marked with the authority tier of the pack.
package docs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Errors returned by the query layer.
var (
	// ErrEmptyQuery is returned when a lookup query has no searchable token.
	ErrEmptyQuery = errors.New("docs: empty query")
	// ErrEmptyRef is returned when ReadSymbol is called without a reference.
	ErrEmptyRef = errors.New("docs: empty symbol reference")
	// ErrSymbolNotFound is returned when no symbol matches a reference.
	ErrSymbolNotFound = errors.New("docs: symbol not found")
	// ErrAmbiguousRef is returned when a reference matches more than one
	// symbol and no module filter disambiguates it.
	ErrAmbiguousRef = errors.New("docs: ambiguous symbol reference")
)

// symbolColumns lists the api_symbols columns read by this package.
const symbolColumns = `id, core, core_version, kind, package, owner, name, signature,
	return_type, parameters_json, doc_summary, doc_body, deprecated, deprecated_since,
	replacement, minecraft_version, source, authority_tier, source_url, license`

// Index is a read-only handle on one docs knowledge pack.
type Index struct {
	handle *db.DB
	meta   schema.PackMetadata
}

// Open opens an existing docs pack read-only.
func Open(path string) (*Index, error) {
	handle, err := db.OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	meta, err := handle.PackMetadata(context.Background())
	if err != nil && !errors.Is(err, db.ErrNoPackMetadata) {
		handle.Close()
		return nil, err
	}
	return &Index{handle: handle, meta: meta}, nil
}

// Close releases the underlying database.
func (i *Index) Close() error {
	if i == nil || i.handle == nil {
		return nil
	}
	return i.handle.Close()
}

// Metadata returns the pack identity row.
func (i *Index) Metadata() schema.PackMetadata { return i.meta }

// Authority returns the pack level authority metadata. Docs packs are always
// secondary, so a caller can never mistake them for generated game data.
func (i *Index) Authority() schema.AuthorityMetadata { return i.meta.Authority() }

// Parameter is one declared parameter of a method or function.
type Parameter struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Summary is the compact symbol digest returned by LookupAPI. It deliberately
// carries no documentation body: reading the body is the job of ReadSymbol.
type Summary struct {
	ID              int64   `json:"id"`
	Module          string  `json:"module"`
	CoreVersion     string  `json:"core_version,omitempty"`
	Kind            string  `json:"kind"`
	Package         string  `json:"package,omitempty"`
	Owner           string  `json:"owner,omitempty"`
	Name            string  `json:"name"`
	Signature       string  `json:"signature"`
	ReturnType      string  `json:"return_type,omitempty"`
	Digest          string  `json:"summary,omitempty"`
	Deprecated      bool    `json:"deprecated"`
	DeprecatedSince string  `json:"deprecated_since,omitempty"`
	Replacement     string  `json:"replacement,omitempty"`
	AuthorityTier   string  `json:"authority_tier"`
	SourceURL       string  `json:"source_url,omitempty"`
	Score           float64 `json:"score,omitempty"`
}

// LookupOptions tunes one LookupAPI call.
type LookupOptions struct {
	// Limit caps the number of digests returned. Zero uses the default limit.
	Limit int
	// Module restricts the result to one ecosystem ("paper", "folia",
	// "adventure", "minimessage", "pumpkin").
	Module string
	// Deprecated restricts the result to deprecated (true) or current (false)
	// symbols. Nil keeps both.
	Deprecated *bool
}

// LookupAPI returns the top K compact symbol digests matching query, ranked by
// BM25. The digests never contain the full documentation body.
func (i *Index) LookupAPI(ctx context.Context, query string, opts LookupOptions) ([]Summary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		return nil, ErrEmptyQuery
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = db.DefaultSearchLimit
	}
	fetch := limit
	if opts.Module != "" || opts.Deprecated != nil {
		fetch = limit * 5
		if fetch < 25 {
			fetch = 25
		}
	}
	hits, err := i.handle.SearchAPISymbols(ctx, query, fetch)
	if err != nil {
		if errors.Is(err, db.ErrEmptyQuery) {
			return nil, ErrEmptyQuery
		}
		return nil, err
	}
	out := make([]Summary, 0, limit)
	for _, hit := range hits {
		if opts.Module != "" && !strings.EqualFold(hit.Item.Core, opts.Module) {
			continue
		}
		if opts.Deprecated != nil && hit.Item.Deprecated != *opts.Deprecated {
			continue
		}
		out = append(out, summaryOf(hit.Item, hit.Score))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// ReadOptions controls how much of a symbol ReadSymbol returns.
type ReadOptions struct {
	// Module narrows the lookup when the reference is ambiguous.
	Module string
	// MaxLines overrides the drill-down budget of the pack. Zero uses the
	// pack value, which defaults to schema.DefaultMaxReadLines.
	MaxLines int
	// Offset starts the returned body at this line so a caller can page
	// through documentation that is longer than the budget.
	Offset int
}

// Document is the full documentation of one symbol returned by ReadSymbol.
type Document struct {
	Summary
	Body             string                   `json:"body"`
	Parameters       []Parameter              `json:"parameters,omitempty"`
	Lines            int                      `json:"lines"`
	TotalLines       int                      `json:"total_lines"`
	Truncated        bool                     `json:"truncated"`
	MaxReadLines     int                      `json:"max_read_lines"`
	NextOffset       int                      `json:"next_offset,omitempty"`
	Notice           string                   `json:"notice,omitempty"`
	MinecraftVersion string                   `json:"minecraft_version,omitempty"`
	License          string                   `json:"license,omitempty"`
	Authority        schema.AuthorityMetadata `json:"authority"`
}

// ReadSymbol returns the full documentation of one symbol. The reference may be
// a numeric symbol id, a signature or a simple name. The returned body is capped
// by the read budget of the pack, and both the truncation state and the
// authority tier are reported so a caller never mistakes vendor documentation
// for authoritative game data.
func (i *Index) ReadSymbol(ctx context.Context, ref string, opts ReadOptions) (Document, error) {
	if err := ctx.Err(); err != nil {
		return Document{}, err
	}
	symbol, err := i.resolve(ctx, ref, opts.Module)
	if err != nil {
		return Document{}, err
	}

	budget := opts.MaxLines
	if budget <= 0 {
		budget = i.meta.MaxReadLines
	}
	if budget <= 0 {
		budget = schema.DefaultMaxReadLines
	}

	lines := splitLines(symbol.DocBody)
	total := len(lines)
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + budget
	if end > total {
		end = total
	}

	doc := Document{
		Summary:          summaryOf(symbol, 0),
		Body:             strings.Join(lines[offset:end], "\n"),
		Parameters:       decodeParameters(symbol.ParametersJSON),
		Lines:            end - offset,
		TotalLines:       total,
		Truncated:        end < total,
		MaxReadLines:     budget,
		MinecraftVersion: symbol.MinecraftVersion,
		License:          symbol.License,
		Authority:        symbol.Authority(),
	}
	if doc.Truncated {
		doc.NextOffset = end
	}
	doc.Notice = readNotice(doc, offset, end)
	return doc, nil
}

// readNotice renders the authority and truncation warning attached to a
// drill-down result.
func readNotice(doc Document, offset, end int) string {
	parts := make([]string, 0, 2)
	if doc.Authority.Tier != "" {
		parts = append(parts, "authority: "+doc.Authority.Tier.Label())
	}
	if doc.Truncated {
		parts = append(parts, fmt.Sprintf(
			"truncated: showing lines %d-%d of %d, call ReadSymbol with offset=%d to continue",
			offset+1, end, doc.TotalLines, doc.NextOffset))
	}
	return strings.Join(parts, "; ")
}

// resolve turns a caller reference into exactly one stored symbol.
func (i *Index) resolve(ctx context.Context, ref, module string) (schema.APISymbol, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return schema.APISymbol{}, ErrEmptyRef
	}
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		symbol, err := i.symbolByID(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return schema.APISymbol{}, fmt.Errorf("%w: id %d", ErrSymbolNotFound, id)
		}
		if err != nil {
			return schema.APISymbol{}, err
		}
		return symbol, nil
	}

	candidates, err := i.candidates(ctx, ref, module)
	if err != nil {
		return schema.APISymbol{}, err
	}
	if len(candidates) == 0 {
		return schema.APISymbol{}, fmt.Errorf("%w: %s", ErrSymbolNotFound, ref)
	}
	exact := make([]schema.APISymbol, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Signature == ref {
			exact = append(exact, candidate)
		}
	}
	if len(exact) > 0 {
		candidates = exact
	}
	switch len(candidates) {
	case 1:
		return candidates[0], nil
	default:
		return schema.APISymbol{}, fmt.Errorf("%w: %s matches %d symbols (e.g. %s)",
			ErrAmbiguousRef, ref, len(candidates), describeCandidates(candidates))
	}
}

// describeCandidates renders a short hint listing ambiguous matches.
func describeCandidates(candidates []schema.APISymbol) string {
	limit := len(candidates)
	if limit > 3 {
		limit = 3
	}
	parts := make([]string, 0, limit)
	for _, candidate := range candidates[:limit] {
		parts = append(parts, fmt.Sprintf("id=%d %s/%s %s", candidate.ID, candidate.Core, candidate.Owner, candidate.Signature))
	}
	return strings.Join(parts, ", ")
}

// symbolByID reads one symbol by its numeric id.
func (i *Index) symbolByID(ctx context.Context, id int64) (schema.APISymbol, error) {
	row := i.handle.SQL().QueryRowContext(ctx,
		"SELECT "+symbolColumns+" FROM api_symbols WHERE id = ?", id)
	return scanSymbol(row)
}

// candidates returns every symbol whose signature or simple name matches ref.
func (i *Index) candidates(ctx context.Context, ref, module string) ([]schema.APISymbol, error) {
	stmt := "SELECT " + symbolColumns + " FROM api_symbols WHERE (signature = ? OR name = ?)"
	args := []any{ref, ref}
	if module != "" {
		stmt += " AND core = ?"
		args = append(args, module)
	}
	stmt += " ORDER BY id"
	rows, err := i.handle.SQL().QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("docs: query symbols: %w", err)
	}
	defer rows.Close()

	out := make([]schema.APISymbol, 0, 4)
	for rows.Next() {
		symbol, err := scanSymbol(rows)
		if err != nil {
			return nil, fmt.Errorf("docs: scan symbol: %w", err)
		}
		out = append(out, symbol)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("docs: read symbols: %w", err)
	}
	return out, nil
}

// rowScanner is the subset of *sql.Row and *sql.Rows used by scanSymbol.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanSymbol reads one api_symbols row.
func scanSymbol(row rowScanner) (schema.APISymbol, error) {
	var (
		symbol     schema.APISymbol
		tier       string
		deprecated int
	)
	err := row.Scan(
		&symbol.ID, &symbol.Core, &symbol.CoreVersion, &symbol.Kind, &symbol.Package,
		&symbol.Owner, &symbol.Name, &symbol.Signature, &symbol.ReturnType,
		&symbol.ParametersJSON, &symbol.DocSummary, &symbol.DocBody, &deprecated,
		&symbol.DeprecatedSince, &symbol.Replacement, &symbol.MinecraftVersion,
		&symbol.Source, &tier, &symbol.SourceURL, &symbol.License,
	)
	if err != nil {
		return schema.APISymbol{}, err
	}
	symbol.AuthorityTier = schema.AuthorityTier(tier)
	symbol.Deprecated = deprecated != 0
	return symbol, nil
}

// summaryOf projects a stored symbol onto the compact lookup digest.
func summaryOf(symbol schema.APISymbol, score float64) Summary {
	return Summary{
		ID:              symbol.ID,
		Module:          symbol.Core,
		CoreVersion:     symbol.CoreVersion,
		Kind:            symbol.Kind,
		Package:         symbol.Package,
		Owner:           symbol.Owner,
		Name:            symbol.Name,
		Signature:       symbol.Signature,
		ReturnType:      symbol.ReturnType,
		Digest:          symbol.DocSummary,
		Deprecated:      symbol.Deprecated,
		DeprecatedSince: symbol.DeprecatedSince,
		Replacement:     symbol.Replacement,
		AuthorityTier:   string(symbol.AuthorityTier),
		SourceURL:       symbol.SourceURL,
		Score:           score,
	}
}

// decodeParameters reads the JSON parameter list stored with a symbol.
func decodeParameters(raw string) []Parameter {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var params []Parameter
	if err := json.Unmarshal([]byte(raw), &params); err != nil {
		return nil
	}
	if len(params) == 0 {
		return nil
	}
	return params
}

// splitLines splits a documentation body into lines.
func splitLines(body string) []string {
	if body == "" {
		return nil
	}
	return strings.Split(body, "\n")
}
