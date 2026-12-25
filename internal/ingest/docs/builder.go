package docs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Errors returned by the build pipeline.
var (
	// ErrMissingVersion is returned when a build has no target version.
	ErrMissingVersion = errors.New("docs: missing minecraft version")
	// ErrMissingPackVersion is returned when a build has no pack version.
	ErrMissingPackVersion = errors.New("docs: missing pack version")
	// ErrMissingOutput is returned when a build has no output path.
	ErrMissingOutput = errors.New("docs: missing output path")
	// ErrNoSymbols is returned when a build is asked to package nothing.
	ErrNoSymbols = errors.New("docs: no symbols to build")
)

// BuildOptions configures one docs pack build.
type BuildOptions struct {
	// MinecraftVersion is the game version the pack targets.
	MinecraftVersion string
	// PackVersion identifies the pack revision, usually the upstream release.
	PackVersion string
	// OutputPath is the .db file to write.
	OutputPath string
	// GeneratedAt pins the pack timestamp. Leaving it zero uses the current
	// time; pinning it keeps two builds byte identical.
	GeneratedAt time.Time
	// Generator is recorded in the pack metadata.
	Generator string
	// MaxReadLines overrides the drill-down line budget of the pack.
	MaxReadLines int
}

// BuildResult reports what a build wrote.
type BuildResult struct {
	Path       string
	Symbols    int
	Deprecated int
	Modules    []Module
	SHA256     string
	SizeBytes  int64
	Metadata   schema.PackMetadata
	Artifact   schema.PackArtifact
}

// Build writes the docs knowledge pack. The symbols are normalised, sorted and
// deduplicated first, so two builds of the same input produce byte identical
// databases. The result carries the SHA-256 checksum of the finished file.
func Build(ctx context.Context, symbols []Symbol, opts BuildOptions) (BuildResult, error) {
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	if strings.TrimSpace(opts.MinecraftVersion) == "" {
		return BuildResult{}, ErrMissingVersion
	}
	if strings.TrimSpace(opts.PackVersion) == "" {
		return BuildResult{}, ErrMissingPackVersion
	}
	if strings.TrimSpace(opts.OutputPath) == "" {
		return BuildResult{}, ErrMissingOutput
	}

	prepared := prepareSymbols(symbols)
	if len(prepared) == 0 {
		return BuildResult{}, ErrNoSymbols
	}

	meta := schema.NewPackMetadata(schema.PackDocs, opts.MinecraftVersion, opts.PackVersion)
	meta.AuthorityTier = schema.TierSecondary
	meta.Generator = strings.TrimSpace(opts.Generator)
	if !opts.GeneratedAt.IsZero() {
		meta.GeneratedAt = opts.GeneratedAt.UTC()
	}
	if opts.MaxReadLines > 0 {
		meta.MaxReadLines = opts.MaxReadLines
	}
	meta.Normalize()
	if err := meta.Validate(); err != nil {
		return BuildResult{}, err
	}

	records := make([]schema.APISymbol, 0, len(prepared))
	modules := make(map[Module]struct{}, len(AllModules()))
	deprecated := 0
	for _, sym := range prepared {
		record, err := sym.record(meta)
		if err != nil {
			return BuildResult{}, err
		}
		if record.Deprecated {
			deprecated++
		}
		modules[sym.Module] = struct{}{}
		records = append(records, record)
	}

	abs, err := filepath.Abs(opts.OutputPath)
	if err != nil {
		return BuildResult{}, fmt.Errorf("docs: resolve %q: %w", opts.OutputPath, err)
	}
	if err := removeIfExists(abs); err != nil {
		return BuildResult{}, err
	}

	handle, err := db.OpenReadWrite(abs)
	if err != nil {
		return BuildResult{}, err
	}
	if err := handle.SetPackMetadata(ctx, meta); err != nil {
		handle.Close()
		return BuildResult{}, err
	}
	if err := handle.UpsertAPISymbols(ctx, records); err != nil {
		handle.Close()
		return BuildResult{}, err
	}
	if _, err := handle.SQL().ExecContext(ctx, "VACUUM"); err != nil {
		handle.Close()
		return BuildResult{}, fmt.Errorf("docs: vacuum pack: %w", err)
	}
	if err := handle.Close(); err != nil {
		return BuildResult{}, fmt.Errorf("docs: close pack: %w", err)
	}

	checksum, err := cache.HashFile(abs)
	if err != nil {
		return BuildResult{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return BuildResult{}, fmt.Errorf("docs: stat pack: %w", err)
	}

	artifact := schema.PackArtifact{
		Kind:             schema.PackDocs,
		MinecraftVersion: meta.MinecraftVersion,
		PackVersion:      meta.PackVersion,
		Path:             abs,
		SHA256:           checksum,
		SizeBytes:        info.Size(),
		License:          meta.License,
		Source:           meta.Source,
		AuthorityTier:    meta.AuthorityTier,
		GeneratedAt:      meta.GeneratedAt,
	}
	artifact.Normalize()
	if err := artifact.Validate(); err != nil {
		return BuildResult{}, err
	}

	return BuildResult{
		Path:       abs,
		Symbols:    len(records),
		Deprecated: deprecated,
		Modules:    sortedModules(modules),
		SHA256:     checksum,
		SizeBytes:  info.Size(),
		Metadata:   meta,
		Artifact:   artifact,
	}, nil
}

// prepareSymbols normalises, sorts and deduplicates the symbols of a build.
func prepareSymbols(symbols []Symbol) []Symbol {
	out := make([]Symbol, 0, len(symbols))
	for _, sym := range symbols {
		sym.normalize()
		out = append(out, sym)
	}
	return DedupeSymbols(out)
}

// record converts one symbol into an api_symbols row. The compact summary and
// the full documentation body stay in separate columns.
func (s Symbol) record(meta schema.PackMetadata) (schema.APISymbol, error) {
	params := s.Parameters
	if params == nil {
		params = []Parameter{}
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return schema.APISymbol{}, fmt.Errorf("docs: encode parameters of %q: %w", s.Signature, err)
	}
	record := schema.APISymbol{
		Core:             string(s.Module),
		CoreVersion:      s.CoreVersion,
		Kind:             s.Kind,
		Package:          s.Package,
		Owner:            s.Owner,
		Name:             s.Name,
		Signature:        s.Signature,
		ReturnType:       s.ReturnType,
		ParametersJSON:   string(encoded),
		DocSummary:       s.Summary,
		DocBody:          s.Body,
		Deprecated:       s.Deprecated,
		DeprecatedSince:  s.DeprecatedSince,
		Replacement:      s.Replacement,
		MinecraftVersion: meta.MinecraftVersion,
		Source:           meta.Source,
		AuthorityTier:    schema.TierSecondary,
		SourceURL:        s.SourceURL,
		License:          meta.License,
	}
	record.ApplyDefaults(meta)
	return record, nil
}

// sortedModules returns the modules present in a build in a stable order.
func sortedModules(set map[Module]struct{}) []Module {
	out := make([]Module, 0, len(set))
	for _, module := range AllModules() {
		if _, ok := set[module]; ok {
			out = append(out, module)
		}
	}
	return out
}

// removeIfExists deletes a previous pack file and any SQLite journal left
// behind by an interrupted build.
func removeIfExists(path string) error {
	for _, candidate := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("docs: remove stale pack file %q: %w", candidate, err)
		}
	}
	return nil
}

// CollectOptions configures CollectDir.
type CollectOptions struct {
	// Module is the ecosystem every file in the directory belongs to.
	Module Module
	// CoreVersion is the upstream release the directory was taken from.
	CoreVersion string
	// BaseURL, when set, is joined with each relative path to build the
	// canonical source URL of the page.
	BaseURL string
}

// CollectDir walks one documentation directory and parses every supported file
// in lexical order. Files with an unknown extension are skipped; a parse error
// aborts the walk so a partial pack is never built by accident.
func CollectDir(ctx context.Context, root string, opts CollectOptions) ([]Symbol, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("docs: empty source directory")
	}
	var out []Symbol
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		format := InferFormat(path)
		if format == "" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("docs: read %q: %w", path, err)
		}
		source := Source{
			Path:        path,
			Module:      opts.Module,
			CoreVersion: opts.CoreVersion,
			Format:      format,
			Content:     content,
		}
		if opts.BaseURL != "" {
			if rel, err := filepath.Rel(root, path); err == nil {
				source.SourceURL = strings.TrimSuffix(opts.BaseURL, "/") + "/" + filepath.ToSlash(rel)
			}
		}
		symbols, err := Parse(source)
		if err != nil {
			return err
		}
		out = append(out, symbols...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
