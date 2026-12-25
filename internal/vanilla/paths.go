// Package vanilla implements the strictly local decompilation index.
//
// The index is opt-in and never distributable: the decompiled sources, the
// official mappings and the FTS5 database are written below
// <cache>/local-src/ and nowhere else. Every entry point that creates, writes
// or decompiles anything runs the same guard first, which refuses a target that
// escapes the local-src cache, that lives inside a Git working tree or that
// lives inside the project working directory. AuditNoLeak exists so CI and the
// packaging step can prove the repository stayed clean.
package vanilla

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/cache"
)

// Errors returned by this package.
var (
	// ErrUnsafeOutputDir is returned when a target path is not inside the
	// local-src cache directory.
	ErrUnsafeOutputDir = errors.New("vanilla: output path is outside the local-src cache")
	// ErrPathInsideRepo is returned when a target path lives inside a Git
	// working tree or inside the project working directory.
	ErrPathInsideRepo = errors.New("vanilla: output path is inside a Git repository")
	// ErrInvalidVersion is returned for a version that cannot be used as a path
	// segment.
	ErrInvalidVersion = errors.New("vanilla: invalid Minecraft version")
)

// GuardOutputDir validates that dir is a safe destination for decompiled
// output and returns its symlink resolved absolute form.
//
// It refuses, in this order: an empty path, a path outside
// <cache>/local-src, a path inside a Git working tree and a path inside the
// project working directory. Because symlinks are resolved before the checks, a
// symlink planted inside the cache cannot redirect a write into a repository.
func GuardOutputDir(dir string) (string, error) {
	c, err := cache.Open()
	if err != nil {
		return "", err
	}
	return guardOutputDir(c, dir)
}

// guardOutputDir is GuardOutputDir against an explicit cache handle.
func guardOutputDir(c *cache.Cache, dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("%w: empty path", ErrUnsafeOutputDir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("vanilla: resolve %q: %w", dir, err)
	}
	resolved, err := realPath(abs)
	if err != nil {
		return "", err
	}

	root, err := realPath(c.LocalSrcDir())
	if err != nil {
		return "", err
	}
	if !within(root, resolved) {
		return "", fmt.Errorf("%w: %q", ErrUnsafeOutputDir, abs)
	}

	probePath := resolved
	if info, statErr := os.Stat(resolved); statErr == nil && !info.IsDir() {
		probePath = filepath.Dir(resolved)
	}
	inside, err := repoProbe(probePath)
	if err != nil {
		return "", err
	}
	if inside {
		return "", fmt.Errorf("%w: %q", ErrPathInsideRepo, abs)
	}
	if err := assertOutsideWorkingDir(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

// repoProbe reports whether a path lives inside a Git working tree. It is a
// variable so the test suite can exercise the cache layout in a sandbox whose
// temporary directory is mounted inside a checkout; production code never
// reassigns it and the containment rule itself is covered by an explicit test
// that restores the real probe.
var repoProbe = cache.InsideGitRepo

// assertOutsideWorkingDir refuses a path that lives inside the process working
// directory, so a misconfigured cache can never drop decompiled sources into a
// checkout even when that checkout is not a Git repository.
func assertOutsideWorkingDir(path string) error {
	wd, err := os.Getwd()
	if err != nil {
		// Without a working directory there is nothing to protect.
		return nil
	}
	resolved, err := realPath(wd)
	if err != nil {
		return nil
	}
	if within(resolved, path) {
		return fmt.Errorf("%w: %q is inside the working directory", ErrPathInsideRepo, path)
	}
	return nil
}

// LocalSrcRoot returns <cache>/local-src after validating it. The directory is
// not created here.
func LocalSrcRoot(c *cache.Cache) (string, error) {
	if c == nil {
		return "", fmt.Errorf("%w: nil cache", ErrUnsafeOutputDir)
	}
	return guardOutputDir(c, c.LocalSrcDir())
}

// VersionDir returns <cache>/local-src/<version>, the directory that holds the
// downloaded artifacts and the decompiled sources of one version.
func VersionDir(c *cache.Cache, version string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("%w: nil cache", ErrUnsafeOutputDir)
	}
	if !cache.IsValidSegment(version) {
		return "", fmt.Errorf("%w: %q", ErrInvalidVersion, version)
	}
	dir, err := cache.SafeJoin(c.Root(), cache.LocalSrcDirName, version)
	if err != nil {
		return "", err
	}
	return guardOutputDir(c, dir)
}

// IndexPath returns <cache>/local-src/<version>.db after validating it.
func IndexPath(c *cache.Cache, version string) (string, error) {
	if c == nil {
		return "", fmt.Errorf("%w: nil cache", ErrUnsafeOutputDir)
	}
	if !cache.IsValidSegment(version) {
		return "", fmt.Errorf("%w: %q", ErrInvalidVersion, version)
	}
	path, err := c.LocalSrcPath(version)
	if err != nil {
		return "", err
	}
	return guardOutputDir(c, path)
}

// realPath resolves symlinks for the deepest existing ancestor of path and
// re-attaches the part that does not exist yet.
func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("vanilla: resolve %q: %w", path, err)
	}
	abs = filepath.Clean(abs)

	existing := abs
	tail := make([]string, 0, 4)
	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("vanilla: resolve %q: %w", path, err)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return abs, nil
		}
		tail = append([]string{filepath.Base(existing)}, tail...)
		existing = parent
	}
}

// within reports whether target is root itself or lives below it.
func within(root, target string) bool {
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

// ensureDir guards dir and only then creates it, so no directory is ever
// created at an unsafe location.
func ensureDir(c *cache.Cache, dir string) (string, error) {
	safe, err := guardOutputDir(c, dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(safe, 0o755); err != nil {
		return "", fmt.Errorf("vanilla: create %q: %w", safe, err)
	}
	return safe, nil
}
