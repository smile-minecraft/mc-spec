package vanilla

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// SourceName is stored in the source column of every indexed row.
const SourceName = "local-decompile"

// Artifact names below <cache>/local-src/<version>/.
const (
	serverJarName = "server.jar"
	mappingsName  = "server_mappings.txt"
	sourceDirName = "src"
)

// IndexOptions configures one index-vanilla run.
type IndexOptions struct {
	// Version is the Minecraft version to index.
	Version string
	// Fetcher downloads the official artifacts. A default client is used when
	// it is nil, which keeps the pipeline testable through an injected client.
	Fetcher *Fetcher
	// Decompiler turns the server jar into Java sources. Vineflower configured
	// from MC_SPEC_VINEFLOWER_JAR is used when it is nil.
	Decompiler Decompiler
	// Progress, when set, receives one human readable line per step.
	Progress func(line string)
}

// IndexResult describes what one run produced.
type IndexResult struct {
	Version            string `json:"version"`
	Dir                string `json:"dir"`
	DBPath             string `json:"db_path"`
	SourceDir          string `json:"source_dir"`
	ServerJar          string `json:"server_jar"`
	Mappings           string `json:"mappings"`
	Classes            int    `json:"classes"`
	Chunks             int    `json:"chunks"`
	Rows               int    `json:"rows"`
	DownloadedJar      bool   `json:"downloaded_jar"`
	DownloadedMappings bool   `json:"downloaded_mappings"`
}

// IndexVanilla runs the whole local pipeline: download the official artifacts, verify
// them, decompile the server jar, split the sources and write the FTS5 index.
//
// Every destination is validated before anything is created or written, so a
// misconfigured cache can never place decompiled content inside a repository.
func IndexVanilla(ctx context.Context, opts IndexOptions) (*IndexResult, error) {
	if !cache.IsValidSegment(opts.Version) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidVersion, opts.Version)
	}
	c, err := cache.Open()
	if err != nil {
		return nil, err
	}

	// Guard every target before a single byte is written and before the cache
	// layout exists, so a misconfigured cache cannot even leave an empty
	// local-src tree inside a repository.
	versionDir, err := VersionDir(c, opts.Version)
	if err != nil {
		return nil, err
	}
	dbPath, err := IndexPath(c, opts.Version)
	if err != nil {
		return nil, err
	}
	if err := c.EnsureLayout(); err != nil {
		return nil, err
	}
	sourceDir, err := ensureDir(c, filepath.Join(versionDir, sourceDirName))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		return nil, fmt.Errorf("vanilla: create %q: %w", versionDir, err)
	}

	fetcher := opts.Fetcher
	if fetcher == nil {
		fetcher = NewFetcher(nil)
	}
	decompiler := opts.Decompiler
	if decompiler == nil {
		decompiler, err = NewVineflower("")
		if err != nil {
			return nil, err
		}
	}
	progress := opts.Progress
	if progress == nil {
		progress = func(string) {}
	}

	_, versionMeta, err := fetcher.Resolve(ctx, opts.Version)
	if err != nil {
		return nil, err
	}
	jarDownload, ok := versionMeta.ServerDownload()
	if !ok {
		return nil, fmt.Errorf("vanilla: version %q publishes no server jar", opts.Version)
	}
	mappingsDownload, ok := versionMeta.MappingsDownload()
	if !ok {
		return nil, fmt.Errorf("vanilla: version %q publishes no server mappings", opts.Version)
	}

	jarPath := filepath.Join(versionDir, serverJarName)
	mappingsPath := filepath.Join(versionDir, mappingsName)
	result := &IndexResult{
		Version:   opts.Version,
		Dir:       versionDir,
		DBPath:    dbPath,
		SourceDir: sourceDir,
		ServerJar: jarPath,
		Mappings:  mappingsPath,
	}

	if result.DownloadedJar, err = ensureArtifact(ctx, fetcher, jarDownload, jarPath, progress, "server jar"); err != nil {
		return nil, err
	}
	if result.DownloadedMappings, err = ensureArtifact(ctx, fetcher, mappingsDownload, mappingsPath, progress, "server mappings"); err != nil {
		return nil, err
	}

	progress("decompiling " + jarPath)
	if err := decompiler.Decompile(ctx, jarPath, sourceDir); err != nil {
		return nil, fmt.Errorf("vanilla: decompile %q: %w", jarPath, err)
	}

	mappingData, err := os.ReadFile(mappingsPath)
	if err != nil {
		return nil, fmt.Errorf("vanilla: read mappings %q: %w", mappingsPath, err)
	}
	mappings, err := ParseMappings(mappingData)
	if err != nil {
		return nil, err
	}

	progress("splitting decompiled sources")
	chunks, err := CollectChunks(sourceDir)
	if err != nil {
		return nil, err
	}
	rows := make([]schema.VanillaSource, 0, len(chunks))
	classes := make(map[string]bool, len(chunks))
	for _, chunk := range chunks {
		classes[chunk.ClassName] = true
		rows = append(rows, schema.VanillaSource{
			ClassName:        chunk.ClassName,
			Package:          chunk.Package,
			Member:           chunk.Member,
			MemberKind:       chunk.MemberKind,
			Signature:        chunk.Signature,
			Descriptor:       chunk.Descriptor,
			Body:             chunk.Body,
			BodyLines:        chunk.BodyLines,
			ObfuscatedName:   mappings.ObfuscatedClassName(chunk.ClassName),
			SourceFile:       chunk.SourceFile,
			LineStart:        chunk.LineStart,
			LineEnd:          chunk.LineEnd,
			MinecraftVersion: opts.Version,
			Source:           SourceName,
			AuthorityTier:    schema.TierPrimary,
			LocalOnly:        true,
		})
	}

	progress("writing FTS5 index " + dbPath)
	if err := writeIndex(ctx, dbPath, opts.Version, rows); err != nil {
		return nil, err
	}

	result.Classes = len(classes)
	result.Chunks = len(chunks)
	result.Rows = len(rows)
	progress(fmt.Sprintf("indexed %d chunk(s) from %d class(es)", result.Chunks, result.Classes))
	return result, nil
}

// ensureArtifact downloads one artifact unless the file on disk already matches
// the published SHA-1.
func ensureArtifact(ctx context.Context, fetcher *Fetcher, dl Download, dest string, progress func(string), label string) (bool, error) {
	matches, err := VerifyFileSHA1(dest, dl.SHA1)
	if err != nil {
		return false, err
	}
	if matches {
		progress(fmt.Sprintf("%s already present at %s", label, dest))
		return false, nil
	}
	progress(fmt.Sprintf("downloading %s from %s", label, dl.URL))
	if _, err := fetcher.Download(ctx, dl, dest); err != nil {
		return false, err
	}
	return true, nil
}

// writeIndex replaces the rows of one version in the local-src pack.
func writeIndex(ctx context.Context, dbPath, version string, rows []schema.VanillaSource) error {
	d, err := db.OpenReadWrite(dbPath)
	if err != nil {
		return fmt.Errorf("vanilla: open index %q: %w", dbPath, err)
	}
	defer func() { _ = d.Close() }()

	packMeta := schema.NewPackMetadata(schema.PackVanillaSrc, version, version)
	packMeta.Generator = "mc-spec index-vanilla"
	packMeta.Source = SourceName
	packMeta.LocalOnly = true
	if err := d.SetPackMetadata(ctx, packMeta); err != nil {
		return fmt.Errorf("vanilla: write pack metadata: %w", err)
	}
	if _, err := d.SQL().ExecContext(ctx,
		"DELETE FROM "+schema.TableVanillaSource+" WHERE minecraft_version = ?", version); err != nil {
		return fmt.Errorf("vanilla: clear previous rows: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	if err := d.UpsertVanillaSources(ctx, rows); err != nil {
		return fmt.Errorf("vanilla: write rows: %w", err)
	}
	return nil
}
