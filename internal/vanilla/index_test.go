package vanilla

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// fakeDecompiler writes canned Java sources into the output directory instead
// of running a JVM.
type fakeDecompiler struct {
	files   map[string]string
	outDirs []string
	jars    []string
	err     error
}

// Decompile records the call and writes the canned sources.
func (f *fakeDecompiler) Decompile(ctx context.Context, jarPath, outDir string) error {
	f.jars = append(f.jars, jarPath)
	f.outDirs = append(f.outDirs, outDir)
	if f.err != nil {
		return f.err
	}
	for rel, body := range f.files {
		path := filepath.Join(outDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// artifactServer serves a manifest, a version metadata document and both
// artifacts, so the whole pipeline runs offline.
func artifactServer(t *testing.T, version string, jar, mappings []byte) *httptest.Server {
	t.Helper()
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fmt.Sprintf(manifestFixture, server.URL+"/"+version+".json")))
	})
	mux.HandleFunc("/"+version+".json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(fmt.Sprintf(metadataFixture,
			sha1Hex(jar), len(jar), server.URL+"/server.jar",
			sha1Hex(mappings), len(mappings), server.URL+"/mappings.txt")))
	})
	mux.HandleFunc("/server.jar", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(jar) })
	mux.HandleFunc("/mappings.txt", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(mappings) })
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// TestIndexVanillaPipeline runs download, verification, decompilation, chunking
// and FTS5 indexing end to end with an offline server and a fake decompiler.
func TestIndexVanillaPipeline(t *testing.T) {
	c, _ := tempCache(t)
	jar := []byte("PK this is not a real jar")
	mappings := []byte(mappingsFixture)
	server := artifactServer(t, "1.21.4", jar, mappings)

	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	decompiler := &fakeDecompiler{files: map[string]string{
		"net/minecraft/world/level/Level.java": javaFixture,
		"net/minecraft/server/Main.java":       "package net.minecraft.server;\npublic class Main {\n   public static void main(String[] args) {\n   }\n}\n",
	}}

	var progress []string
	result, err := IndexVanilla(context.Background(), IndexOptions{
		Version:    "1.21.4",
		Fetcher:    fetcher,
		Decompiler: decompiler,
		Progress:   func(line string) { progress = append(progress, line) },
	})
	if err != nil {
		t.Fatalf("IndexVanilla() = %v", err)
	}
	if len(progress) == 0 {
		t.Fatal("no progress was reported")
	}

	// Everything the run produced lives below <cache>/local-src.
	wantDB := filepath.Join(c.LocalSrcDir(), "1.21.4.db")
	if result.DBPath != wantDB {
		t.Fatalf("DBPath = %q, want %q", result.DBPath, wantDB)
	}
	if !within(c.LocalSrcDir(), result.DBPath) {
		t.Fatalf("DBPath %q escaped the local-src cache", result.DBPath)
	}
	wantSourceDir := filepath.Join(c.LocalSrcDir(), "1.21.4", "src")
	if len(decompiler.outDirs) != 1 || decompiler.outDirs[0] != wantSourceDir {
		t.Fatalf("decompiler out dirs = %v, want [%s]", decompiler.outDirs, wantSourceDir)
	}
	if len(decompiler.jars) != 1 || decompiler.jars[0] != result.ServerJar {
		t.Fatalf("decompiler jars = %v, want [%s]", decompiler.jars, result.ServerJar)
	}
	if !within(c.LocalSrcDir(), result.ServerJar) || !within(c.LocalSrcDir(), result.Mappings) {
		t.Fatalf("artifacts escaped the cache: %q %q", result.ServerJar, result.Mappings)
	}

	if !result.DownloadedJar || !result.DownloadedMappings {
		t.Fatalf("download flags = %v %v, want both true", result.DownloadedJar, result.DownloadedMappings)
	}
	if result.Classes != 2 {
		t.Fatalf("classes = %d, want 2", result.Classes)
	}
	if result.Chunks != 5 {
		t.Fatalf("chunks = %d, want 5", result.Chunks)
	}
	if result.Rows != 5 {
		t.Fatalf("rows = %d, want 5", result.Rows)
	}

	// The downloaded artifacts match the published digests.
	ok, err := VerifyFileSHA1(result.ServerJar, sha1Hex(jar))
	if err != nil || !ok {
		t.Fatalf("VerifyFileSHA1(server jar) = %v, %v", ok, err)
	}
	stored, err := os.ReadFile(result.Mappings)
	if err != nil {
		t.Fatalf("read mappings: %v", err)
	}
	if string(stored) != mappingsFixture {
		t.Fatalf("stored mappings = %q", stored)
	}

	// The pack carries the local-only metadata and every row.
	d, err := db.OpenReadOnly(result.DBPath)
	if err != nil {
		t.Fatalf("OpenReadOnly(%q) = %v", result.DBPath, err)
	}
	defer func() { _ = d.Close() }()

	meta, err := d.PackMetadata(context.Background())
	if err != nil {
		t.Fatalf("PackMetadata() = %v", err)
	}
	if meta.PackKind != schema.PackVanillaSrc {
		t.Fatalf("pack kind = %q, want %q", meta.PackKind, schema.PackVanillaSrc)
	}
	if !meta.LocalOnly {
		t.Fatal("pack metadata is not marked local only")
	}
	if meta.MaxReadLines != schema.DefaultMaxReadLines {
		t.Fatalf("max read lines = %d, want %d", meta.MaxReadLines, schema.DefaultMaxReadLines)
	}

	members, err := d.VanillaClass(context.Background(), "1.21.4", "net.minecraft.world.level.Level")
	if err != nil {
		t.Fatalf("VanillaClass() = %v", err)
	}
	if len(members) != 3 {
		t.Fatalf("members = %d, want 3", len(members))
	}
	if members[0].ObfuscatedName != "bsr" {
		t.Fatalf("obfuscated name = %q, want bsr", members[0].ObfuscatedName)
	}
	if members[0].SourceFile != "net/minecraft/world/level/Level.java" {
		t.Fatalf("source file = %q", members[0].SourceFile)
	}
	if !members[0].LocalOnly {
		t.Fatal("row is not marked local only")
	}
	if members[0].AuthorityTier != schema.TierPrimary {
		t.Fatalf("authority tier = %q, want %q", members[0].AuthorityTier, schema.TierPrimary)
	}

	// A second run reuses the verified artifacts instead of downloading again.
	second, err := IndexVanilla(context.Background(), IndexOptions{
		Version:    "1.21.4",
		Fetcher:    fetcher,
		Decompiler: decompiler,
	})
	if err != nil {
		t.Fatalf("second IndexVanilla() = %v", err)
	}
	if second.DownloadedJar || second.DownloadedMappings {
		t.Fatalf("second run re-downloaded: %v %v", second.DownloadedJar, second.DownloadedMappings)
	}
	if second.Rows != result.Rows {
		t.Fatalf("second run rows = %d, want %d", second.Rows, result.Rows)
	}
}

// TestIndexVanillaRefusesRepositoryCache asserts a cache configured inside a
// Git working tree is refused and nothing is created.
func TestIndexVanillaRefusesRepositoryCache(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	t.Setenv("MC_SPEC_CACHE_DIR", filepath.Join(repo, "cache"))

	jar := []byte("PK jar")
	mappings := []byte(mappingsFixture)
	server := artifactServer(t, "1.21.4", jar, mappings)
	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	decompiler := &fakeDecompiler{files: map[string]string{"A.java": "class A {}"}}
	_, err := IndexVanilla(context.Background(), IndexOptions{
		Version:    "1.21.4",
		Fetcher:    fetcher,
		Decompiler: decompiler,
	})
	if !errors.Is(err, ErrPathInsideRepo) {
		t.Fatalf("IndexVanilla() = %v, want ErrPathInsideRepo", err)
	}
	if len(decompiler.outDirs) != 0 {
		t.Fatalf("the decompiler ran despite the guard: %v", decompiler.outDirs)
	}
	if _, err := os.Stat(filepath.Join(repo, "cache", "local-src")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a local-src tree was created inside the repository: %v", err)
	}
}

// TestIndexVanillaRejectsInvalidVersion asserts a traversal attempt never
// reaches the filesystem.
func TestIndexVanillaRejectsInvalidVersion(t *testing.T) {
	tempCache(t)
	for _, version := range []string{"", "..", "../../tmp", "1.21.4/x"} {
		if _, err := IndexVanilla(context.Background(), IndexOptions{Version: version}); !errors.Is(err, ErrInvalidVersion) {
			t.Fatalf("IndexVanilla(%q) = %v, want ErrInvalidVersion", version, err)
		}
	}
}

// TestIndexVanillaPropagatesDecompilerFailure asserts a failed decompilation
// does not leave an index behind.
func TestIndexVanillaPropagatesDecompilerFailure(t *testing.T) {
	c, _ := tempCache(t)
	jar := []byte("PK jar")
	mappings := []byte(mappingsFixture)
	server := artifactServer(t, "1.21.4", jar, mappings)
	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	sentinel := errors.New("decompiler exploded")
	_, err := IndexVanilla(context.Background(), IndexOptions{
		Version:    "1.21.4",
		Fetcher:    fetcher,
		Decompiler: &fakeDecompiler{err: sentinel},
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("IndexVanilla() = %v, want the decompiler error", err)
	}
	if _, err := os.Stat(filepath.Join(c.LocalSrcDir(), "1.21.4.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an index was written after a failed decompilation: %v", err)
	}
}

// TestIndexVanillaWithoutDecompiler asserts the default decompiler refuses to
// run when no Vineflower jar is configured.
func TestIndexVanillaWithoutDecompiler(t *testing.T) {
	tempCache(t)
	t.Setenv(EnvVineflowerJar, "")
	jar := []byte("PK jar")
	mappings := []byte(mappingsFixture)
	server := artifactServer(t, "1.21.4", jar, mappings)
	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	_, err := IndexVanilla(context.Background(), IndexOptions{Version: "1.21.4", Fetcher: fetcher})
	if !errors.Is(err, ErrMissingDecompiler) {
		t.Fatalf("IndexVanilla() = %v, want ErrMissingDecompiler", err)
	}
}

// TestIndexVanillaLeavesTheRepositoryClean asserts the repository working tree
// gains no local-src directory during a successful run.
func TestIndexVanillaLeavesTheRepositoryClean(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() = %v", err)
	}
	before, _ := os.Stat(filepath.Join(wd, "local-src"))

	tempCache(t)
	jar := []byte("PK jar")
	mappings := []byte(mappingsFixture)
	server := artifactServer(t, "1.21.4", jar, mappings)
	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	if _, err := IndexVanilla(context.Background(), IndexOptions{
		Version:    "1.21.4",
		Fetcher:    fetcher,
		Decompiler: &fakeDecompiler{files: map[string]string{"A.java": "package a;\npublic class A {\n   public void run() {\n   }\n}\n"}},
	}); err != nil {
		t.Fatalf("IndexVanilla() = %v", err)
	}

	after, err := os.Stat(filepath.Join(wd, "local-src"))
	if !errors.Is(err, os.ErrNotExist) || after != nil || before != nil {
		t.Fatalf("a local-src directory appeared in the working directory: %v", err)
	}
	if strings.Contains(wd, "local-src") {
		t.Fatalf("the working directory is a local-src tree: %q", wd)
	}
}
