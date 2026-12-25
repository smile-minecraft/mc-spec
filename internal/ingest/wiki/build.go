package wiki

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Build defaults.
const (
	// DefaultGenerator is recorded as the pack generator.
	DefaultGenerator = "mc-spec-wiki-etl"
	// DefaultBatchSize is the number of sections written per transaction.
	DefaultBatchSize = 500
	// DefaultLicenseURL is the CC BY-SA 3.0 deed of the wiki content.
	DefaultLicenseURL = "https://creativecommons.org/licenses/by-sa/3.0/"
)

// BuildOptions configures one wiki pack build.
type BuildOptions struct {
	// OutputPath is the .db file to create. Parent directories are created.
	OutputPath string
	// MinecraftVersion pins the version the pack is built for. Required.
	MinecraftVersion string
	// PackVersion identifies the build. Required.
	PackVersion string
	// Source overrides the pack source string.
	Source string
	// SourceURL overrides the pack source URL.
	SourceURL string
	// LicenseURL overrides the CC BY-SA 3.0 deed URL.
	LicenseURL string
	// Generator overrides the recorded generator name.
	Generator string
	// Chunk configures section level chunking. MinecraftVersion is filled in
	// from the build options.
	Chunk ChunkOptions
	// BatchSize is the number of sections written per transaction. Zero
	// selects DefaultBatchSize.
	BatchSize int
	// SkipVacuum keeps the uncompressed database. It is only useful for
	// debugging: a shipped pack is always vacuumed.
	SkipVacuum bool
}

// withDefaults fills the zero valued options.
func (o BuildOptions) withDefaults() BuildOptions {
	if strings.TrimSpace(o.Source) == "" {
		o.Source = SourceName
	}
	if strings.TrimSpace(o.LicenseURL) == "" {
		o.LicenseURL = DefaultLicenseURL
	}
	if strings.TrimSpace(o.Generator) == "" {
		o.Generator = DefaultGenerator
	}
	if o.BatchSize <= 0 {
		o.BatchSize = DefaultBatchSize
	}
	return o
}

// validate reports the first missing build option.
func (o BuildOptions) validate() error {
	if strings.TrimSpace(o.OutputPath) == "" {
		return errors.New("wiki: build requires an output path")
	}
	if strings.TrimSpace(o.MinecraftVersion) == "" {
		return errors.New("wiki: build requires a minecraft version")
	}
	if strings.TrimSpace(o.PackVersion) == "" {
		return errors.New("wiki: build requires a pack version")
	}
	return nil
}

// BuildResult reports what one build produced.
type BuildResult struct {
	// OutputPath is the pack file that was written.
	OutputPath string `json:"output_path"`
	// SHA256 is the digest of the finished pack file.
	SHA256 string `json:"sha256"`
	// SizeBytes is the size of the finished pack file.
	SizeBytes int64 `json:"size_bytes"`
	// PageCount is the number of pages fed into the builder.
	PageCount int `json:"page_count"`
	// SectionCount is the number of wiki_sections rows in the pack.
	SectionCount int `json:"section_count"`
	// Metadata is the pack_meta row stored in the pack.
	Metadata schema.PackMetadata `json:"metadata"`
	// DumpStats is set when the pack was built from an XML dump.
	DumpStats *DumpStats `json:"dump_stats,omitempty"`
}

// packBuilder writes chunked pages into a wiki pack.
type packBuilder struct {
	ctx       context.Context
	database  *db.DB
	cleaner   *Cleaner
	chunk     ChunkOptions
	batchSize int
	batch     []schema.WikiSection
	pages     int
}

// add chunks one page and queues its sections.
func (b *packBuilder) add(page Page) error {
	b.pages++
	for _, section := range b.cleaner.Chunk(page, b.chunk) {
		b.batch = append(b.batch, section)
		if len(b.batch) >= b.batchSize {
			if err := b.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// flush writes the queued sections in one transaction.
func (b *packBuilder) flush() error {
	if len(b.batch) == 0 {
		return nil
	}
	if err := b.database.UpsertWikiSections(b.ctx, b.batch); err != nil {
		return err
	}
	b.batch = b.batch[:0]
	return nil
}

// Build writes a wiki knowledge pack from an in-memory slice of pages.
func Build(ctx context.Context, pages []Page, opts BuildOptions) (BuildResult, error) {
	return build(ctx, opts, func(add func(Page) error) error {
		for _, page := range pages {
			if err := add(page); err != nil {
				return err
			}
		}
		return nil
	})
}

// BuildFromDump streams a MediaWiki XML dump straight into a wiki pack, so an
// arbitrarily large dump can be indexed without holding it in memory.
func BuildFromDump(ctx context.Context, r io.Reader, dumpOpts DumpOptions, opts BuildOptions) (BuildResult, error) {
	var stats DumpStats
	result, err := build(ctx, opts, func(add func(Page) error) error {
		var parseErr error
		stats, parseErr = ParseDump(r, dumpOpts, add)
		return parseErr
	})
	if err != nil {
		return BuildResult{}, err
	}
	result.DumpStats = &stats
	return result, nil
}

// build opens the pack, feeds every page through the cleaner and finalises the
// database file.
func build(ctx context.Context, opts BuildOptions, feed func(add func(Page) error) error) (BuildResult, error) {
	opts = opts.withDefaults()
	if err := opts.validate(); err != nil {
		return BuildResult{}, err
	}

	meta := schema.NewPackMetadata(schema.PackWiki, opts.MinecraftVersion, opts.PackVersion)
	meta.Source = opts.Source
	meta.LicenseURL = opts.LicenseURL
	if strings.TrimSpace(opts.SourceURL) != "" {
		meta.SourceURL = opts.SourceURL
	}
	meta.Generator = opts.Generator
	meta.MaxReadLines = schema.DefaultMaxReadLines

	// The pack is built in a staging file and published with a rename, so a
	// failed build can never leave a half written pack behind.
	staging := opts.OutputPath + ".tmp"
	removePackFiles(staging)
	database, err := db.OpenReadWrite(staging)
	if err != nil {
		return BuildResult{}, err
	}
	abort := func(err error) (BuildResult, error) {
		_ = database.Close()
		removePackFiles(staging)
		return BuildResult{}, err
	}
	if err := database.SetPackMetadata(ctx, meta); err != nil {
		return abort(err)
	}

	chunk := opts.Chunk
	chunk.MinecraftVersion = opts.MinecraftVersion
	builder := &packBuilder{
		ctx:       ctx,
		database:  database,
		cleaner:   NewCleaner(),
		chunk:     chunk,
		batchSize: opts.BatchSize,
	}
	if err := feed(builder.add); err != nil {
		return abort(err)
	}
	if err := builder.flush(); err != nil {
		return abort(err)
	}

	var sectionCount int
	if err := database.SQL().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+schema.TableWikiSections).Scan(&sectionCount); err != nil {
		return abort(fmt.Errorf("wiki: count sections: %w", err))
	}

	// A shipped pack is a single file, so the journal mode is forced back to
	// DELETE before the database is compressed and closed.
	var journalMode string
	if err := database.SQL().QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&journalMode); err != nil {
		return abort(fmt.Errorf("wiki: reset journal mode: %w", err))
	}
	if !opts.SkipVacuum {
		if _, err := database.SQL().ExecContext(ctx, "VACUUM"); err != nil {
			return abort(fmt.Errorf("wiki: vacuum pack: %w", err))
		}
	}
	if err := database.Close(); err != nil {
		removePackFiles(staging)
		return BuildResult{}, fmt.Errorf("wiki: close pack: %w", err)
	}
	if err := os.Rename(staging, opts.OutputPath); err != nil {
		removePackFiles(staging)
		return BuildResult{}, fmt.Errorf("wiki: publish pack: %w", err)
	}
	removePackFiles(staging)

	digest, err := cache.HashFile(opts.OutputPath)
	if err != nil {
		return BuildResult{}, err
	}
	info, err := os.Stat(opts.OutputPath)
	if err != nil {
		return BuildResult{}, fmt.Errorf("wiki: stat pack: %w", err)
	}

	return BuildResult{
		OutputPath:   opts.OutputPath,
		SHA256:       digest,
		SizeBytes:    info.Size(),
		PageCount:    builder.pages,
		SectionCount: sectionCount,
		Metadata:     meta,
	}, nil
}

// removePackFiles deletes a pack file and the sidecar files SQLite may leave
// next to it. Missing files are ignored.
func removePackFiles(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}
