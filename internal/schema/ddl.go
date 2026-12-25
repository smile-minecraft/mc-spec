package schema

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// SchemaVersion is bumped whenever the DDL changes in a way that invalidates
// previously built knowledge packs.
const SchemaVersion = 1

// FTSSuffix is appended to a base table name to build its FTS5 table name.
const FTSSuffix = "_fts"

// ftsTokenizer is the tokenizer shared by every FTS5 table. unicode61 with
// diacritic folding handles identifiers and prose alike and is deterministic,
// which keeps BM25 scores stable across platforms.
const ftsTokenizer = "unicode61 remove_diacritics 2"

// Table names of the knowledge store.
const (
	TablePackMeta      = "pack_meta"
	TablePackets       = "packets"
	TableRegistries    = "registries"
	TableAPISymbols    = "api_symbols"
	TableWikiSections  = "wiki_sections"
	TableConstraints   = "constraints"
	TableVanillaSource = "vanilla_src"
)

// RequiredTables lists every table that must exist for a database to be
// usable as a knowledge pack.
func RequiredTables() []string {
	return []string{
		TablePackMeta,
		TablePackets,
		TableRegistries,
		TableAPISymbols,
		TableWikiSections,
		TableConstraints,
		TableVanillaSource,
	}
}

// FTSTable returns the name of the FTS5 companion table of a base table.
func FTSTable(table string) string { return table + FTSSuffix }

// ftsSpec binds a base table to the columns indexed for full text search.
type ftsSpec struct {
	table   string
	columns []string
}

// ftsSpecs drives both the FTS5 virtual tables and their synchronisation
// triggers, so the two can never drift apart.
var ftsSpecs = []ftsSpec{
	{TablePackets, []string{"name", "canonical_name", "summary", "fields_json"}},
	{TableRegistries, []string{"registry", "key", "summary", "tags_json", "default_properties_json"}},
	{TableAPISymbols, []string{"owner", "name", "signature", "doc_summary", "doc_body"}},
	{TableWikiSections, []string{"page", "section", "summary", "content"}},
	{TableConstraints, []string{"constraint_key", "title", "body", "category"}},
	{TableVanillaSource, []string{"class_name", "member", "signature", "body"}},
}

// baseTableDDL creates the row tables. Every row table carries source,
// authority_tier and the version it was generated for, so a query never has to
// join pack_meta to know how much a hit can be trusted.
var baseTableDDL = []string{
	`CREATE TABLE IF NOT EXISTS pack_meta (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    schema_version    INTEGER NOT NULL,
    pack_kind         TEXT    NOT NULL CHECK (pack_kind IN ('core', 'wiki', 'docs', 'vanilla-src')),
    authority_tier    TEXT    NOT NULL CHECK (authority_tier IN ('primary', 'secondary', 'arbiter')),
    minecraft_version TEXT    NOT NULL,
    pack_version      TEXT    NOT NULL,
    source            TEXT    NOT NULL,
    source_url        TEXT    NOT NULL DEFAULT '',
    license           TEXT    NOT NULL DEFAULT '',
    license_url       TEXT    NOT NULL DEFAULT '',
    generated_at      TEXT    NOT NULL,
    generator         TEXT    NOT NULL DEFAULT '',
    local_only        INTEGER NOT NULL DEFAULT 0 CHECK (local_only IN (0, 1)),
    max_read_lines    INTEGER NOT NULL DEFAULT 120 CHECK (max_read_lines > 0),
    checksum          TEXT    NOT NULL DEFAULT ''
)`,

	`CREATE TABLE IF NOT EXISTS packets (
    id                INTEGER PRIMARY KEY,
    packet_id         INTEGER NOT NULL,
    name              TEXT    NOT NULL,
    canonical_name    TEXT    NOT NULL DEFAULT '',
    namespace         TEXT    NOT NULL DEFAULT 'minecraft',
    direction         TEXT    NOT NULL CHECK (direction IN ('c2s', 's2c')),
    state             TEXT    NOT NULL DEFAULT 'play',
    protocol_version  INTEGER NOT NULL DEFAULT 0,
    minecraft_version TEXT    NOT NULL,
    field_count       INTEGER NOT NULL DEFAULT 0,
    fields_json       TEXT    NOT NULL DEFAULT '[]',
    summary           TEXT    NOT NULL DEFAULT '',
    source            TEXT    NOT NULL DEFAULT 'core',
    authority_tier    TEXT    NOT NULL DEFAULT 'primary',
    source_url        TEXT    NOT NULL DEFAULT '',
    license           TEXT    NOT NULL DEFAULT '',
    UNIQUE (minecraft_version, state, direction, packet_id)
)`,

	`CREATE TABLE IF NOT EXISTS registries (
    id                      INTEGER PRIMARY KEY,
    registry                TEXT    NOT NULL,
    key                     TEXT    NOT NULL,
    namespace               TEXT    NOT NULL DEFAULT 'minecraft',
    path                    TEXT    NOT NULL DEFAULT '',
    numeric_id              INTEGER NOT NULL DEFAULT -1,
    protocol_id             INTEGER NOT NULL DEFAULT -1,
    default_properties_json TEXT    NOT NULL DEFAULT '{}',
    block_states_json       TEXT    NOT NULL DEFAULT '[]',
    tags_json               TEXT    NOT NULL DEFAULT '[]',
    summary                 TEXT    NOT NULL DEFAULT '',
    minecraft_version       TEXT    NOT NULL,
    source                  TEXT    NOT NULL DEFAULT 'core',
    authority_tier          TEXT    NOT NULL DEFAULT 'primary',
    source_url              TEXT    NOT NULL DEFAULT '',
    license                 TEXT    NOT NULL DEFAULT '',
    UNIQUE (minecraft_version, registry, key)
)`,

	`CREATE TABLE IF NOT EXISTS api_symbols (
    id                INTEGER PRIMARY KEY,
    core              TEXT    NOT NULL,
    core_version      TEXT    NOT NULL DEFAULT '',
    kind              TEXT    NOT NULL,
    package           TEXT    NOT NULL DEFAULT '',
    owner             TEXT    NOT NULL DEFAULT '',
    name              TEXT    NOT NULL,
    signature         TEXT    NOT NULL,
    return_type       TEXT    NOT NULL DEFAULT '',
    parameters_json   TEXT    NOT NULL DEFAULT '[]',
    doc_summary       TEXT    NOT NULL DEFAULT '',
    doc_body          TEXT    NOT NULL DEFAULT '',
    deprecated        INTEGER NOT NULL DEFAULT 0 CHECK (deprecated IN (0, 1)),
    deprecated_since  TEXT    NOT NULL DEFAULT '',
    replacement       TEXT    NOT NULL DEFAULT '',
    minecraft_version TEXT    NOT NULL,
    source            TEXT    NOT NULL DEFAULT 'docs',
    authority_tier    TEXT    NOT NULL DEFAULT 'secondary',
    source_url        TEXT    NOT NULL DEFAULT '',
    license           TEXT    NOT NULL DEFAULT '',
    UNIQUE (minecraft_version, core, owner, name, signature)
)`,

	`CREATE TABLE IF NOT EXISTS wiki_sections (
    id                INTEGER PRIMARY KEY,
    page              TEXT    NOT NULL,
    section           TEXT    NOT NULL DEFAULT '',
    anchor            TEXT    NOT NULL DEFAULT '',
    ordinal           INTEGER NOT NULL DEFAULT 0,
    depth             INTEGER NOT NULL DEFAULT 0,
    content           TEXT    NOT NULL DEFAULT '',
    line_count        INTEGER NOT NULL DEFAULT 0,
    summary           TEXT    NOT NULL DEFAULT '',
    source_url        TEXT    NOT NULL DEFAULT '',
    license           TEXT    NOT NULL DEFAULT 'CC BY-SA 3.0',
    minecraft_version TEXT    NOT NULL,
    source            TEXT    NOT NULL DEFAULT 'wiki',
    authority_tier    TEXT    NOT NULL DEFAULT 'secondary',
    UNIQUE (minecraft_version, page, section)
)`,

	`CREATE TABLE IF NOT EXISTS constraints (
    id                INTEGER PRIMARY KEY,
    constraint_key    TEXT    NOT NULL,
    category          TEXT    NOT NULL,
    title             TEXT    NOT NULL,
    body              TEXT    NOT NULL DEFAULT '',
    core              TEXT    NOT NULL DEFAULT '',
    applies_to        TEXT    NOT NULL DEFAULT '',
    since_version     TEXT    NOT NULL DEFAULT '',
    until_version     TEXT    NOT NULL DEFAULT '',
    severity          TEXT    NOT NULL DEFAULT 'warning',
    reference_url     TEXT    NOT NULL DEFAULT '',
    minecraft_version TEXT    NOT NULL,
    source            TEXT    NOT NULL DEFAULT 'core',
    authority_tier    TEXT    NOT NULL DEFAULT 'primary',
    UNIQUE (minecraft_version, constraint_key)
)`,

	`CREATE TABLE IF NOT EXISTS vanilla_src (
    id                INTEGER PRIMARY KEY,
    class_name        TEXT    NOT NULL,
    package           TEXT    NOT NULL DEFAULT '',
    member            TEXT    NOT NULL DEFAULT '',
    member_kind       TEXT    NOT NULL DEFAULT 'class',
    signature         TEXT    NOT NULL DEFAULT '',
    descriptor        TEXT    NOT NULL DEFAULT '',
    body              TEXT    NOT NULL DEFAULT '',
    body_lines        INTEGER NOT NULL DEFAULT 0,
    obfuscated_name   TEXT    NOT NULL DEFAULT '',
    source_file       TEXT    NOT NULL DEFAULT '',
    line_start        INTEGER NOT NULL DEFAULT 0,
    line_end          INTEGER NOT NULL DEFAULT 0,
    minecraft_version TEXT    NOT NULL,
    source            TEXT    NOT NULL DEFAULT 'vanilla-src',
    authority_tier    TEXT    NOT NULL DEFAULT 'primary',
    local_only        INTEGER NOT NULL DEFAULT 1 CHECK (local_only IN (0, 1)),
    UNIQUE (minecraft_version, class_name, member, descriptor)
)`,
}

// indexDDL holds the exact lookup indexes that back the non full text queries:
// packet id, registry key, symbol signature, wiki Page > Section and
// constraint category.
var indexDDL = []string{
	`CREATE INDEX IF NOT EXISTS idx_packets_protocol ON packets (minecraft_version, direction, packet_id)`,
	`CREATE INDEX IF NOT EXISTS idx_packets_state ON packets (minecraft_version, state, direction)`,
	`CREATE INDEX IF NOT EXISTS idx_packets_name ON packets (name)`,
	`CREATE INDEX IF NOT EXISTS idx_packets_canonical_name ON packets (canonical_name)`,

	`CREATE INDEX IF NOT EXISTS idx_registries_key ON registries (registry, key)`,
	`CREATE INDEX IF NOT EXISTS idx_registries_numeric ON registries (registry, numeric_id)`,
	`CREATE INDEX IF NOT EXISTS idx_registries_version ON registries (minecraft_version, registry)`,

	`CREATE INDEX IF NOT EXISTS idx_api_symbols_owner ON api_symbols (core, owner, name)`,
	`CREATE INDEX IF NOT EXISTS idx_api_symbols_name ON api_symbols (name)`,
	`CREATE INDEX IF NOT EXISTS idx_api_symbols_signature ON api_symbols (core, signature)`,
	`CREATE INDEX IF NOT EXISTS idx_api_symbols_deprecated ON api_symbols (deprecated, core)`,

	`CREATE INDEX IF NOT EXISTS idx_wiki_sections_page ON wiki_sections (page, ordinal)`,
	`CREATE INDEX IF NOT EXISTS idx_wiki_sections_version ON wiki_sections (minecraft_version, page)`,

	`CREATE INDEX IF NOT EXISTS idx_constraints_category ON constraints (category, minecraft_version)`,
	`CREATE INDEX IF NOT EXISTS idx_constraints_core ON constraints (core, minecraft_version)`,

	`CREATE INDEX IF NOT EXISTS idx_vanilla_src_class ON vanilla_src (class_name, member_kind)`,
	`CREATE INDEX IF NOT EXISTS idx_vanilla_src_package ON vanilla_src (package)`,
}

// ftsStatements builds the FTS5 virtual table and the three synchronisation
// triggers of one base table.
//
// The triggers must use the FTS5 'delete' command rather than a plain DELETE on
// the virtual table: the driver updates the FTS content table for a plain
// DELETE inside a trigger but leaves the inverted index untouched, which
// silently returns stale hits. They must also live in a single trigger body
// instead of two AFTER UPDATE triggers, because SQLite fires triggers in an
// unspecified order and running the insert before the delete drops the
// docsize entry that bm25 needs.
func ftsStatements(spec ftsSpec) []string {
	fts := FTSTable(spec.table)
	cols := strings.Join(spec.columns, ", ")

	newVals := make([]string, 0, len(spec.columns))
	oldVals := make([]string, 0, len(spec.columns))
	for _, c := range spec.columns {
		newVals = append(newVals, "new."+c)
		oldVals = append(oldVals, "old."+c)
	}
	newList := strings.Join(newVals, ", ")
	oldList := strings.Join(oldVals, ", ")

	return []string{
		fmt.Sprintf(
			"CREATE VIRTUAL TABLE IF NOT EXISTS %s USING fts5(%s, content='%s', content_rowid='id', tokenize='%s')",
			fts, cols, spec.table, ftsTokenizer,
		),
		fmt.Sprintf(
			"CREATE TRIGGER IF NOT EXISTS %[1]s_ai AFTER INSERT ON %[2]s BEGIN INSERT INTO %[3]s(rowid, %[4]s) VALUES (new.id, %[5]s); END",
			spec.table, spec.table, fts, cols, newList,
		),
		fmt.Sprintf(
			"CREATE TRIGGER IF NOT EXISTS %[1]s_ad AFTER DELETE ON %[2]s BEGIN INSERT INTO %[3]s(%[3]s, rowid, %[4]s) VALUES ('delete', old.id, %[5]s); END",
			spec.table, spec.table, fts, cols, oldList,
		),
		fmt.Sprintf(
			"CREATE TRIGGER IF NOT EXISTS %[1]s_au AFTER UPDATE ON %[2]s BEGIN INSERT INTO %[3]s(%[3]s, rowid, %[4]s) VALUES ('delete', old.id, %[5]s); INSERT INTO %[3]s(rowid, %[4]s) VALUES (new.id, %[6]s); END",
			spec.table, spec.table, fts, cols, oldList, newList,
		),
	}
}

// DDL returns every statement needed to create the schema, in execution order:
// row tables first, then the FTS5 tables and triggers, then the lookup indexes.
// Every statement is idempotent so the schema can be re-applied safely.
func DDL() []string {
	stmts := make([]string, 0, len(baseTableDDL)+len(ftsSpecs)*5+len(indexDDL))
	stmts = append(stmts, baseTableDDL...)
	for _, spec := range ftsSpecs {
		stmts = append(stmts, ftsStatements(spec)...)
	}
	stmts = append(stmts, indexDDL...)
	return stmts
}

// DDLText returns the whole schema as a single SQL script, which is handy for
// documentation, diffing and tests.
func DDLText() string {
	stmts := DDL()
	var b strings.Builder
	for i, stmt := range stmts {
		if i > 0 {
			b.WriteString(";\n\n")
		}
		b.WriteString(stmt)
	}
	b.WriteString(";\n")
	return b.String()
}

// Apply creates the schema on db. It is safe to call repeatedly.
func Apply(ctx context.Context, db *sql.DB) error {
	for _, stmt := range DDL() {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("schema: apply %q: %w", summarizeStatement(stmt), err)
		}
	}
	return nil
}

// Verify reports whether every required table exists on db.
func Verify(ctx context.Context, db *sql.DB) error {
	missing := make([]string, 0)
	for _, table := range RequiredTables() {
		var name string
		err := db.QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?`, table,
		).Scan(&name)
		switch {
		case err == sql.ErrNoRows:
			missing = append(missing, table)
		case err != nil:
			return fmt.Errorf("schema: verify %s: %w", table, err)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("schema: missing tables: %s", strings.Join(missing, ", "))
	}
	return nil
}

// summarizeStatement collapses a DDL statement into a short label for error
// messages.
func summarizeStatement(stmt string) string {
	const maxLen = 60
	flat := strings.Join(strings.Fields(stmt), " ")
	if len(flat) <= maxLen {
		return flat
	}
	return flat[:maxLen] + "..."
}
