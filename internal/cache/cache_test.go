package cache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

func TestDefaultRootHonoursEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvCacheDir, dir)

	root, err := DefaultRoot()
	if err != nil {
		t.Fatalf("DefaultRoot() = %v", err)
	}
	if root != dir {
		t.Errorf("DefaultRoot() = %q, want %q", root, dir)
	}
	c, err := Open()
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	if c.Root() != dir {
		t.Errorf("Open().Root() = %q, want %q", c.Root(), dir)
	}
}

func TestDefaultRootFallsBackToUserCache(t *testing.T) {
	t.Setenv(EnvCacheDir, "")
	xdg := t.TempDir()
	t.Setenv(EnvXDGCacheHome, xdg)

	root, err := DefaultRoot()
	if err != nil {
		t.Fatalf("DefaultRoot() = %v", err)
	}
	if want := filepath.Join(xdg, DefaultDirName); root != want {
		t.Errorf("DefaultRoot() = %q, want %q", root, want)
	}
}

func TestEnsureLayoutCreatesDirectories(t *testing.T) {
	t.Parallel()

	c, err := New(filepath.Join(t.TempDir(), "mc-spec"))
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	if err := c.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout() = %v", err)
	}
	for _, dir := range []string{c.Root(), c.PacksDir(), c.LocalSrcDir()} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %q: %v", dir, err)
		}
		if !info.IsDir() {
			t.Errorf("%q is not a directory", dir)
		}
	}
	if c.ManifestPath() != filepath.Join(c.Root(), ManifestFileName) {
		t.Errorf("ManifestPath() = %q", c.ManifestPath())
	}
	if !c.Contains(filepath.Join(c.PacksDir(), "core", "1.21.4.db")) {
		t.Error("Contains() must accept paths below the cache root")
	}
	if c.Contains(filepath.Join(filepath.Dir(c.Root()), "elsewhere.db")) {
		t.Error("Contains() must reject paths outside the cache root")
	}
}

func TestNewRejectsEmptyRoot(t *testing.T) {
	t.Parallel()

	if _, err := New("  "); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("New(\"\") = %v, want ErrUnsafePath", err)
	}
}

func TestPackPath(t *testing.T) {
	t.Parallel()

	c, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	path, err := c.PackPath(schema.PackCore, "1.21.4")
	if err != nil {
		t.Fatalf("PackPath() = %v", err)
	}
	want := filepath.Join(c.Root(), PacksDirName, "core", "1.21.4.db")
	if path != want {
		t.Errorf("PackPath() = %q, want %q", path, want)
	}
	if !c.Contains(path) {
		t.Errorf("PackPath() %q must stay inside the cache root", path)
	}

	localPath, err := c.LocalSrcPath("1.21.4")
	if err != nil {
		t.Fatalf("LocalSrcPath() = %v", err)
	}
	if want := filepath.Join(c.Root(), LocalSrcDirName, "1.21.4.db"); localPath != want {
		t.Errorf("LocalSrcPath() = %q, want %q", localPath, want)
	}
}

func TestPackPathRejectsTraversal(t *testing.T) {
	t.Parallel()

	c, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	for _, version := range []string{"../escape", "..", ".", "", "1.21.4/../../etc", "a/b", "a\\b", "..1.21"} {
		if _, err := c.PackPath(schema.PackCore, version); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("PackPath(core, %q) = %v, want ErrUnsafePath", version, err)
		}
	}
	if _, err := c.PackPath(schema.PackKind("unknown"), "1.21.4"); !errors.Is(err, ErrInvalidPackKind) {
		t.Errorf("PackPath(unknown) = %v, want ErrInvalidPackKind", err)
	}
	if _, err := c.PackDir(schema.PackKind("../core")); !errors.Is(err, ErrInvalidPackKind) {
		t.Errorf("PackDir(../core) = %v, want ErrInvalidPackKind", err)
	}
	if _, err := c.LocalSrcPath("../1.21.4"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("LocalSrcPath(../1.21.4) = %v, want ErrUnsafePath", err)
	}
}

func TestSafeJoin(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	joined, err := SafeJoin(root, PacksDirName, "core", "1.21.4.db")
	if err != nil {
		t.Fatalf("SafeJoin() = %v", err)
	}
	if want := filepath.Join(root, PacksDirName, "core", "1.21.4.db"); joined != want {
		t.Errorf("SafeJoin() = %q, want %q", joined, want)
	}

	bad := [][]string{
		{".."},
		{"../escape"},
		{"packs", "..", "..", "escape"},
		{""},
		{"."},
		{"/abs"},
		{"packs/core"},
		{"a\\b"},
		{"nul\x00byte"},
	}
	for _, segments := range bad {
		if _, err := SafeJoin(root, segments...); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("SafeJoin(%q) = %v, want ErrUnsafePath", segments, err)
		}
	}
	if _, err := SafeJoin("", "packs"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("SafeJoin with an empty root = %v, want ErrUnsafePath", err)
	}
}

func TestIsValidSegment(t *testing.T) {
	t.Parallel()

	valid := []string{"1.21.4", "core", "vanilla-src", "2024.10+build1", "a"}
	for _, s := range valid {
		if !IsValidSegment(s) {
			t.Errorf("IsValidSegment(%q) = false, want true", s)
		}
	}
	invalid := []string{"", ".", "..", "../x", "a/b", "a\\b", "..hidden", "a..b", ".hidden", "-lead"}
	for _, s := range invalid {
		if IsValidSegment(s) {
			t.Errorf("IsValidSegment(%q) = true, want false", s)
		}
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()

	c, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	got, err := c.Resolve("packs/core/1.21.4.db")
	if err != nil {
		t.Fatalf("Resolve() = %v", err)
	}
	if want := filepath.Join(c.Root(), "packs", "core", "1.21.4.db"); got != want {
		t.Errorf("Resolve() = %q, want %q", got, want)
	}
	for _, rel := range []string{"", "..", "../escape.db", "/etc/passwd", "packs/../../escape.db"} {
		if _, err := c.Resolve(rel); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Resolve(%q) = %v, want ErrUnsafePath", rel, err)
		}
	}
}

func TestInsideGitRepo(t *testing.T) {
	t.Parallel()

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	nested := filepath.Join(repo, "internal", "db")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}

	inside, err := InsideGitRepo(nested)
	if err != nil {
		t.Fatalf("InsideGitRepo(%q) = %v", nested, err)
	}
	if !inside {
		t.Error("InsideGitRepo() must detect an ancestor .git directory")
	}
	if err := AssertOutsideGitRepo(nested); !errors.Is(err, ErrInsideGitRepo) {
		t.Errorf("AssertOutsideGitRepo() = %v, want ErrInsideGitRepo", err)
	}

	outside := t.TempDir()
	ok, err := InsideGitRepo(outside)
	if err != nil {
		t.Fatalf("InsideGitRepo(%q) = %v", outside, err)
	}
	if ok {
		t.Skipf("temporary directory %q lives inside a Git repository", outside)
	}
	if err := AssertOutsideGitRepo(outside); err != nil {
		t.Errorf("AssertOutsideGitRepo(%q) = %v, want nil", outside, err)
	}
}

func TestLocalSrcIsDetectedInsideRepo(t *testing.T) {
	t.Parallel()

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	c, err := New(filepath.Join(repo, ".cache", "mc-spec"))
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	path, err := c.LocalSrcPath("1.21.4")
	if err != nil {
		t.Fatalf("LocalSrcPath() = %v", err)
	}
	if err := AssertOutsideGitRepo(path); !errors.Is(err, ErrInsideGitRepo) {
		t.Errorf("AssertOutsideGitRepo(local-src) = %v, want ErrInsideGitRepo", err)
	}
	if !strings.Contains(path, LocalSrcDirName) {
		t.Errorf("LocalSrcPath() = %q, want it to contain %q", path, LocalSrcDirName)
	}
}
