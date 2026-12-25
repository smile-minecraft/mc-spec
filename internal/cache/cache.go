// Package cache manages the local mc-spec cache directory.
//
// The layout is:
//
//	<cache>/packs/<pack>/<version>.db   distributable knowledge packs
//	<cache>/local-src/<version>.db      strictly local decompiled vanilla index
//	<cache>/manifest.json               pack manifest with SHA-256 checksums
//
// The default root is ~/.cache/mc-spec and can be overridden with the
// MC_SPEC_CACHE_DIR environment variable, which is how tests stay hermetic.
package cache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Layout constants.
const (
	// EnvCacheDir overrides the cache root.
	EnvCacheDir = "MC_SPEC_CACHE_DIR"
	// EnvXDGCacheHome is honoured when MC_SPEC_CACHE_DIR is unset.
	EnvXDGCacheHome = "XDG_CACHE_HOME"
	// DefaultDirName is the directory name below the user cache directory.
	DefaultDirName = "mc-spec"
	// PacksDirName holds the distributable packs.
	PacksDirName = "packs"
	// LocalSrcDirName holds the strictly local decompiled vanilla index.
	LocalSrcDirName = "local-src"
	// ManifestFileName is the manifest file inside the cache root.
	ManifestFileName = "manifest.json"
)

// Errors returned by this package.
var (
	// ErrUnsafePath is returned when a path would escape its root or contains
	// an unusable segment.
	ErrUnsafePath = errors.New("cache: unsafe path")
	// ErrInvalidPackKind is returned for an unknown pack kind.
	ErrInvalidPackKind = errors.New("cache: invalid pack kind")
	// ErrInsideGitRepo is returned when a local-only path lives inside a Git
	// working tree and could therefore be committed by accident.
	ErrInsideGitRepo = errors.New("cache: path is inside a Git repository")
	// ErrManifestNotFound is returned when the cache has no manifest yet.
	ErrManifestNotFound = errors.New("cache: manifest not found")
	// ErrChecksumMismatch is returned when a file does not match its digest.
	ErrChecksumMismatch = errors.New("cache: checksum mismatch")
)

// segmentPattern accepts the identifiers used for pack kinds and versions:
// they must start with an alphanumeric character and may not contain a path
// separator.
var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// DefaultRoot resolves the cache root from the environment, falling back to
// ~/.cache/mc-spec.
func DefaultRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv(EnvCacheDir)); v != "" {
		return filepath.Abs(v)
	}
	if v := strings.TrimSpace(os.Getenv(EnvXDGCacheHome)); v != "" {
		return filepath.Abs(filepath.Join(v, DefaultDirName))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cache: resolve home directory: %w", err)
	}
	return filepath.Abs(filepath.Join(home, ".cache", DefaultDirName))
}

// Cache is a handle on one cache root.
type Cache struct {
	root string
}

// Open returns a handle on the default cache root.
func Open() (*Cache, error) {
	root, err := DefaultRoot()
	if err != nil {
		return nil, err
	}
	return New(root)
}

// New returns a handle on root, which is created on demand by EnsureLayout.
func New(root string) (*Cache, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: empty cache root", ErrUnsafePath)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("cache: resolve %q: %w", root, err)
	}
	return &Cache{root: filepath.Clean(abs)}, nil
}

// Root returns the absolute cache root.
func (c *Cache) Root() string { return c.root }

// PacksDir returns <root>/packs.
func (c *Cache) PacksDir() string { return filepath.Join(c.root, PacksDirName) }

// LocalSrcDir returns <root>/local-src, the strictly local decompiled index.
func (c *Cache) LocalSrcDir() string { return filepath.Join(c.root, LocalSrcDirName) }

// ManifestPath returns <root>/manifest.json.
func (c *Cache) ManifestPath() string { return filepath.Join(c.root, ManifestFileName) }

// EnsureLayout creates the cache root and its standard subdirectories.
func (c *Cache) EnsureLayout() error {
	for _, dir := range []string{c.root, c.PacksDir(), c.LocalSrcDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("cache: create %q: %w", dir, err)
		}
	}
	return nil
}

// PackDir returns <root>/packs/<kind>.
func (c *Cache) PackDir(kind schema.PackKind) (string, error) {
	if !kind.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidPackKind, kind)
	}
	return SafeJoin(c.root, PacksDirName, string(kind))
}

// PackPath returns <root>/packs/<kind>/<version>.db.
func (c *Cache) PackPath(kind schema.PackKind, version string) (string, error) {
	if !kind.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidPackKind, kind)
	}
	if !IsValidSegment(version) {
		return "", fmt.Errorf("%w: version %q", ErrUnsafePath, version)
	}
	return SafeJoin(c.root, PacksDirName, string(kind), version+".db")
}

// LocalSrcPath returns <root>/local-src/<version>.db, the strictly local
// decompiled vanilla index for one Minecraft version.
func (c *Cache) LocalSrcPath(version string) (string, error) {
	if !IsValidSegment(version) {
		return "", fmt.Errorf("%w: version %q", ErrUnsafePath, version)
	}
	return SafeJoin(c.root, LocalSrcDirName, version+".db")
}

// Contains reports whether path is inside the cache root.
func (c *Cache) Contains(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	return isWithin(c.root, abs)
}

// Resolve joins a relative artifact path from the manifest onto the cache root
// and refuses anything that would escape it.
func (c *Cache) Resolve(rel string) (string, error) {
	if rel == "" {
		return "", fmt.Errorf("%w: empty path", ErrUnsafePath)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: absolute path %q", ErrUnsafePath, rel)
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, rel)
	}
	target := filepath.Join(c.root, clean)
	if !isWithin(c.root, target) {
		return "", fmt.Errorf("%w: %q escapes %q", ErrUnsafePath, rel, c.root)
	}
	return target, nil
}

// IsValidSegment reports whether s is usable as a single path segment: a pack
// kind, a pack version or a file stem.
func IsValidSegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	if strings.Contains(s, "..") {
		return false
	}
	if strings.ContainsAny(s, "/\\\x00") {
		return false
	}
	return segmentPattern.MatchString(s)
}

// SafeJoin joins path segments below root and rejects every segment that could
// escape it. It is the only way this package builds filesystem paths from
// caller supplied values.
func SafeJoin(root string, segments ...string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("%w: empty root", ErrUnsafePath)
	}
	base, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("cache: resolve %q: %w", root, err)
	}
	base = filepath.Clean(base)

	joined := base
	for _, segment := range segments {
		if segment == "" {
			return "", fmt.Errorf("%w: empty segment", ErrUnsafePath)
		}
		if segment == "." || segment == ".." {
			return "", fmt.Errorf("%w: %q", ErrUnsafePath, segment)
		}
		if filepath.IsAbs(segment) {
			return "", fmt.Errorf("%w: absolute segment %q", ErrUnsafePath, segment)
		}
		if strings.ContainsAny(segment, "/\\\x00") || strings.Contains(segment, "..") {
			return "", fmt.Errorf("%w: segment %q", ErrUnsafePath, segment)
		}
		joined = filepath.Join(joined, segment)
	}

	if !isWithin(base, joined) {
		return "", fmt.Errorf("%w: %q escapes %q", ErrUnsafePath, joined, base)
	}
	return joined, nil
}

// isWithin reports whether target is root itself or lives below it.
func isWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

// InsideGitRepo reports whether path is inside a Git working tree, which is
// detected by walking up the directory tree looking for a .git entry.
func InsideGitRepo(path string) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, fmt.Errorf("cache: resolve %q: %w", path, err)
	}
	dir := filepath.Clean(abs)
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("cache: inspect %q: %w", dir, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false, nil
		}
		dir = parent
	}
}

// AssertOutsideGitRepo returns ErrInsideGitRepo when path lives inside a Git
// working tree. Local-only content such as the decompiled vanilla index must
// never sit in a repository, otherwise a single git add could leak it.
func AssertOutsideGitRepo(path string) error {
	inside, err := InsideGitRepo(path)
	if err != nil {
		return err
	}
	if inside {
		return fmt.Errorf("%w: %q", ErrInsideGitRepo, path)
	}
	return nil
}
