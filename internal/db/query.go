package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Search limits.
const (
	// DefaultSearchLimit is used when a caller passes a non-positive limit.
	DefaultSearchLimit = 10
	// MaxSearchLimit caps the number of rows a single search may return.
	MaxSearchLimit = 200
)

// Hit is one BM25 ranked search result. Score is the negated FTS5 bm25 value,
// so a higher score is a better match. Authority always describes the row that
// was returned, never the pack that was queried.
type Hit[T any] struct {
	Item      T                        `json:"item"`
	Score     float64                  `json:"score"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// EscapeFTS5Query turns free-form user input into a safe FTS5 MATCH
// expression. Every whitespace separated token becomes a quoted phrase, so FTS5
// operators (NEAR, AND, OR, NOT, ^, :, -) can never be injected by the caller.
// A trailing '*' is preserved as a prefix query. Tokens without any letter or
// digit are dropped because they cannot match anything.
func EscapeFTS5Query(query string) string {
	fields := strings.Fields(query)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		prefix := false
		for strings.HasSuffix(field, "*") {
			field = strings.TrimSuffix(field, "*")
			prefix = true
		}
		field = strings.Trim(field, "\"")
		if !hasSearchableRune(field) {
			continue
		}
		quoted := "\"" + strings.ReplaceAll(field, "\"", "\"\"") + "\""
		if prefix {
			quoted += "*"
		}
		parts = append(parts, quoted)
	}
	return strings.Join(parts, " ")
}

// hasSearchableRune reports whether s contains at least one letter or digit.
func hasSearchableRune(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// clampLimit normalises a caller supplied limit.
func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultSearchLimit
	case limit > MaxSearchLimit:
		return MaxSearchLimit
	default:
		return limit
	}
}

// searchFTS runs a BM25 ranked FTS5 query against one base table.
//
// scan must read exactly the columns named in selectCols, in order, followed by
// the trailing score column, and return the record together with its authority
// metadata.
func searchFTS[T any](
	ctx context.Context,
	d *DB,
	ftsTable, baseTable, selectCols, query string,
	limit int,
	scan func(rows *sql.Rows) (T, schema.AuthorityMetadata, float64, error),
) ([]Hit[T], error) {
	match := EscapeFTS5Query(query)
	if match == "" {
		return nil, ErrEmptyQuery
	}
	stmt := fmt.Sprintf(
		"SELECT %s, -bm25(%[2]s) AS score FROM %[2]s JOIN %[3]s b ON b.id = %[2]s.rowid "+
			"WHERE %[2]s MATCH ? ORDER BY score DESC, b.id ASC LIMIT ?",
		selectCols, ftsTable, baseTable,
	)
	rows, err := d.sql.QueryContext(ctx, stmt, match, clampLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("db: search %s: %w", baseTable, err)
	}
	defer rows.Close()

	hits := make([]Hit[T], 0, 8)
	for rows.Next() {
		item, authority, score, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("db: scan %s: %w", baseTable, err)
		}
		hits = append(hits, Hit[T]{Item: item, Score: score, Authority: authority})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: search %s: %w", baseTable, err)
	}
	return hits, nil
}

const packetColumns = `b.id, b.packet_id, b.name, b.canonical_name, b.namespace, b.direction,
	b.state, b.protocol_version, b.minecraft_version, b.field_count, b.fields_json, b.summary,
	b.source, b.authority_tier, b.source_url, b.license`

// scanPacket reads one packets row followed by the score column.
func scanPacket(rows *sql.Rows) (schema.Packet, schema.AuthorityMetadata, float64, error) {
	var (
		p     schema.Packet
		tier  string
		score float64
	)
	err := rows.Scan(&p.ID, &p.PacketID, &p.Name, &p.CanonicalName, &p.Namespace, &p.Direction,
		&p.State, &p.ProtocolVersion, &p.MinecraftVersion, &p.FieldCount, &p.FieldsJSON, &p.Summary,
		&p.Source, &tier, &p.SourceURL, &p.License, &score)
	if err != nil {
		return schema.Packet{}, schema.AuthorityMetadata{}, 0, err
	}
	p.AuthorityTier = schema.AuthorityTier(tier)
	return p, p.Authority(), score, nil
}

// SearchPackets runs a BM25 full text search over the packet index.
func (d *DB) SearchPackets(ctx context.Context, query string, limit int) ([]Hit[schema.Packet], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TablePackets), schema.TablePackets,
		packetColumns, query, limit, scanPacket)
}

const registryColumns = `b.id, b.registry, b.key, b.namespace, b.path, b.numeric_id, b.protocol_id,
	b.default_properties_json, b.block_states_json, b.tags_json, b.summary, b.minecraft_version,
	b.source, b.authority_tier, b.source_url, b.license`

// scanRegistryEntry reads one registries row followed by the score column.
func scanRegistryEntry(rows *sql.Rows) (schema.RegistryEntry, schema.AuthorityMetadata, float64, error) {
	var (
		r     schema.RegistryEntry
		tier  string
		score float64
	)
	err := rows.Scan(&r.ID, &r.Registry, &r.Key, &r.Namespace, &r.Path, &r.NumericID, &r.ProtocolID,
		&r.DefaultPropertiesJSON, &r.BlockStatesJSON, &r.TagsJSON, &r.Summary, &r.MinecraftVersion,
		&r.Source, &tier, &r.SourceURL, &r.License, &score)
	if err != nil {
		return schema.RegistryEntry{}, schema.AuthorityMetadata{}, 0, err
	}
	r.AuthorityTier = schema.AuthorityTier(tier)
	return r, r.Authority(), score, nil
}

// SearchRegistries runs a BM25 full text search over the registry index.
func (d *DB) SearchRegistries(ctx context.Context, query string, limit int) ([]Hit[schema.RegistryEntry], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TableRegistries), schema.TableRegistries,
		registryColumns, query, limit, scanRegistryEntry)
}

const apiSymbolColumns = `b.id, b.core, b.core_version, b.kind, b.package, b.owner, b.name,
	b.signature, b.return_type, b.parameters_json, b.doc_summary, b.doc_body, b.deprecated,
	b.deprecated_since, b.replacement, b.minecraft_version, b.source, b.authority_tier,
	b.source_url, b.license`

// scanAPISymbol reads one api_symbols row followed by the score column.
func scanAPISymbol(rows *sql.Rows) (schema.APISymbol, schema.AuthorityMetadata, float64, error) {
	var (
		s          schema.APISymbol
		tier       string
		deprecated int
		score      float64
	)
	err := rows.Scan(&s.ID, &s.Core, &s.CoreVersion, &s.Kind, &s.Package, &s.Owner, &s.Name,
		&s.Signature, &s.ReturnType, &s.ParametersJSON, &s.DocSummary, &s.DocBody, &deprecated,
		&s.DeprecatedSince, &s.Replacement, &s.MinecraftVersion, &s.Source, &tier,
		&s.SourceURL, &s.License, &score)
	if err != nil {
		return schema.APISymbol{}, schema.AuthorityMetadata{}, 0, err
	}
	s.AuthorityTier = schema.AuthorityTier(tier)
	s.Deprecated = deprecated != 0
	return s, s.Authority(), score, nil
}

// SearchAPISymbols runs a BM25 full text search over the API symbol index.
func (d *DB) SearchAPISymbols(ctx context.Context, query string, limit int) ([]Hit[schema.APISymbol], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TableAPISymbols), schema.TableAPISymbols,
		apiSymbolColumns, query, limit, scanAPISymbol)
}

const wikiSectionColumns = `b.id, b.page, b.section, b.anchor, b.ordinal, b.depth, b.content,
	b.line_count, b.summary, b.source_url, b.license, b.minecraft_version, b.source, b.authority_tier`

// scanWikiSection reads one wiki_sections row followed by the score column.
func scanWikiSection(rows *sql.Rows) (schema.WikiSection, schema.AuthorityMetadata, float64, error) {
	var (
		w     schema.WikiSection
		tier  string
		score float64
	)
	err := rows.Scan(&w.ID, &w.Page, &w.Section, &w.Anchor, &w.Ordinal, &w.Depth, &w.Content,
		&w.LineCount, &w.Summary, &w.SourceURL, &w.License, &w.MinecraftVersion, &w.Source, &tier, &score)
	if err != nil {
		return schema.WikiSection{}, schema.AuthorityMetadata{}, 0, err
	}
	w.AuthorityTier = schema.AuthorityTier(tier)
	return w, w.Authority(), score, nil
}

// SearchWikiSections runs a BM25 full text search over the cleaned wiki index.
func (d *DB) SearchWikiSections(ctx context.Context, query string, limit int) ([]Hit[schema.WikiSection], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TableWikiSections), schema.TableWikiSections,
		wikiSectionColumns, query, limit, scanWikiSection)
}

const constraintColumns = `b.id, b.constraint_key, b.category, b.title, b.body, b.core, b.applies_to,
	b.since_version, b.until_version, b.severity, b.reference_url, b.minecraft_version, b.source,
	b.authority_tier`

// scanConstraint reads one constraints row followed by the score column.
func scanConstraint(rows *sql.Rows) (schema.ConstraintRule, schema.AuthorityMetadata, float64, error) {
	var (
		c     schema.ConstraintRule
		tier  string
		score float64
	)
	err := rows.Scan(&c.ID, &c.ConstraintKey, &c.Category, &c.Title, &c.Body, &c.Core, &c.AppliesTo,
		&c.SinceVersion, &c.UntilVersion, &c.Severity, &c.ReferenceURL, &c.MinecraftVersion, &c.Source,
		&tier, &score)
	if err != nil {
		return schema.ConstraintRule{}, schema.AuthorityMetadata{}, 0, err
	}
	c.AuthorityTier = schema.AuthorityTier(tier)
	return c, c.Authority(), score, nil
}

// SearchConstraints runs a BM25 full text search over the constraint rule index.
func (d *DB) SearchConstraints(ctx context.Context, query string, limit int) ([]Hit[schema.ConstraintRule], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TableConstraints), schema.TableConstraints,
		constraintColumns, query, limit, scanConstraint)
}

const vanillaSourceColumns = `b.id, b.class_name, b.package, b.member, b.member_kind, b.signature,
	b.descriptor, b.body, b.body_lines, b.obfuscated_name, b.source_file, b.line_start, b.line_end,
	b.minecraft_version, b.source, b.authority_tier, b.local_only`

// scanVanillaSource reads one vanilla_src row followed by the score column.
func scanVanillaSource(rows *sql.Rows) (schema.VanillaSource, schema.AuthorityMetadata, float64, error) {
	var (
		v         schema.VanillaSource
		tier      string
		localOnly int
		score     float64
	)
	err := rows.Scan(&v.ID, &v.ClassName, &v.Package, &v.Member, &v.MemberKind, &v.Signature,
		&v.Descriptor, &v.Body, &v.BodyLines, &v.ObfuscatedName, &v.SourceFile, &v.LineStart,
		&v.LineEnd, &v.MinecraftVersion, &v.Source, &tier, &localOnly, &score)
	if err != nil {
		return schema.VanillaSource{}, schema.AuthorityMetadata{}, 0, err
	}
	v.AuthorityTier = schema.AuthorityTier(tier)
	v.LocalOnly = localOnly != 0
	return v, v.Authority(), score, nil
}

// SearchVanillaSource runs a BM25 full text search over the strictly local
// decompiled vanilla index. Every hit is reported as local-only.
func (d *DB) SearchVanillaSource(ctx context.Context, query string, limit int) ([]Hit[schema.VanillaSource], error) {
	return searchFTS(ctx, d, schema.FTSTable(schema.TableVanillaSource), schema.TableVanillaSource,
		vanillaSourceColumns, query, limit, scanVanillaSource)
}

// PacketByID returns every packet of a version that carries the numeric id in
// the given direction. The state is part of the result, not the filter, because
// the same id is reused across states.
func (d *DB) PacketByID(ctx context.Context, minecraftVersion, direction string, packetID int) ([]schema.Packet, error) {
	const stmt = "SELECT " + packetColumns + ", 0.0 FROM packets b WHERE b.minecraft_version = ? AND b.direction = ? AND b.packet_id = ? ORDER BY b.state, b.id"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, direction, packetID)
	if err != nil {
		return nil, fmt.Errorf("db: packet by id: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanPacket)
}

// PacketByName returns the packets whose name or canonical name matches,
// case-insensitively.
func (d *DB) PacketByName(ctx context.Context, minecraftVersion, name string) ([]schema.Packet, error) {
	const stmt = "SELECT " + packetColumns + ", 0.0 FROM packets b WHERE b.minecraft_version = ? AND (b.name = ? COLLATE NOCASE OR b.canonical_name = ? COLLATE NOCASE) ORDER BY b.id"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, name, name)
	if err != nil {
		return nil, fmt.Errorf("db: packet by name: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanPacket)
}

// RegistryByKey returns the single registry entry for registry/key.
func (d *DB) RegistryByKey(ctx context.Context, minecraftVersion, registry, key string) (schema.RegistryEntry, error) {
	const stmt = "SELECT " + registryColumns + ", 0.0 FROM registries b WHERE b.minecraft_version = ? AND b.registry = ? AND b.key = ?"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, registry, key)
	if err != nil {
		return schema.RegistryEntry{}, fmt.Errorf("db: registry by key: %w", err)
	}
	defer rows.Close()
	items, err := collect(rows, scanRegistryEntry)
	if err != nil {
		return schema.RegistryEntry{}, err
	}
	if len(items) == 0 {
		return schema.RegistryEntry{}, fmt.Errorf("%w: registry %s key %s", ErrNotFound, registry, key)
	}
	return items[0], nil
}

// RegistryByNumericID returns every entry of a registry that carries the
// numeric id.
func (d *DB) RegistryByNumericID(ctx context.Context, minecraftVersion, registry string, numericID int) ([]schema.RegistryEntry, error) {
	const stmt = "SELECT " + registryColumns + ", 0.0 FROM registries b WHERE b.minecraft_version = ? AND b.registry = ? AND b.numeric_id = ? ORDER BY b.key"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, registry, numericID)
	if err != nil {
		return nil, fmt.Errorf("db: registry by numeric id: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanRegistryEntry)
}

// APISymbolsBySignature returns the symbols whose signature matches exactly.
func (d *DB) APISymbolsBySignature(ctx context.Context, minecraftVersion, core, signature string) ([]schema.APISymbol, error) {
	const stmt = "SELECT " + apiSymbolColumns + ", 0.0 FROM api_symbols b WHERE b.minecraft_version = ? AND b.core = ? AND b.signature = ? ORDER BY b.id"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, core, signature)
	if err != nil {
		return nil, fmt.Errorf("db: api symbols by signature: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanAPISymbol)
}

// APISymbolsByName returns the symbols whose simple name matches, which is how
// a drill-down from a search hit resolves its target.
func (d *DB) APISymbolsByName(ctx context.Context, minecraftVersion, core, name string) ([]schema.APISymbol, error) {
	const stmt = "SELECT " + apiSymbolColumns + ", 0.0 FROM api_symbols b WHERE b.minecraft_version = ? AND b.core = ? AND b.name = ? ORDER BY b.owner, b.signature"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, core, name)
	if err != nil {
		return nil, fmt.Errorf("db: api symbols by name: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanAPISymbol)
}

// WikiSection returns one Page > Section chunk.
func (d *DB) WikiSection(ctx context.Context, minecraftVersion, page, section string) (schema.WikiSection, error) {
	const stmt = "SELECT " + wikiSectionColumns + ", 0.0 FROM wiki_sections b WHERE b.minecraft_version = ? AND b.page = ? AND b.section = ?"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, page, section)
	if err != nil {
		return schema.WikiSection{}, fmt.Errorf("db: wiki section: %w", err)
	}
	defer rows.Close()
	items, err := collect(rows, scanWikiSection)
	if err != nil {
		return schema.WikiSection{}, err
	}
	if len(items) == 0 {
		return schema.WikiSection{}, fmt.Errorf("%w: wiki %s > %s", ErrNotFound, page, section)
	}
	return items[0], nil
}

// WikiPage returns every section of a page in document order.
func (d *DB) WikiPage(ctx context.Context, minecraftVersion, page string) ([]schema.WikiSection, error) {
	const stmt = "SELECT " + wikiSectionColumns + ", 0.0 FROM wiki_sections b WHERE b.minecraft_version = ? AND b.page = ? ORDER BY b.ordinal, b.id"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, page)
	if err != nil {
		return nil, fmt.Errorf("db: wiki page: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanWikiSection)
}

// ConstraintsByCategory returns the constraint rules of a category. An empty
// category returns every rule of the version.
func (d *DB) ConstraintsByCategory(ctx context.Context, minecraftVersion, category string) ([]schema.ConstraintRule, error) {
	const stmt = "SELECT " + constraintColumns + ", 0.0 FROM constraints b WHERE b.minecraft_version = ? AND (? = '' OR b.category = ?) ORDER BY b.constraint_key"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, category, category)
	if err != nil {
		return nil, fmt.Errorf("db: constraints by category: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanConstraint)
}

// ConstraintsByCore returns the constraint rules that apply to a server core.
// Rules that apply to every core are included.
func (d *DB) ConstraintsByCore(ctx context.Context, minecraftVersion, core string) ([]schema.ConstraintRule, error) {
	const stmt = "SELECT " + constraintColumns + ", 0.0 FROM constraints b WHERE b.minecraft_version = ? AND (b.core = ? OR b.core = '' OR b.core = 'any') ORDER BY b.constraint_key"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, core)
	if err != nil {
		return nil, fmt.Errorf("db: constraints by core: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanConstraint)
}

// VanillaClass returns every indexed member of one decompiled class.
func (d *DB) VanillaClass(ctx context.Context, minecraftVersion, className string) ([]schema.VanillaSource, error) {
	const stmt = "SELECT " + vanillaSourceColumns + ", 0.0 FROM vanilla_src b WHERE b.minecraft_version = ? AND b.class_name = ? ORDER BY b.line_start, b.id"
	rows, err := d.sql.QueryContext(ctx, stmt, minecraftVersion, className)
	if err != nil {
		return nil, fmt.Errorf("db: vanilla class: %w", err)
	}
	defer rows.Close()
	return collect(rows, scanVanillaSource)
}

// collect drains rows into records using the shared scanners.
func collect[T any](rows *sql.Rows, scan func(*sql.Rows) (T, schema.AuthorityMetadata, float64, error)) ([]T, error) {
	items := make([]T, 0, 4)
	for rows.Next() {
		item, _, _, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

// IsNotFound reports whether err is the package not-found sentinel.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
