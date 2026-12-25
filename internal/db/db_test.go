package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// testVersion is the Minecraft version every fixture uses.
const testVersion = "1.21.4"

// newTestDB returns a fresh in-memory knowledge pack that is closed when the
// test finishes.
func newTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := OpenMemory()
	if err != nil {
		t.Fatalf("OpenMemory() = %v", err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("Close() = %v", err)
		}
	})
	return d
}

// seedPack writes the pack metadata row for kind.
func seedPack(t *testing.T, d *DB, kind schema.PackKind) schema.PackMetadata {
	t.Helper()
	meta := schema.NewPackMetadata(kind, testVersion, "2024.10")
	meta.Generator = "mc-spec-test"
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata(%s) = %v", kind, err)
	}
	return meta
}

// seedPackets inserts the packet fixtures used by the search tests.
func seedPackets(t *testing.T, d *DB) []schema.Packet {
	t.Helper()
	packets := []schema.Packet{
		{
			PacketID:   0x0F,
			Name:       "SetContainerSlot",
			Direction:  "s2c",
			State:      "play",
			FieldCount: 4,
			FieldsJSON: `[{"name":"windowId","type":"varint"}]`,
			Summary:    "Updates a single container slot. Container slot changes are batched.",
		},
		{
			PacketID:  0x10,
			Name:      "ContainerClose",
			Direction: "s2c",
			State:     "play",
			Summary:   "Closes the currently open container window.",
		},
		{
			PacketID:  0x11,
			Name:      "KeepAlive",
			Direction: "c2s",
			State:     "play",
			Summary:   "Keeps the connection alive.",
		},
	}
	if err := d.UpsertPackets(context.Background(), packets); err != nil {
		t.Fatalf("UpsertPackets() = %v", err)
	}
	return packets
}

func TestOpenMemoryAppliesSchema(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	ctx := context.Background()

	if err := schema.Verify(ctx, d.SQL()); err != nil {
		t.Fatalf("schema.Verify() = %v", err)
	}
	if d.Path() != ":memory:" {
		t.Errorf("Path() = %q, want :memory:", d.Path())
	}
	if d.ReadOnly() {
		t.Error("in-memory build handle must be writable")
	}
	if !d.Memory() {
		t.Error("Memory() = false, want true")
	}
	for _, table := range []string{"packets_fts", "registries_fts", "api_symbols_fts", "wiki_sections_fts", "constraints_fts", "vanilla_src_fts"} {
		var name string
		err := d.SQL().QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name)
		if err != nil {
			t.Errorf("fts table %s is missing: %v", table, err)
		}
	}
}

func TestPackMetadataRoundTrip(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	ctx := context.Background()

	if _, err := d.PackMetadata(ctx); !errors.Is(err, ErrNoPackMetadata) {
		t.Fatalf("PackMetadata() on empty db = %v, want ErrNoPackMetadata", err)
	}
	auth, err := d.Authority(ctx)
	if err != nil {
		t.Fatalf("Authority() = %v", err)
	}
	if auth.Tier != "" {
		t.Errorf("Authority() on empty db = %q, want an unknown tier", auth.Tier)
	}

	meta := seedPack(t, d, schema.PackWiki)
	got, err := d.PackMetadata(ctx)
	if err != nil {
		t.Fatalf("PackMetadata() = %v", err)
	}
	if got.PackKind != schema.PackWiki || got.AuthorityTier != schema.TierSecondary {
		t.Errorf("metadata = %+v", got)
	}
	if got.License != schema.LicenseWikiCCBYSA {
		t.Errorf("license = %q, want %q", got.License, schema.LicenseWikiCCBYSA)
	}
	if got.MaxReadLines != schema.DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", got.MaxReadLines, schema.DefaultMaxReadLines)
	}
	if !got.GeneratedAt.Equal(meta.GeneratedAt) {
		t.Errorf("GeneratedAt = %s, want %s", got.GeneratedAt, meta.GeneratedAt)
	}
	if got.Checksum != meta.Checksum {
		t.Errorf("Checksum = %q, want %q", got.Checksum, meta.Checksum)
	}

	auth, err = d.Authority(ctx)
	if err != nil {
		t.Fatalf("Authority() = %v", err)
	}
	if auth.Tier != schema.TierSecondary || auth.PackKind != schema.PackWiki {
		t.Errorf("Authority() = %+v", auth)
	}

	// A second write replaces the single row instead of failing.
	if err := d.SetPackMetadata(ctx, schema.NewPackMetadata(schema.PackCore, testVersion, "2025.01")); err != nil {
		t.Fatalf("SetPackMetadata() replace = %v", err)
	}
	got, err = d.PackMetadata(ctx)
	if err != nil {
		t.Fatalf("PackMetadata() after replace = %v", err)
	}
	if got.PackKind != schema.PackCore || got.AuthorityTier != schema.TierPrimary {
		t.Errorf("metadata after replace = %+v", got)
	}
}

func TestSetPackMetadataRejectsInvalid(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	err := d.SetPackMetadata(context.Background(), schema.PackMetadata{
		PackKind:         "nope",
		MinecraftVersion: testVersion,
		PackVersion:      "1",
	})
	if !errors.Is(err, schema.ErrInvalidPackKind) {
		t.Fatalf("SetPackMetadata() = %v, want ErrInvalidPackKind", err)
	}
}

func TestUpsertRequiresAuthorityTier(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	err := d.UpsertPacket(context.Background(), schema.Packet{
		PacketID:         1,
		Name:             "Orphan",
		Direction:        "s2c",
		MinecraftVersion: testVersion,
	})
	if !errors.Is(err, ErrMissingAuthorityTier) {
		t.Fatalf("UpsertPacket() = %v, want ErrMissingAuthorityTier", err)
	}
}

func TestUpsertIsIdempotent(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	ctx := context.Background()
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)

	// Re-running the same inserts must update rather than duplicate.
	seedPackets(t, d)
	var count int
	if err := d.SQL().QueryRowContext(ctx, "SELECT count(*) FROM packets").Scan(&count); err != nil {
		t.Fatalf("count packets = %v", err)
	}
	if count != 3 {
		t.Errorf("packet count = %d, want 3", count)
	}
}

func TestReadOnlyFileDatabase(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "core", testVersion+".db")

	writer, err := OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite() = %v", err)
	}
	seedPack(t, writer, schema.PackCore)
	seedPackets(t, writer)
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	reader, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly() = %v", err)
	}
	defer reader.Close()

	if !reader.ReadOnly() {
		t.Error("ReadOnly() = false, want true")
	}
	hits, err := reader.SearchPackets(ctx, "container", 5)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("read-only search returned no hits")
	}
	if hits[0].Authority.Tier != schema.TierPrimary {
		t.Errorf("hit tier = %q, want primary", hits[0].Authority.Tier)
	}

	if err := reader.UpsertPacket(ctx, schema.Packet{PacketID: 9, Name: "X", Direction: "s2c"}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("UpsertPacket() on read-only handle = %v, want ErrReadOnly", err)
	}
	if err := reader.SetPackMetadata(ctx, schema.NewPackMetadata(schema.PackCore, testVersion, "1")); !errors.Is(err, ErrReadOnly) {
		t.Errorf("SetPackMetadata() on read-only handle = %v, want ErrReadOnly", err)
	}
	if err := reader.WithTx(ctx, func(*sql.Tx) error { return nil }); !errors.Is(err, ErrReadOnly) {
		t.Errorf("WithTx() on read-only handle = %v, want ErrReadOnly", err)
	}

	// SQLite itself must refuse the write as well, so a bug that bypasses the
	// Go level guard still cannot corrupt a distributed pack.
	if _, err := reader.SQL().ExecContext(ctx, "INSERT INTO packets (packet_id, name, direction, minecraft_version) VALUES (99, 'Leak', 's2c', ?)", testVersion); err == nil {
		t.Error("raw INSERT on a read-only database must fail")
	}
}

func TestOpenReadOnlyRequiresSchema(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "empty.db")
	raw, err := sql.Open(driverName, "file:"+path)
	if err != nil {
		t.Fatalf("sql.Open() = %v", err)
	}
	if _, err := raw.Exec("CREATE TABLE unrelated (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("create table = %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close = %v", err)
	}

	if _, err := OpenReadOnly(path); !errors.Is(err, ErrSchemaMissing) {
		t.Fatalf("OpenReadOnly() = %v, want ErrSchemaMissing", err)
	}
}

func TestOpenReadOnlyMissingFile(t *testing.T) {
	t.Parallel()

	if _, err := OpenReadOnly(filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("OpenReadOnly() on a missing file must fail")
	}
}

func TestOpenReadWriteRejectsEmptyPath(t *testing.T) {
	t.Parallel()

	if _, err := OpenReadWrite("  "); err == nil {
		t.Fatal("OpenReadWrite() with an empty path must fail")
	}
	if _, err := OpenReadOnly(""); err == nil {
		t.Fatal("OpenReadOnly() with an empty path must fail")
	}
}

func TestWithTxRollsBackOnError(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	ctx := context.Background()
	seedPack(t, d, schema.PackCore)

	sentinel := errors.New("boom")
	err := d.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO packets (packet_id, name, direction, minecraft_version) VALUES (1, 'Rolled', 's2c', ?)", testVersion); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithTx() = %v, want the callback error", err)
	}
	var count int
	if err := d.SQL().QueryRowContext(ctx, "SELECT count(*) FROM packets").Scan(&count); err != nil {
		t.Fatalf("count = %v", err)
	}
	if count != 0 {
		t.Errorf("packet count = %d, want 0 after rollback", count)
	}
}

func TestConcurrentReads(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)

	const (
		goroutines = 8
		iterations = 25
	)
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			for j := 0; j < iterations; j++ {
				hits, err := d.SearchPackets(ctx, "container", 5)
				if err != nil {
					errs <- err
					return
				}
				if len(hits) == 0 {
					errs <- errors.New("concurrent search returned no hits")
					return
				}
				if hits[0].Authority.Tier != schema.TierPrimary {
					errs <- errors.New("concurrent search lost the authority tier")
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent read: %v", err)
	}
}

func TestConcurrentFileReads(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := filepath.Join(t.TempDir(), testVersion+".db")
	writer, err := OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite() = %v", err)
	}
	seedPack(t, writer, schema.PackCore)
	seedPackets(t, writer)
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	reader, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly() = %v", err)
	}
	defer reader.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, err := reader.SearchPackets(ctx, "keepalive", 3); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent file read: %v", err)
	}
}
