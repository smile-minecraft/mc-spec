package vanilla

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cache"
)

// tempCache points the cache at a fresh directory outside the repository and
// returns the handle together with its root.
func tempCache(t *testing.T) (*cache.Cache, string) {
	t.Helper()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if inside, err := cache.InsideGitRepo(root); err == nil && inside {
		// Some sandboxes mount the workspace as TMPDIR, which puts every
		// temporary directory inside a checkout. The git containment rule is
		// still covered by TestGuardOutputDirRejectsRepositoryPath and
		// TestIndexVanillaRefusesRepositoryCache, which use the real probe.
		relaxRepoProbe(t)
	}
	t.Setenv(cache.EnvCacheDir, root)
	c, err := cache.Open()
	if err != nil {
		t.Fatalf("cache.Open() = %v", err)
	}
	if err := c.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout() = %v", err)
	}
	return c, root
}

// relaxRepoProbe disables the git containment probe for the duration of a test.
func relaxRepoProbe(t *testing.T) {
	t.Helper()
	previous := repoProbe
	repoProbe = func(string) (bool, error) { return false, nil }
	t.Cleanup(func() { repoProbe = previous })
}

// useRealRepoProbe restores the real git containment probe for the duration of
// a test.
func useRealRepoProbe(t *testing.T) {
	t.Helper()
	previous := repoProbe
	repoProbe = cache.InsideGitRepo
	t.Cleanup(func() { repoProbe = previous })
}

// TestGuardOutputDirAcceptsLocalSrc asserts the cache local-src tree is the one
// place decompiled output may be written to.
func TestGuardOutputDirAcceptsLocalSrc(t *testing.T) {
	c, _ := tempCache(t)

	for _, dir := range []string{
		c.LocalSrcDir(),
		filepath.Join(c.LocalSrcDir(), "1.21.4"),
		filepath.Join(c.LocalSrcDir(), "1.21.4", "src"),
		filepath.Join(c.LocalSrcDir(), "1.21.4.db"),
	} {
		got, err := GuardOutputDir(dir)
		if err != nil {
			t.Fatalf("GuardOutputDir(%q) = %v", dir, err)
		}
		if got == "" {
			t.Fatalf("GuardOutputDir(%q) returned an empty path", dir)
		}
	}
}

// TestGuardOutputDirRejectsOutsideCache asserts a path outside local-src is
// refused, including the cache root itself.
func TestGuardOutputDirRejectsOutsideCache(t *testing.T) {
	_, root := tempCache(t)

	for _, dir := range []string{
		"",
		root,
		filepath.Join(root, "packs"),
		filepath.Join(root, "local-src-other"),
		t.TempDir(),
	} {
		if _, err := GuardOutputDir(dir); !errors.Is(err, ErrUnsafeOutputDir) {
			t.Fatalf("GuardOutputDir(%q) = %v, want ErrUnsafeOutputDir", dir, err)
		}
	}
}

// TestGuardOutputDirRejectsRepositoryPath asserts that a cache configured
// inside a Git working tree is refused, which is the case that would leak
// decompiled sources into a checkout.
func TestGuardOutputDirRejectsRepositoryPath(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	cacheRoot := filepath.Join(repo, "cache")
	t.Setenv(cache.EnvCacheDir, cacheRoot)
	c, err := cache.Open()
	if err != nil {
		t.Fatalf("cache.Open() = %v", err)
	}
	if err := c.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout() = %v", err)
	}

	if _, err := GuardOutputDir(filepath.Join(c.LocalSrcDir(), "1.21.4")); !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("GuardOutputDir inside a repository = %v, want ErrPathInsideRepo", err)
	}
	if _, err := VersionDir(c, "1.21.4"); !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("VersionDir inside a repository = %v, want ErrPathInsideRepo", err)
	}
	if _, err := IndexPath(c, "1.21.4"); !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("IndexPath inside a repository = %v, want ErrPathInsideRepo", err)
	}
}

// TestGuardOutputDirRejectsSymlinkEscape asserts a symlink planted inside the
// cache cannot redirect a write into a repository.
func TestGuardOutputDirRejectsSymlinkEscape(t *testing.T) {
	c, _ := tempCache(t)
	useRealRepoProbe(t)

	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	if err := os.Symlink(repo, filepath.Join(c.LocalSrcDir(), "escape")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	// The escape is refused by whichever rule fires first: a target outside the
	// cache fails containment, a target inside a checkout fails the repository
	// check. Both are hard failures and neither writes anything.
	_, err := GuardOutputDir(filepath.Join(c.LocalSrcDir(), "escape", "1.21.4"))
	if !errors.Is(err, ErrPathInsideRepo) && !errors.Is(err, ErrUnsafeOutputDir) {
		t.Fatalf("symlink into a repository = %v, want a containment error", err)
	}
	if entries, err := os.ReadDir(repo); err != nil || len(entries) != 1 {
		t.Fatalf("the repository directory was written to: entries=%v err=%v", entries, err)
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(c.LocalSrcDir(), "outside")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	if _, err := GuardOutputDir(filepath.Join(c.LocalSrcDir(), "outside", "1.21.4")); !errors.Is(err, ErrUnsafeOutputDir) {
		t.Fatalf("symlink outside the cache = %v, want ErrUnsafeOutputDir", err)
	}
}

// TestVersionDirRejectsInvalidVersion asserts a version that could traverse the
// filesystem is refused before any path is built.
func TestVersionDirRejectsInvalidVersion(t *testing.T) {
	c, _ := tempCache(t)

	for _, version := range []string{"", "..", "../../etc", "1.21/4", "1.21.4\x00", "a b"} {
		if _, err := VersionDir(c, version); !errors.Is(err, ErrInvalidVersion) {
			t.Fatalf("VersionDir(%q) = %v, want ErrInvalidVersion", version, err)
		}
		if _, err := IndexPath(c, version); !errors.Is(err, ErrInvalidVersion) {
			t.Fatalf("IndexPath(%q) = %v, want ErrInvalidVersion", version, err)
		}
	}
}

// TestVersionDirAndIndexPathLayout asserts the local-src layout the indexer
// relies on.
func TestVersionDirAndIndexPathLayout(t *testing.T) {
	c, _ := tempCache(t)

	dir, err := VersionDir(c, "1.21.4")
	if err != nil {
		t.Fatalf("VersionDir() = %v", err)
	}
	if want := filepath.Join(c.LocalSrcDir(), "1.21.4"); dir != want {
		t.Fatalf("VersionDir() = %q, want %q", dir, want)
	}
	path, err := IndexPath(c, "1.21.4")
	if err != nil {
		t.Fatalf("IndexPath() = %v", err)
	}
	if want := filepath.Join(c.LocalSrcDir(), "1.21.4.db"); path != want {
		t.Fatalf("IndexPath() = %q, want %q", path, want)
	}
}

// TestEnsureDirCreatesOnlyInsideCache asserts ensureDir refuses an unsafe
// target and does not create it.
func TestEnsureDirCreatesOnlyInsideCache(t *testing.T) {
	c, root := tempCache(t)

	unsafe := filepath.Join(root, "packs", "nested")
	if _, err := ensureDir(c, unsafe); !errors.Is(err, ErrUnsafeOutputDir) {
		t.Fatalf("ensureDir(%q) = %v, want ErrUnsafeOutputDir", unsafe, err)
	}
	if _, err := os.Stat(unsafe); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ensureDir created an unsafe directory: %v", err)
	}

	safe := filepath.Join(c.LocalSrcDir(), "1.21.4", "src")
	if _, err := ensureDir(c, safe); err != nil {
		t.Fatalf("ensureDir(%q) = %v", safe, err)
	}
	if info, err := os.Stat(safe); err != nil || !info.IsDir() {
		t.Fatalf("ensureDir did not create %q: %v", safe, err)
	}
}

// TestAssertOutsideWorkingDir asserts the working directory guard itself.
func TestAssertOutsideWorkingDir(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() = %v", err)
	}
	if err := assertOutsideWorkingDir(wd); !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("assertOutsideWorkingDir(cwd) = %v, want ErrPathInsideRepo", err)
	}
	if err := assertOutsideWorkingDir(filepath.Join(wd, "nested", "path")); !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("assertOutsideWorkingDir(cwd/nested) = %v, want ErrPathInsideRepo", err)
	}
	if err := assertOutsideWorkingDir(t.TempDir()); err != nil {
		t.Fatalf("assertOutsideWorkingDir(temp) = %v, want nil", err)
	}
}

// TestWithin asserts the containment helper never treats a sibling with a
// shared prefix as inside.
func TestWithin(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "cache", "local-src")
	cases := []struct {
		target string
		want   bool
	}{
		{root, true},
		{filepath.Join(root, "1.21.4"), true},
		{filepath.Join(root, "1.21.4", "src"), true},
		{filepath.Join(string(filepath.Separator), "cache", "local-src-other"), false},
		{filepath.Join(string(filepath.Separator), "cache"), false},
		{filepath.Join(string(filepath.Separator), "tmp"), false},
	}
	for _, tc := range cases {
		if got := within(root, tc.target); got != tc.want {
			t.Fatalf("within(%q, %q) = %v, want %v", root, tc.target, got, tc.want)
		}
	}
}
