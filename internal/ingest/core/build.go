package core

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Defaults used when a caller leaves a field of Options empty.
const (
	// DefaultPackVersion is the pack revision recorded when none is given.
	DefaultPackVersion = "1.0.0"
	// DefaultGenerator identifies the builder in pack_meta and manifest.json.
	DefaultGenerator = "mc-spec-builder"
	// EnvSourceDateEpoch is the reproducible build timestamp variable honoured
	// when no explicit timestamp is supplied.
	EnvSourceDateEpoch = "SOURCE_DATE_EPOCH"
	// ManifestFileName is the manifest written next to the built database.
	ManifestFileName = "manifest.json"
)

// versionSegmentPattern accepts the version strings that may appear in a file
// name: they must not contain a path separator or start with a dot.
var versionSegmentPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]*$`)

// Errors returned by the builder.
var (
	// ErrInvalidOptions is returned when Options is incomplete.
	ErrInvalidOptions = errors.New("core: invalid build options")
	// ErrInvalidVersion is returned when a version cannot be used as a file
	// name segment.
	ErrInvalidVersion = errors.New("core: invalid version segment")
)

// Options describes one core pack build.
type Options struct {
	// MinecraftVersion is the version the reports were generated for. It
	// names the built database (<version>.db).
	MinecraftVersion string
	// PackVersion is the pack revision stored in pack_meta.
	PackVersion string
	// ReportsDir is a Mojang Data Generator reports/ directory.
	ReportsDir string
	// ConstraintsDir is the curated constraint rule library (data/constraints).
	ConstraintsDir string
	// PacketSchemas lists optional packet field schema files or directories.
	PacketSchemas []string
	// OutDir receives the database, its checksum files and manifest.json.
	OutDir string
	// Gzip additionally writes a deterministic <version>.db.gz.
	Gzip bool
	// GeneratedAt pins the pack timestamp. A zero value falls back to
	// SOURCE_DATE_EPOCH and finally to the wall clock.
	GeneratedAt time.Time
	// Generator names the tool recorded in pack_meta and manifest.json.
	Generator string
}

// normalize validates opts and fills every derivable default.
func (o *Options) normalize() error {
	o.MinecraftVersion = strings.TrimSpace(o.MinecraftVersion)
	if o.MinecraftVersion == "" {
		return fmt.Errorf("%w: minecraft version is required", ErrInvalidOptions)
	}
	if !versionSegmentPattern.MatchString(o.MinecraftVersion) {
		return fmt.Errorf("%w: %q", ErrInvalidVersion, o.MinecraftVersion)
	}
	if strings.TrimSpace(o.PackVersion) == "" {
		o.PackVersion = DefaultPackVersion
	}
	if !versionSegmentPattern.MatchString(o.PackVersion) {
		return fmt.Errorf("%w: %q", ErrInvalidVersion, o.PackVersion)
	}
	if strings.TrimSpace(o.ReportsDir) == "" {
		return fmt.Errorf("%w: reports directory is required", ErrInvalidOptions)
	}
	if strings.TrimSpace(o.ConstraintsDir) == "" {
		return fmt.Errorf("%w: constraints directory is required", ErrInvalidOptions)
	}
	if strings.TrimSpace(o.OutDir) == "" {
		return fmt.Errorf("%w: output directory is required", ErrInvalidOptions)
	}
	if strings.TrimSpace(o.Generator) == "" {
		o.Generator = DefaultGenerator
	}
	if o.GeneratedAt.IsZero() {
		o.GeneratedAt = sourceDateEpoch()
	}
	if o.GeneratedAt.IsZero() {
		o.GeneratedAt = time.Now().UTC().Truncate(time.Second)
	}
	o.GeneratedAt = o.GeneratedAt.UTC()
	return nil
}

// sourceDateEpoch reads the reproducible build timestamp from the environment.
func sourceDateEpoch() time.Time {
	raw := strings.TrimSpace(os.Getenv(EnvSourceDateEpoch))
	if raw == "" {
		return time.Time{}
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

// Artifact describes one file produced by a build.
type Artifact struct {
	// Path is the absolute path of the produced file.
	Path string `json:"path"`
	// Kind is "db" or "db.gz".
	Kind string `json:"kind"`
	// SHA256 is the lowercase hexadecimal digest of the file.
	SHA256 string `json:"sha256"`
	// SizeBytes is the size of the file in bytes.
	SizeBytes int64 `json:"size_bytes"`
}

// Result reports what a build produced.
type Result struct {
	MinecraftVersion    string     `json:"minecraft_version"`
	PackVersion         string     `json:"pack_version"`
	DatabasePath        string     `json:"database_path"`
	DatabaseSHA256      string     `json:"database_sha256"`
	DatabaseSizeBytes   int64      `json:"database_size_bytes"`
	CompressedPath      string     `json:"compressed_path,omitempty"`
	CompressedSHA256    string     `json:"compressed_sha256,omitempty"`
	CompressedSizeBytes int64      `json:"compressed_size_bytes,omitempty"`
	ManifestPath        string     `json:"manifest_path"`
	ChecksumPaths       []string   `json:"checksum_paths"`
	Artifacts           []Artifact `json:"artifacts"`
	Counts              Counts     `json:"counts"`
}

// Build loads every core input and writes the knowledge pack described by opts.
func Build(ctx context.Context, opts Options) (Result, error) {
	if err := opts.normalize(); err != nil {
		return Result{}, err
	}
	ds, err := Load(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	return Write(ctx, ds, opts)
}

// Write stores an already loaded dataset as a deterministic SQLite pack. It
// writes the database to a temporary file in the output directory, vacuums it,
// renames it into place and finally derives the checksum files and the
// manifest from the file that is actually on disk.
func Write(ctx context.Context, ds Dataset, opts Options) (Result, error) {
	if err := opts.normalize(); err != nil {
		return Result{}, err
	}
	if err := ds.Validate(); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("core: create output directory %q: %w", opts.OutDir, err)
	}

	dbName := opts.MinecraftVersion + ".db"
	finalPath := filepath.Join(opts.OutDir, dbName)
	tmpPath := filepath.Join(opts.OutDir, ".tmp-"+dbName)
	if err := os.Remove(tmpPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("core: clear temporary database %q: %w", tmpPath, err)
	}

	if err := writeDatabase(ctx, tmpPath, ds, opts); err != nil {
		_ = os.Remove(tmpPath)
		return Result{}, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return Result{}, fmt.Errorf("core: move database into place: %w", err)
	}

	result := Result{
		MinecraftVersion: opts.MinecraftVersion,
		PackVersion:      opts.PackVersion,
		DatabasePath:     finalPath,
		Counts:           ds.Counts,
		ManifestPath:     filepath.Join(opts.OutDir, ManifestFileName),
		ChecksumPaths:    []string{},
		Artifacts:        []Artifact{},
	}

	dbArtifact, err := recordArtifact(finalPath, "db")
	if err != nil {
		return Result{}, err
	}
	result.DatabaseSHA256 = dbArtifact.SHA256
	result.DatabaseSizeBytes = dbArtifact.SizeBytes
	result.Artifacts = append(result.Artifacts, dbArtifact)
	checksumPath, err := writeChecksumFile(finalPath, dbArtifact.SHA256)
	if err != nil {
		return Result{}, err
	}
	result.ChecksumPaths = append(result.ChecksumPaths, checksumPath)

	manifestArtifact := schema.PackArtifact{
		Kind:             schema.PackCore,
		MinecraftVersion: opts.MinecraftVersion,
		PackVersion:      opts.PackVersion,
		Path:             filepath.Base(finalPath),
		SHA256:           dbArtifact.SHA256,
		SizeBytes:        dbArtifact.SizeBytes,
		License:          schema.LicenseMIT,
		Source:           SourceDataGenerator,
		AuthorityTier:    schema.TierPrimary,
		GeneratedAt:      opts.GeneratedAt,
	}

	if opts.Gzip {
		gzPath := finalPath + ".gz"
		digest, size, err := gzipFile(finalPath, gzPath)
		if err != nil {
			return Result{}, err
		}
		result.CompressedPath = gzPath
		result.CompressedSHA256 = digest
		result.CompressedSizeBytes = size
		result.Artifacts = append(result.Artifacts, Artifact{Path: gzPath, Kind: "db.gz", SHA256: digest, SizeBytes: size})
		gzChecksum, err := writeChecksumFile(gzPath, digest)
		if err != nil {
			return Result{}, err
		}
		result.ChecksumPaths = append(result.ChecksumPaths, gzChecksum)
		// The compressed file is the distributable artifact, so the manifest
		// describes it rather than the uncompressed database.
		manifestArtifact.Path = filepath.Base(gzPath)
		manifestArtifact.SHA256 = digest
		manifestArtifact.SizeBytes = size
	}

	if err := writeManifest(result.ManifestPath, opts, manifestArtifact); err != nil {
		return Result{}, err
	}
	return result, nil
}

// writeDatabase creates the SQLite pack at path, fills it and vacuums it.
func writeDatabase(ctx context.Context, path string, ds Dataset, opts Options) error {
	handle, err := db.OpenReadWrite(path)
	if err != nil {
		return err
	}
	defer func() {
		_ = handle.Close()
	}()

	meta := schema.NewPackMetadata(schema.PackCore, opts.MinecraftVersion, opts.PackVersion)
	meta.AuthorityTier = schema.TierPrimary
	meta.GeneratedAt = opts.GeneratedAt
	meta.Generator = opts.Generator
	if err := handle.SetPackMetadata(ctx, meta); err != nil {
		return err
	}
	if err := handle.UpsertPackets(ctx, ds.Packets); err != nil {
		return err
	}
	if err := handle.UpsertRegistryEntries(ctx, ds.Registries); err != nil {
		return err
	}
	if err := handle.UpsertConstraints(ctx, ds.Constraints); err != nil {
		return err
	}
	// VACUUM cannot run inside a transaction and rewrites the file into its
	// smallest deterministic form.
	if _, err := handle.SQL().ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("core: vacuum %q: %w", path, err)
	}
	if err := handle.Close(); err != nil {
		return fmt.Errorf("core: close %q: %w", path, err)
	}
	// A leftover rollback journal would make the renamed file inconsistent.
	if err := os.Remove(path + "-journal"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("core: remove journal of %q: %w", path, err)
	}
	return nil
}

// recordArtifact hashes path and returns its artifact record.
func recordArtifact(path, kind string) (Artifact, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Artifact{}, fmt.Errorf("core: stat %q: %w", path, err)
	}
	digest, err := cache.HashFile(path)
	if err != nil {
		return Artifact{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Artifact{}, fmt.Errorf("core: resolve %q: %w", path, err)
	}
	return Artifact{Path: abs, Kind: kind, SHA256: digest, SizeBytes: info.Size()}, nil
}

// writeChecksumFile writes a sha256sum compatible "<digest>  <name>" file next
// to path and returns its own path.
func writeChecksumFile(path, digest string) (string, error) {
	if !schema.IsValidSHA256Hex(digest) {
		return "", fmt.Errorf("%w: %q", schema.ErrInvalidChecksum, digest)
	}
	target := path + ".sha256"
	line := fmt.Sprintf("%s  %s\n", digest, filepath.Base(path))
	if err := cache.WriteFileAtomic(target, []byte(line), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// gzipFile writes a deterministic gzip copy of src to dst and returns its
// digest and size. The gzip header carries no modification time and no file
// name, so two builds of the same database produce the same archive.
func gzipFile(src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, fmt.Errorf("core: open %q: %w", src, err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-gz-*")
	if err != nil {
		return "", 0, fmt.Errorf("core: create temporary gzip in %q: %w", filepath.Dir(dst), err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	writer, err := gzip.NewWriterLevel(tmp, gzip.BestCompression)
	if err != nil {
		cleanup()
		return "", 0, fmt.Errorf("core: create gzip writer: %w", err)
	}
	writer.Header.ModTime = time.Time{}
	writer.Header.Name = ""
	writer.Header.OS = 255

	if _, err := io.Copy(writer, in); err != nil {
		_ = writer.Close()
		cleanup()
		return "", 0, fmt.Errorf("core: compress %q: %w", src, err)
	}
	if err := writer.Close(); err != nil {
		cleanup()
		return "", 0, fmt.Errorf("core: finish gzip %q: %w", dst, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", 0, fmt.Errorf("core: sync %q: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("core: close %q: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("core: chmod %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("core: move gzip into place: %w", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		return "", 0, fmt.Errorf("core: stat %q: %w", dst, err)
	}
	digest, err := cache.HashFile(dst)
	if err != nil {
		return "", 0, err
	}
	return digest, info.Size(), nil
}

// writeManifest stores the pack manifest next to the built artifacts.
func writeManifest(path string, opts Options, artifact schema.PackArtifact) error {
	manifest := schema.NewManifest(opts.MinecraftVersion)
	manifest.GeneratedAt = opts.GeneratedAt
	manifest.Generator = opts.Generator
	manifest.Packs = []schema.PackArtifact{artifact}
	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("core: encode manifest: %w", err)
	}
	data = append(data, '\n')
	return cache.WriteFileAtomic(path, data, 0o644)
}
