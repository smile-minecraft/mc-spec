// Package db wraps the pure Go SQLite driver (modernc.org/sqlite) with the
// mc-spec schema, PRAGMA defaults, upsert helpers and FTS5 BM25 queries.
//
// The driver is pure Go, so every package here builds and runs with
// CGO_ENABLED=0 on macOS, Linux and Windows.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	// Registers the "sqlite" database/sql driver. Pure Go, no cgo.
	_ "modernc.org/sqlite"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// driverName is the database/sql driver registered by modernc.org/sqlite.
const driverName = "sqlite"

// PRAGMA defaults applied to every connection.
const (
	// busyTimeoutMS keeps concurrent writers from failing with SQLITE_BUSY.
	busyTimeoutMS = 5000
	// openTimeout bounds the connectivity probe performed while opening.
	openTimeout = 10 * time.Second
)

// Errors returned by this package.
var (
	// ErrReadOnly is returned when a write is attempted on a read-only handle.
	ErrReadOnly = errors.New("db: database is opened read-only")
	// ErrSchemaMissing is returned when a database has no mc-spec schema.
	ErrSchemaMissing = errors.New("db: schema is missing")
	// ErrNoPackMetadata is returned when pack_meta has no row.
	ErrNoPackMetadata = errors.New("db: pack metadata not found")
	// ErrEmptyQuery is returned when a search query has no searchable token.
	ErrEmptyQuery = errors.New("db: empty search query")
	// ErrNotFound is returned by the exact lookup helpers.
	ErrNotFound = errors.New("db: record not found")
)

// memCounter keeps in-memory database names unique inside one process so that
// parallel tests never share a shared-cache database.
var memCounter atomic.Uint64

// DB is a handle on one SQLite knowledge pack.
type DB struct {
	sql      *sql.DB
	path     string
	readOnly bool
	memory   bool
}

// OpenReadWrite opens (or creates) a knowledge pack database for writing,
// creates the parent directory when needed and applies the schema.
func OpenReadWrite(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("db: empty database path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("db: resolve %q: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("db: create directory for %q: %w", abs, err)
	}

	d, err := open(buildDSN(abs, false), abs, false, false)
	if err != nil {
		return nil, err
	}
	if err := schema.Apply(context.Background(), d.sql); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// OpenReadOnly opens an existing knowledge pack database in read-only mode.
// The connection is additionally protected with PRAGMA query_only so an
// accidental write fails instead of modifying a distributed pack.
func OpenReadOnly(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("db: empty database path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("db: resolve %q: %w", path, err)
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Errorf("db: open %q: %w", abs, err)
	}

	d, err := open(buildDSN(abs, true), abs, true, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	if err := schema.Verify(ctx, d.sql); err != nil {
		d.Close()
		return nil, fmt.Errorf("%w: %s", ErrSchemaMissing, err)
	}
	return d, nil
}

// OpenMemory opens an empty, private in-memory database with the schema
// applied. It is intended for tests and for dry-run pipelines.
func OpenMemory() (*DB, error) {
	name := fmt.Sprintf("mc-spec-mem-%d-%d", os.Getpid(), memCounter.Add(1))
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	q.Add("_pragma", "foreign_keys(1)")
	dsn := "file:" + name + "?mode=memory&cache=shared&" + q.Encode()

	d, err := open(dsn, ":memory:", false, true)
	if err != nil {
		return nil, err
	}
	if err := schema.Apply(context.Background(), d.sql); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// open wires a database/sql pool and probes connectivity.
func open(dsn, path string, readOnly, memory bool) (*DB, error) {
	sqlDB, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	// An in-memory shared-cache database disappears when its last connection
	// closes, so it must live on a single pooled connection.
	if memory {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
		sqlDB.SetConnMaxLifetime(0)
		sqlDB.SetConnMaxIdleTime(0)
	}

	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("db: connect %s: %w", path, err)
	}

	return &DB{sql: sqlDB, path: path, readOnly: readOnly, memory: memory}, nil
}

// buildDSN renders a file: URI carrying the PRAGMA defaults. Read-only handles
// additionally get mode=ro and PRAGMA query_only so that SQLite itself rejects
// any write.
func buildDSN(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	q.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Add("_pragma", "synchronous(NORMAL)")
	}

	uriPath := path
	if runtime.GOOS == "windows" {
		uriPath = "/" + strings.ReplaceAll(path, "\\", "/")
	}
	u := url.URL{Scheme: "file", Path: uriPath, RawQuery: q.Encode()}
	return u.String()
}

// Close releases the underlying connection pool.
func (d *DB) Close() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.sql.Close()
}

// SQL exposes the underlying pool for advanced callers and tests.
func (d *DB) SQL() *sql.DB { return d.sql }

// Path returns the filesystem path of the database, or ":memory:".
func (d *DB) Path() string { return d.path }

// ReadOnly reports whether the handle was opened read-only.
func (d *DB) ReadOnly() bool { return d.readOnly }

// Memory reports whether the handle points at an in-memory database.
func (d *DB) Memory() bool { return d.memory }

// WithTx runs fn inside a transaction, rolling back on error.
func (d *DB) WithTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	if d.readOnly {
		return ErrReadOnly
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit transaction: %w", err)
	}
	return nil
}

// packMetaUpsert writes the single metadata row, replacing any previous one.
const packMetaUpsert = `INSERT INTO pack_meta (
    id, schema_version, pack_kind, authority_tier, minecraft_version, pack_version,
    source, source_url, license, license_url, generated_at, generator,
    local_only, max_read_lines, checksum
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    schema_version    = excluded.schema_version,
    pack_kind         = excluded.pack_kind,
    authority_tier    = excluded.authority_tier,
    minecraft_version = excluded.minecraft_version,
    pack_version      = excluded.pack_version,
    source            = excluded.source,
    source_url        = excluded.source_url,
    license           = excluded.license,
    license_url       = excluded.license_url,
    generated_at      = excluded.generated_at,
    generator         = excluded.generator,
    local_only        = excluded.local_only,
    max_read_lines    = excluded.max_read_lines,
    checksum          = excluded.checksum`

// SetPackMetadata stores the pack identity row. Missing fields are filled from
// the pack kind defaults before validation.
func (d *DB) SetPackMetadata(ctx context.Context, meta schema.PackMetadata) error {
	if d.readOnly {
		return ErrReadOnly
	}
	meta.Normalize()
	if err := meta.Validate(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(ctx, packMetaUpsert,
		schema.SchemaVersion,
		string(meta.PackKind),
		string(meta.AuthorityTier),
		meta.MinecraftVersion,
		meta.PackVersion,
		meta.Source,
		meta.SourceURL,
		meta.License,
		meta.LicenseURL,
		meta.GeneratedAt.UTC().Format(time.RFC3339Nano),
		meta.Generator,
		boolToInt(meta.LocalOnly),
		meta.MaxReadLines,
		meta.Checksum,
	)
	if err != nil {
		return fmt.Errorf("db: set pack metadata: %w", err)
	}
	return nil
}

// PackMetadata reads the pack identity row.
func (d *DB) PackMetadata(ctx context.Context) (schema.PackMetadata, error) {
	var (
		meta        schema.PackMetadata
		kind        string
		tier        string
		generatedAt string
		localOnly   int
	)
	err := d.sql.QueryRowContext(ctx, `SELECT
        pack_kind, authority_tier, minecraft_version, pack_version, source, source_url,
        license, license_url, generated_at, generator, local_only, max_read_lines, checksum
    FROM pack_meta WHERE id = 1`).Scan(
		&kind, &tier, &meta.MinecraftVersion, &meta.PackVersion, &meta.Source, &meta.SourceURL,
		&meta.License, &meta.LicenseURL, &generatedAt, &meta.Generator, &localOnly,
		&meta.MaxReadLines, &meta.Checksum,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return schema.PackMetadata{}, ErrNoPackMetadata
	}
	if err != nil {
		return schema.PackMetadata{}, fmt.Errorf("db: read pack metadata: %w", err)
	}
	meta.PackKind = schema.PackKind(kind)
	meta.AuthorityTier = schema.AuthorityTier(tier)
	meta.LocalOnly = localOnly != 0
	if ts, perr := time.Parse(time.RFC3339Nano, generatedAt); perr == nil {
		meta.GeneratedAt = ts.UTC()
	}
	return meta, nil
}

// Authority returns the pack level authority metadata. When the pack has no
// metadata row the tier is reported as unknown rather than guessed.
func (d *DB) Authority(ctx context.Context) (schema.AuthorityMetadata, error) {
	meta, err := d.PackMetadata(ctx)
	if errors.Is(err, ErrNoPackMetadata) {
		return schema.AuthorityMetadata{}, nil
	}
	if err != nil {
		return schema.AuthorityMetadata{}, err
	}
	return meta.Authority(), nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
