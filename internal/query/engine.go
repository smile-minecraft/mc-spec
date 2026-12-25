// Package query is the single two stage query engine shared by the mc-spec
// CLI and the mc-spec MCP server.
//
// Every lookup follows the same contract:
//
//   - Stage one (lookup) returns a compact, Top-K summary ranked by SQLite FTS5
//     BM25. Summaries never carry a full body, which keeps the context budget
//     of an agent bounded.
//   - Stage two (drill-down) returns one record on demand, always capped by the
//     read budget (schema.DefaultMaxReadLines, 120 lines by default).
//
// Every response carries the authority tier of the pack it came from together
// with its provenance and license, so a caller can never mistake secondary wiki
// or vendor documentation for authoritative generated game data.
package query

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/docs"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	"github.com/smile-minecraft/mc-spec/internal/wiki"
)

// Search limits shared by every lookup.
const (
	// DefaultLimit is the Top-K size used when a caller passes no limit.
	DefaultLimit = 10
	// MaxLimit caps the number of summaries a single lookup may return.
	MaxLimit = 100
)

// Errors returned by the engine.
var (
	// ErrPackUnavailable is returned when the pack a lookup needs has not been
	// synced (or built) yet.
	ErrPackUnavailable = errors.New("query: knowledge pack is not available")
	// ErrEmptyQuery is returned when a lookup has no searchable input.
	ErrEmptyQuery = errors.New("query: empty query")
	// ErrInvalidOption is returned for an unusable option value.
	ErrInvalidOption = errors.New("query: invalid option")
)

// Options configures one engine.
type Options struct {
	// CacheRoot overrides the cache root. The default cache root is used when
	// both CacheRoot and Cache are empty.
	CacheRoot string
	// Cache overrides the cache handle.
	Cache *cache.Cache
	// Version is the Minecraft version every lookup targets. It defaults to
	// the version recorded in the local manifest.
	Version string
	// CorePath, WikiPath, DocsPath and VanillaPath override the pack locations
	// resolved from the local manifest.
	CorePath    string
	WikiPath    string
	DocsPath    string
	VanillaPath string
	// MaxReadLines overrides the drill-down budget. The default is
	// schema.DefaultMaxReadLines (120 lines).
	MaxReadLines int
}

// Engine is a read-only handle on every knowledge pack of one version.
type Engine struct {
	cache    *cache.Cache
	manifest *schema.Manifest
	version  string

	maxReadLines int
	paths        map[schema.PackKind]string

	mu         sync.Mutex
	core       *db.DB
	coreMeta   schema.PackMetadata
	wikiHandle *wiki.Store
	docsHandle *docs.Index
}

// Open resolves the packs of the requested version and returns an engine. Packs
// that are missing stay unavailable and only fail the lookup that needs them,
// so a partial cache still answers the lookups it can.
func Open(opts Options) (*Engine, error) {
	engine := &Engine{
		paths:        make(map[schema.PackKind]string, 4),
		maxReadLines: opts.MaxReadLines,
	}

	switch {
	case opts.Cache != nil:
		engine.cache = opts.Cache
	case strings.TrimSpace(opts.CacheRoot) != "":
		handle, err := cache.New(opts.CacheRoot)
		if err != nil {
			return nil, err
		}
		engine.cache = handle
	default:
		handle, err := cache.Open()
		if err != nil {
			return nil, err
		}
		engine.cache = handle
	}

	manifest, err := engine.cache.LoadManifest()
	switch {
	case err == nil:
		engine.manifest = manifest
	case errors.Is(err, cache.ErrManifestNotFound):
		engine.manifest = nil
	default:
		return nil, err
	}

	engine.version = strings.TrimSpace(opts.Version)
	if engine.version == "" && engine.manifest != nil {
		engine.version = strings.TrimSpace(engine.manifest.MinecraftVersion)
	}

	for kind, path := range map[schema.PackKind]string{
		schema.PackCore:       opts.CorePath,
		schema.PackWiki:       opts.WikiPath,
		schema.PackDocs:       opts.DocsPath,
		schema.PackVanillaSrc: opts.VanillaPath,
	} {
		if trimmed := strings.TrimSpace(path); trimmed != "" {
			engine.paths[kind] = trimmed
		}
	}

	for _, kind := range []schema.PackKind{schema.PackCore, schema.PackWiki, schema.PackDocs} {
		if _, ok := engine.paths[kind]; ok {
			continue
		}
		if path, ok := engine.manifestPath(kind); ok {
			engine.paths[kind] = path
		}
	}

	if _, ok := engine.paths[schema.PackVanillaSrc]; !ok && engine.version != "" {
		if path, err := engine.cache.LocalSrcPath(engine.version); err == nil && fileExists(path) {
			engine.paths[schema.PackVanillaSrc] = path
		}
	}

	return engine, nil
}

// Close releases every pack handle the engine opened.
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var firstErr error
	for _, err := range []error{closeDB(e.core), closeWiki(e.wikiHandle), closeDocs(e.docsHandle)} {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	e.core, e.wikiHandle, e.docsHandle = nil, nil, nil
	return firstErr
}

// Cache returns the cache handle the engine resolves packs from.
func (e *Engine) Cache() *cache.Cache { return e.cache }

// Version returns the Minecraft version every lookup targets.
func (e *Engine) Version() string { return e.version }

// MaxReadLines returns the hard drill-down ceiling of the engine.
func (e *Engine) MaxReadLines() int {
	if e.maxReadLines > 0 {
		return e.maxReadLines
	}
	return schema.DefaultMaxReadLines
}

// Available reports whether the pack of kind is present on disk.
func (e *Engine) Available(kind schema.PackKind) bool {
	_, ok := e.paths[kind]
	return ok
}

// PackPath returns the resolved path of the pack of kind.
func (e *Engine) PackPath(kind schema.PackKind) (string, error) {
	path, ok := e.paths[kind]
	if !ok || strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("%w: %s", ErrPackUnavailable, kind)
	}
	return path, nil
}

// clampLines turns a requested drill-down budget into an effective one. A
// non-positive request selects the engine ceiling and a request above it is
// clamped down, so a single read can never blow the context budget.
func (e *Engine) clampLines(requested int) int {
	ceiling := e.MaxReadLines()
	if requested <= 0 || requested > ceiling {
		return ceiling
	}
	return requested
}

// clampLimit normalises a Top-K request.
func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultLimit
	case limit > MaxLimit:
		return MaxLimit
	default:
		return limit
	}
}

// versionOf resolves the version a lookup targets.
func (e *Engine) versionOf(requested string) string {
	if trimmed := strings.TrimSpace(requested); trimmed != "" {
		return trimmed
	}
	return e.version
}

// manifestPath resolves the pack of kind from the local manifest, preferring
// the artifact of the engine version.
func (e *Engine) manifestPath(kind schema.PackKind) (string, bool) {
	if e.manifest == nil {
		return "", false
	}
	var fallback *schema.PackArtifact
	for i := range e.manifest.Packs {
		artifact := &e.manifest.Packs[i]
		if artifact.Kind != kind {
			continue
		}
		if strings.EqualFold(artifact.MinecraftVersion, e.version) {
			if path, ok := e.resolveArtifact(*artifact); ok {
				return path, true
			}
		}
		if fallback == nil {
			fallback = artifact
		}
	}
	if fallback != nil {
		return e.resolveArtifact(*fallback)
	}
	return "", false
}

// resolveArtifact turns a manifest artifact into an existing local path.
func (e *Engine) resolveArtifact(artifact schema.PackArtifact) (string, bool) {
	path, err := e.cache.Resolve(artifact.Path)
	if err != nil || !fileExists(path) {
		return "", false
	}
	return path, true
}

// coreDB lazily opens the core pack.
func (e *Engine) coreDB() (*db.DB, schema.PackMetadata, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.core != nil {
		return e.core, e.coreMeta, nil
	}
	path, err := e.PackPath(schema.PackCore)
	if err != nil {
		return nil, schema.PackMetadata{}, err
	}
	handle, err := db.OpenReadOnly(path)
	if err != nil {
		return nil, schema.PackMetadata{}, err
	}
	meta, err := handle.PackMetadata(context.Background())
	if err != nil && !errors.Is(err, db.ErrNoPackMetadata) {
		_ = handle.Close()
		return nil, schema.PackMetadata{}, err
	}
	e.core = handle
	e.coreMeta = meta
	return e.core, e.coreMeta, nil
}

// wikiStore lazily opens the wiki pack.
func (e *Engine) wikiStore() (*wiki.Store, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.wikiHandle != nil {
		return e.wikiHandle, nil
	}
	path, err := e.PackPath(schema.PackWiki)
	if err != nil {
		return nil, err
	}
	store, err := wiki.Open(path)
	if err != nil {
		return nil, err
	}
	e.wikiHandle = store
	return e.wikiHandle, nil
}

// docsIndex lazily opens the docs pack.
func (e *Engine) docsIndex() (*docs.Index, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.docsHandle != nil {
		return e.docsHandle, nil
	}
	path, err := e.PackPath(schema.PackDocs)
	if err != nil {
		return nil, err
	}
	index, err := docs.Open(path)
	if err != nil {
		return nil, err
	}
	e.docsHandle = index
	return e.docsHandle, nil
}

// coreAuthority returns the authority metadata of the core pack.
func coreAuthority(meta schema.PackMetadata) schema.AuthorityMetadata {
	authority := meta.Authority()
	if authority.Tier == "" {
		authority.Tier = schema.TierPrimary
	}
	if authority.PackKind == "" {
		authority.PackKind = schema.PackCore
	}
	if authority.License == "" {
		authority.License = schema.LicenseMIT
	}
	return authority
}

// versionNotice explains that a pack only holds one version when the caller
// asked for another one.
func versionNotice(packVersion, requested string) string {
	if packVersion == "" || requested == "" || strings.EqualFold(packVersion, requested) {
		return ""
	}
	return fmt.Sprintf("this pack only holds %s data; %s returned no rows", packVersion, requested)
}

// fileExists reports whether path is an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// closeDB closes a core handle when it is open.
func closeDB(handle *db.DB) error {
	if handle == nil {
		return nil
	}
	return handle.Close()
}

// closeWiki closes a wiki store when it is open.
func closeWiki(store *wiki.Store) error {
	if store == nil {
		return nil
	}
	return store.Close()
}

// closeDocs closes a docs index when it is open.
func closeDocs(index *docs.Index) error {
	if index == nil {
		return nil
	}
	return index.Close()
}
