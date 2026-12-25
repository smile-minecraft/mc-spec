// Package tests holds the end-to-end integration tests of the mc-spec CLI and
// MCP server. Every fixture is built offline from the repository test data, so
// the whole suite runs without network access.
package tests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/db"
	ingestcore "github.com/smile-minecraft/mc-spec/internal/ingest/core"
	ingestdocs "github.com/smile-minecraft/mc-spec/internal/ingest/docs"
	ingestwiki "github.com/smile-minecraft/mc-spec/internal/ingest/wiki"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Fixture constants shared by every test.
const (
	// testVersion is the Minecraft version every fixture pack targets.
	testVersion = "1.21"
	// testPackVersion is the pack revision recorded in pack_meta.
	testPackVersion = "1.0.0"
	// longBodyLines is how long the fixture drill-down bodies are, so the
	// 120 line read budget is always exceeded.
	longBodyLines = 240
)

// fixedTime pins every generated timestamp so the fixtures stay deterministic.
var fixedTime = time.Date(2024, time.June, 13, 0, 0, 0, 0, time.UTC)

// fixture is one complete offline knowledge base installed in a temporary
// cache: a core pack, a wiki pack, a docs pack and a local vanilla-src index.
type fixture struct {
	Root        string
	Cache       *cache.Cache
	Version     string
	CorePath    string
	WikiPath    string
	DocsPath    string
	VanillaPath string
}

// repoPath resolves a path relative to the module root. The tests package lives
// one directory below it.
func repoPath(t testing.TB, parts ...string) string {
	t.Helper()
	segments := append([]string{".."}, parts...)
	path := filepath.Join(segments...)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fixture path %s is missing: %v", path, err)
	}
	return path
}

// realTempDir returns a temporary directory with symlinks resolved, which keeps
// the vanilla path guards happy on macOS where /var points at /private/var.
func realTempDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve temp dir %s: %v", dir, err)
	}
	return resolved
}

// newFixture builds every knowledge pack of the fixture version into a fresh
// temporary cache and records them in the cache manifest.
func newFixture(t testing.TB) *fixture {
	t.Helper()
	ctx := context.Background()
	root := realTempDir(t)

	handle, err := cache.New(root)
	if err != nil {
		t.Fatalf("open cache %s: %v", root, err)
	}
	if err := handle.EnsureLayout(); err != nil {
		t.Fatalf("prepare cache layout: %v", err)
	}

	result := &fixture{Root: root, Cache: handle, Version: testVersion}

	// Core pack: built from the repository reports fixture plus the curated
	// constraint library, then copied into the cache pack path.
	result.CorePath = result.addCoreVersion(t, testVersion, testPackVersion,
		repoPath(t, "internal", "ingest", "core", "testdata", "reports"))

	// Wiki pack.
	wikiPath, err := handle.PackPath(schema.PackWiki, testPackVersion)
	if err != nil {
		t.Fatalf("resolve wiki pack path: %v", err)
	}
	if _, err := ingestwiki.Build(ctx, wikiPages(), ingestwiki.BuildOptions{
		OutputPath:       wikiPath,
		MinecraftVersion: testVersion,
		PackVersion:      testPackVersion,
		Generator:        "mc-spec-test",
	}); err != nil {
		t.Fatalf("build wiki pack: %v", err)
	}
	result.WikiPath = wikiPath

	// Docs pack.
	docsPath, err := handle.PackPath(schema.PackDocs, testPackVersion)
	if err != nil {
		t.Fatalf("resolve docs pack path: %v", err)
	}
	if _, err := ingestdocs.Build(ctx, docsSymbols(), ingestdocs.BuildOptions{
		MinecraftVersion: testVersion,
		PackVersion:      testPackVersion,
		OutputPath:       docsPath,
		GeneratedAt:      fixedTime,
		Generator:        "mc-spec-test",
	}); err != nil {
		t.Fatalf("build docs pack: %v", err)
	}
	result.DocsPath = docsPath

	// Strictly local decompiled index.
	vanillaPath, err := handle.LocalSrcPath(testVersion)
	if err != nil {
		t.Fatalf("resolve local-src path: %v", err)
	}
	writeVanillaIndex(t, vanillaPath)
	result.VanillaPath = vanillaPath

	// Cache manifest describing every pack.
	manifest := schema.NewManifest(testVersion)
	manifest.GeneratedAt = fixedTime
	for _, kind := range []schema.PackKind{schema.PackCore, schema.PackWiki, schema.PackDocs} {
		artifact, err := handle.ArtifactFor(kind, testVersion, testPackVersion)
		if err != nil {
			t.Fatalf("describe %s artifact: %v", kind, err)
		}
		manifest.Upsert(artifact)
	}
	if err := handle.SaveManifest(manifest); err != nil {
		t.Fatalf("save cache manifest: %v", err)
	}
	return result
}

// addCoreVersion builds one core pack for version from reportsDir, installs
// it under its pack path and records it in the cache manifest.
func (f *fixture) addCoreVersion(t testing.TB, version, packVersion, reportsDir string) string {
	t.Helper()
	ctx := context.Background()
	buildDir := filepath.Join(f.Root, "build", "core-"+version)
	built, err := ingestcore.Build(ctx, ingestcore.Options{
		MinecraftVersion: version,
		PackVersion:      packVersion,
		ReportsDir:       reportsDir,
		ConstraintsDir:   repoPath(t, "data", "constraints"),
		OutDir:           buildDir,
		GeneratedAt:      fixedTime,
		Generator:        "mc-spec-test",
	})
	if err != nil {
		t.Fatalf("build core pack %s: %v", version, err)
	}
	packPath, err := f.Cache.PackPath(schema.PackCore, packVersion)
	if err != nil {
		t.Fatalf("resolve core pack path %s: %v", packVersion, err)
	}
	copyFile(t, built.DatabasePath, packPath)

	artifact, err := f.Cache.ArtifactFor(schema.PackCore, version, packVersion)
	if err != nil {
		t.Fatalf("describe core artifact %s: %v", version, err)
	}
	manifest, err := f.Cache.LoadManifest()
	if err != nil {
		if !errors.Is(err, cache.ErrManifestNotFound) {
			t.Fatalf("load cache manifest: %v", err)
		}
		manifest = schema.NewManifest(version)
	}
	manifest.Upsert(artifact)
	if err := f.Cache.SaveManifest(manifest); err != nil {
		t.Fatalf("save cache manifest: %v", err)
	}
	return packPath
}

// copyTree copies a directory tree so a test can mutate a reports fixture
// without touching the repository.
func copyTree(t testing.TB, src, dst string) {
	t.Helper()
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatalf("read dir %s: %v", src, err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatalf("create dir %s: %v", dst, err)
	}
	for _, entry := range entries {
		from := filepath.Join(src, entry.Name())
		to := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			copyTree(t, from, to)
			continue
		}
		copyFile(t, from, to)
	}
}

// wikiPages returns the wiki fixture: one protocol page with two sections.
func wikiPages() []ingestwiki.Page {
	return []ingestwiki.Page{
		{
			Title:     "Java Edition protocol",
			Namespace: 0,
			Origin:    ingestwiki.OriginMinecraftWiki,
			Wikitext: "== Handshake ==\n" +
				"The handshake packet starts every connection and carries the protocol version.\n" +
				"\n" +
				"== Status ==\n" +
				"The status state answers a ping with the server version and the player sample.\n",
		},
	}
}

// docsSymbols returns the docs fixture: one symbol with a long body so the
// drill-down budget is always exceeded.
func docsSymbols() []ingestdocs.Symbol {
	body := strings.Join(longLines("The sendMessage method delivers a chat component to the player."), "\n")
	return []ingestdocs.Symbol{
		{
			Module:      ingestdocs.ModulePaper,
			CoreVersion: "1.20.6-R0.1-SNAPSHOT",
			Kind:        "method",
			Package:     "org.bukkit.entity",
			Owner:       "Player",
			Name:        "sendMessage",
			Signature:   "void sendMessage(java.lang.String)",
			ReturnType:  "void",
			Parameters: []ingestdocs.Parameter{
				{Name: "message", Type: "java.lang.String"},
			},
			Summary:   "Sends a chat message to the player.",
			Body:      body,
			SourceURL: "https://jd.papermc.io/paper/1.20.6/org/bukkit/entity/Player.html",
		},
		{
			Module:          ingestdocs.ModulePaper,
			CoreVersion:     "1.20.6-R0.1-SNAPSHOT",
			Kind:            "method",
			Package:         "org.bukkit.entity",
			Owner:           "Player",
			Name:            "sendActionBar",
			Signature:       "void sendActionBar(java.lang.String)",
			ReturnType:      "void",
			Summary:         "Sends an action bar message to the player.",
			Body:            "Deprecated: use sendActionBar(Component) instead.",
			Deprecated:      true,
			DeprecatedSince: "1.20",
			Replacement:     "sendActionBar(Component)",
			SourceURL:       "https://jd.papermc.io/paper/1.20.6/org/bukkit/entity/Player.html",
		},
	}
}

// longLines returns n numbered lines of a plausible documentation body.
func longLines(opening string) []string {
	lines := make([]string, 0, longBodyLines)
	lines = append(lines, opening)
	for i := 2; i <= longBodyLines; i++ {
		lines = append(lines, fmt.Sprintf("Documentation line %d of the long body fixture.", i))
	}
	return lines
}

// writeVanillaIndex writes the strictly local decompiled fixture index.
func writeVanillaIndex(t testing.TB, dbPath string) {
	t.Helper()
	ctx := context.Background()
	handle, err := db.OpenReadWrite(dbPath)
	if err != nil {
		t.Fatalf("open local-src index %s: %v", dbPath, err)
	}
	defer func() {
		if err := handle.Close(); err != nil {
			t.Fatalf("close local-src index: %v", err)
		}
	}()

	meta := schema.NewPackMetadata(schema.PackVanillaSrc, testVersion, testVersion)
	meta.Generator = "mc-spec index-vanilla"
	meta.Source = "local-decompile"
	meta.LocalOnly = true
	if err := handle.SetPackMetadata(ctx, meta); err != nil {
		t.Fatalf("write local-src metadata: %v", err)
	}

	className := "net.minecraft.world.level.Level"
	classBody := strings.Join(classSourceLines(), "\n")
	methodBody := strings.Join([]string{
		"public BlockState getBlockState(BlockPos pos) {",
		"    return this.getChunk(pos).getBlockState(pos);",
		"}",
	}, "\n")

	rows := []schema.VanillaSource{
		{
			ClassName:        className,
			Package:          "net.minecraft.world.level",
			Member:           "",
			MemberKind:       "class",
			Signature:        "public class Level implements AutoCloseable",
			Body:             classBody,
			BodyLines:        len(classSourceLines()),
			SourceFile:       "net/minecraft/world/level/Level.java",
			LineStart:        1,
			LineEnd:          len(classSourceLines()),
			MinecraftVersion: testVersion,
			Source:           "local-decompile",
			AuthorityTier:    schema.TierPrimary,
			LocalOnly:        true,
		},
		{
			ClassName:        className,
			Package:          "net.minecraft.world.level",
			Member:           "getBlockState",
			MemberKind:       "method",
			Signature:        "public BlockState getBlockState(BlockPos pos)",
			Descriptor:       "(Lnet/minecraft/core/BlockPos;)Lnet/minecraft/world/level/block/state/BlockState;",
			Body:             methodBody,
			BodyLines:        3,
			SourceFile:       "net/minecraft/world/level/Level.java",
			LineStart:        200,
			LineEnd:          202,
			MinecraftVersion: testVersion,
			Source:           "local-decompile",
			AuthorityTier:    schema.TierPrimary,
			LocalOnly:        true,
		},
	}
	if err := handle.UpsertVanillaSources(ctx, rows); err != nil {
		t.Fatalf("write local-src rows: %v", err)
	}
}

// classSourceLines returns a long decompiled class body.
func classSourceLines() []string {
	lines := make([]string, 0, longBodyLines)
	lines = append(lines, "public class Level implements AutoCloseable {")
	for i := 2; i < longBodyLines; i++ {
		lines = append(lines, fmt.Sprintf("    private int field%d;", i))
	}
	lines = append(lines, "}")
	return lines
}

// copyFile copies src to dst, creating the parent directories.
func copyFile(t testing.TB, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}
