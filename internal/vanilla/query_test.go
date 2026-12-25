package vanilla

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// longMethodBody is a method body of 200 lines, which is well above the default
// read budget.
const longMethodBody = 200

// longMethodSource builds a method body of n lines.
func longMethodSource(n int) string {
	lines := make([]string, 0, n)
	lines = append(lines, "public void longMethod() {")
	for i := 0; i < n-2; i++ {
		lines = append(lines, "   int value"+strings.Repeat("x", 1)+" = 0;")
	}
	lines = append(lines, "}")
	return strings.Join(lines, "\n")
}

// buildQueryPack writes a local-src pack with the given rows.
func buildQueryPack(t *testing.T, rows []schema.VanillaSource) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "1.21.4.db")
	d, err := db.OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite(%q) = %v", path, err)
	}
	meta := schema.NewPackMetadata(schema.PackVanillaSrc, "1.21.4", "1.21.4")
	meta.LocalOnly = true
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata() = %v", err)
	}
	if err := d.UpsertVanillaSources(context.Background(), rows); err != nil {
		t.Fatalf("UpsertVanillaSources() = %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	return path
}

// queryFixtureRows builds the rows every lookup test works on.
func queryFixtureRows() []schema.VanillaSource {
	classBody := javaFixture
	longBody := longMethodSource(longMethodBody)
	rows := []schema.VanillaSource{
		{
			ClassName: "net.minecraft.world.level.Level", Package: "net.minecraft.world.level",
			MemberKind: MemberKindClass, Signature: "net.minecraft.world.level.Level", Descriptor: MemberKindClass,
			Body: classBody, BodyLines: strings.Count(classBody, "\n") + 1,
			ObfuscatedName: "bsr", SourceFile: "net/minecraft/world/level/Level.java",
			LineStart: 1, LineEnd: strings.Count(classBody, "\n") + 1,
			MinecraftVersion: "1.21.4", Source: SourceName, AuthorityTier: schema.TierPrimary, LocalOnly: true,
		},
		{
			ClassName: "net.minecraft.world.level.Level", Package: "net.minecraft.world.level",
			Member: "tick", MemberKind: MemberKindMethod,
			Signature: "public void tick()", Descriptor: "public void tick()",
			Body: "public void tick() {\n   this.depth--;\n}", BodyLines: 3,
			ObfuscatedName: "bsr", SourceFile: "net/minecraft/world/level/Level.java",
			LineStart: 14, LineEnd: 16,
			MinecraftVersion: "1.21.4", Source: SourceName, AuthorityTier: schema.TierPrimary, LocalOnly: true,
		},
		{
			ClassName: "net.minecraft.world.level.LongLevel", Package: "net.minecraft.world.level",
			MemberKind: MemberKindClass, Signature: "net.minecraft.world.level.LongLevel", Descriptor: MemberKindClass,
			Body: "public class LongLevel {\n}", BodyLines: 2,
			SourceFile: "net/minecraft/world/level/LongLevel.java", LineStart: 1, LineEnd: 2,
			MinecraftVersion: "1.21.4", Source: SourceName, AuthorityTier: schema.TierPrimary, LocalOnly: true,
		},
		{
			ClassName: "net.minecraft.world.level.LongLevel", Package: "net.minecraft.world.level",
			Member: "longMethod", MemberKind: MemberKindMethod,
			Signature: "public void longMethod()", Descriptor: "public void longMethod()",
			Body: longBody, BodyLines: longMethodBody,
			SourceFile: "net/minecraft/world/level/LongLevel.java", LineStart: 5, LineEnd: 5 + longMethodBody - 1,
			MinecraftVersion: "1.21.4", Source: SourceName, AuthorityTier: schema.TierPrimary, LocalOnly: true,
		},
	}
	return rows
}

// openFixtureIndex opens an index over the fixture rows.
func openFixtureIndex(t *testing.T) *Index {
	t.Helper()
	ix, err := OpenIndex(buildQueryPack(t, queryFixtureRows()))
	if err != nil {
		t.Fatalf("OpenIndex() = %v", err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	return ix
}

// TestOpenIndexReportsPackFacts asserts the handle exposes the pack version and
// the read budget.
func TestOpenIndexReportsPackFacts(t *testing.T) {
	ix := openFixtureIndex(t)
	if ix.Version() != "1.21.4" {
		t.Fatalf("Version() = %q", ix.Version())
	}
	if ix.MaxReadLines() != schema.DefaultMaxReadLines {
		t.Fatalf("MaxReadLines() = %d, want %d", ix.MaxReadLines(), schema.DefaultMaxReadLines)
	}
	if ix.MaxReadLines() != 120 {
		t.Fatalf("the default read budget must stay 120 lines, got %d", ix.MaxReadLines())
	}
	if ix.Path() == "" {
		t.Fatal("Path() is empty")
	}
	if _, err := OpenIndex(filepath.Join(t.TempDir(), "missing.db")); err == nil {
		t.Fatal("OpenIndex(missing) = nil error")
	}
	var nilIndex *Index
	if err := nilIndex.Close(); err != nil {
		t.Fatalf("Close() on a nil index = %v", err)
	}
}

// TestSearchReturnsBodyFreeSummaries asserts the first stage returns summaries
// with the primary authority tier and the local-only warning.
func TestSearchReturnsBodyFreeSummaries(t *testing.T) {
	ix := openFixtureIndex(t)
	result, err := ix.Search(context.Background(), SearchOptions{Query: "tick"})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if len(result.Hits) == 0 {
		t.Fatal("Search(tick) returned no hits")
	}
	if result.Warning != PrivateWarning {
		t.Fatalf("warning = %q", result.Warning)
	}
	if result.Authority.Tier != schema.TierPrimary {
		t.Fatalf("authority tier = %q, want %q", result.Authority.Tier, schema.TierPrimary)
	}
	if !result.Authority.LocalOnly {
		t.Fatal("authority is not marked local only")
	}
	if result.Version != "1.21.4" {
		t.Fatalf("version = %q", result.Version)
	}
	if result.Limit != DefaultSearchLimit {
		t.Fatalf("limit = %d, want %d", result.Limit, DefaultSearchLimit)
	}

	found := false
	for _, hit := range result.Hits {
		if hit.ClassName == "" {
			t.Fatalf("hit without a class name: %+v", hit)
		}
		if hit.BodyLines == 0 && hit.Member != "" {
			t.Fatalf("hit without a line budget: %+v", hit)
		}
		if hit.Member == "tick" {
			found = true
			if hit.Signature != "public void tick()" {
				t.Fatalf("signature = %q", hit.Signature)
			}
			if hit.ObfuscatedName != "bsr" {
				t.Fatalf("obfuscated name = %q", hit.ObfuscatedName)
			}
			if hit.LineStart != 14 || hit.LineEnd != 16 {
				t.Fatalf("line range = %d-%d", hit.LineStart, hit.LineEnd)
			}
		}
	}
	if !found {
		t.Fatalf("the tick method is missing from the hits: %+v", result.Hits)
	}
}

// TestSearchLimits asserts the default and hard limits are applied.
func TestSearchLimits(t *testing.T) {
	ix := openFixtureIndex(t)

	result, err := ix.Search(context.Background(), SearchOptions{Query: "longMethod", Limit: 1})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if len(result.Hits) > 1 {
		t.Fatalf("hits = %d, want at most 1", len(result.Hits))
	}
	if result.Limit != 1 {
		t.Fatalf("limit = %d, want 1", result.Limit)
	}

	clamped, err := ix.Search(context.Background(), SearchOptions{Query: "longMethod", Limit: 1000})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if clamped.Limit != MaxSearchLimit {
		t.Fatalf("limit = %d, want %d", clamped.Limit, MaxSearchLimit)
	}
}

// TestSearchByClassListsMembers asserts the class filter returns the members in
// source order without needing a query.
func TestSearchByClassListsMembers(t *testing.T) {
	ix := openFixtureIndex(t)
	result, err := ix.Search(context.Background(), SearchOptions{Class: "net.minecraft.world.level.Level", Limit: 10})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if len(result.Hits) != 2 {
		t.Fatalf("hits = %d, want 2: %+v", len(result.Hits), result.Hits)
	}
	if result.Hits[0].MemberKind != MemberKindClass {
		t.Fatalf("first hit = %+v", result.Hits[0])
	}
	if result.Hits[1].Member != "tick" {
		t.Fatalf("second hit = %+v", result.Hits[1])
	}

	filtered, err := ix.Search(context.Background(), SearchOptions{Class: "net.minecraft.world.level.Level", Query: "tick", Limit: 10})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if len(filtered.Hits) != 2 {
		t.Fatalf("filtered hits = %d, want 2", len(filtered.Hits))
	}

	unknown, err := ix.Search(context.Background(), SearchOptions{Class: "net.minecraft.Unknown", Limit: 10})
	if err != nil {
		t.Fatalf("Search() = %v", err)
	}
	if len(unknown.Hits) != 0 {
		t.Fatalf("unknown class hits = %+v", unknown.Hits)
	}
}

// TestSearchRequiresAQuery asserts an empty search is refused instead of
// scanning the whole pack.
func TestSearchRequiresAQuery(t *testing.T) {
	ix := openFixtureIndex(t)
	if _, err := ix.Search(context.Background(), SearchOptions{}); err == nil {
		t.Fatal("Search(empty) = nil error")
	}
}

// TestSnippetCapsAtTheReadBudget asserts a long member is truncated to the
// default 120 lines and that a larger request is clamped.
func TestSnippetCapsAtTheReadBudget(t *testing.T) {
	ix := openFixtureIndex(t)
	ctx := context.Background()

	snippet, err := ix.Snippet(ctx, SnippetOptions{
		ClassName: "net.minecraft.world.level.LongLevel",
		Member:    "longMethod",
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if len(snippet.Lines) != schema.DefaultMaxReadLines {
		t.Fatalf("lines = %d, want %d", len(snippet.Lines), schema.DefaultMaxReadLines)
	}
	if snippet.MaxLines != schema.DefaultMaxReadLines {
		t.Fatalf("max lines = %d, want %d", snippet.MaxLines, schema.DefaultMaxReadLines)
	}
	if !snippet.Truncated {
		t.Fatal("a 200 line member must be reported as truncated")
	}
	if snippet.TotalLines != longMethodBody {
		t.Fatalf("total lines = %d, want %d", snippet.TotalLines, longMethodBody)
	}
	if snippet.FirstLine != 5 {
		t.Fatalf("first line = %d, want 5", snippet.FirstLine)
	}
	if snippet.LastLine != 5+schema.DefaultMaxReadLines-1 {
		t.Fatalf("last line = %d", snippet.LastLine)
	}
	if len(strings.Split(snippet.Body, "\n")) != schema.DefaultMaxReadLines {
		t.Fatalf("body lines = %d", len(strings.Split(snippet.Body, "\n")))
	}
	if snippet.Warning != PrivateWarning {
		t.Fatalf("warning = %q", snippet.Warning)
	}
	if snippet.Authority.Tier != schema.TierPrimary {
		t.Fatalf("authority tier = %q, want %q", snippet.Authority.Tier, schema.TierPrimary)
	}
	if snippet.SourceFile != "net/minecraft/world/level/LongLevel.java" {
		t.Fatalf("source file = %q", snippet.SourceFile)
	}

	clamped, err := ix.Snippet(ctx, SnippetOptions{
		ClassName: "net.minecraft.world.level.LongLevel",
		Member:    "longMethod",
		MaxLines:  500,
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if len(clamped.Lines) != schema.DefaultMaxReadLines || clamped.MaxLines != schema.DefaultMaxReadLines {
		t.Fatalf("a larger request was not clamped: %d lines, max %d", len(clamped.Lines), clamped.MaxLines)
	}

	window, err := ix.Snippet(ctx, SnippetOptions{
		ClassName: "net.minecraft.world.level.LongLevel",
		Member:    "longMethod",
		StartLine: 100,
		MaxLines:  10,
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if len(window.Lines) != 10 {
		t.Fatalf("window lines = %d, want 10", len(window.Lines))
	}
	if window.FirstLine != 5+99 {
		t.Fatalf("window first line = %d", window.FirstLine)
	}
	if window.LastLine != 5+99+9 {
		t.Fatalf("window last line = %d", window.LastLine)
	}
	if !window.Truncated {
		t.Fatal("an offset window must be reported as truncated")
	}
	if window.TotalLines != longMethodBody {
		t.Fatalf("window total lines = %d", window.TotalLines)
	}
}

// TestSnippetReturnsShortMembersWhole asserts a member below the budget is
// returned completely.
func TestSnippetReturnsShortMembersWhole(t *testing.T) {
	ix := openFixtureIndex(t)
	snippet, err := ix.Snippet(context.Background(), SnippetOptions{
		ClassName: "net.minecraft.world.level.Level",
		Member:    "tick",
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if snippet.Truncated {
		t.Fatal("a 3 line member must not be truncated")
	}
	if snippet.TotalLines != 3 || len(snippet.Lines) != 3 {
		t.Fatalf("lines = %d, total = %d", len(snippet.Lines), snippet.TotalLines)
	}
	if snippet.MemberKind != MemberKindMethod {
		t.Fatalf("member kind = %q", snippet.MemberKind)
	}
	if snippet.ObfuscatedName != "bsr" {
		t.Fatalf("obfuscated name = %q", snippet.ObfuscatedName)
	}
	if !strings.Contains(snippet.Body, "this.depth--;") {
		t.Fatalf("body = %q", snippet.Body)
	}
}

// TestSnippetSelectsTheClassChunk asserts an empty member returns the class
// chunk and that a descriptor disambiguates overloads.
func TestSnippetSelectsTheClassChunk(t *testing.T) {
	ix := openFixtureIndex(t)
	ctx := context.Background()

	class, err := ix.Snippet(ctx, SnippetOptions{ClassName: "net.minecraft.world.level.Level"})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if class.MemberKind != MemberKindClass || class.Member != "" {
		t.Fatalf("class chunk = %+v", class)
	}
	if !strings.Contains(class.Body, "public void tick()") {
		t.Fatal("the class body does not cover the members")
	}
	if class.Truncated {
		t.Fatal("a short class body must not be truncated")
	}
	if len(class.Lines) != class.TotalLines {
		t.Fatalf("class lines = %d, want the whole body (%d)", len(class.Lines), class.TotalLines)
	}

	byDescriptor, err := ix.Snippet(ctx, SnippetOptions{
		ClassName:  "net.minecraft.world.level.Level",
		Member:     "tick",
		Descriptor: "public void tick()",
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if byDescriptor.Member != "tick" {
		t.Fatalf("member = %q", byDescriptor.Member)
	}
}

// TestSnippetNotFound asserts every miss is reported with ErrSnippetNotFound.
func TestSnippetNotFound(t *testing.T) {
	ix := openFixtureIndex(t)
	ctx := context.Background()

	cases := []SnippetOptions{
		{},
		{ClassName: "net.minecraft.Unknown"},
		{ClassName: "net.minecraft.world.level.Level", Member: "nope"},
		{ClassName: "net.minecraft.world.level.Level", Member: "tick", Descriptor: "public void other()"},
	}
	for _, opts := range cases {
		if _, err := ix.Snippet(ctx, opts); !errors.Is(err, ErrSnippetNotFound) {
			t.Fatalf("Snippet(%+v) = %v, want ErrSnippetNotFound", opts, err)
		}
	}
}

// TestSnippetStartLineIsClamped asserts a start line past the end still returns
// the last line instead of an empty or panicking slice.
func TestSnippetStartLineIsClamped(t *testing.T) {
	ix := openFixtureIndex(t)
	snippet, err := ix.Snippet(context.Background(), SnippetOptions{
		ClassName: "net.minecraft.world.level.Level",
		Member:    "tick",
		StartLine: 999,
	})
	if err != nil {
		t.Fatalf("Snippet() = %v", err)
	}
	if len(snippet.Lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(snippet.Lines))
	}
	if snippet.Lines[0] != "}" {
		t.Fatalf("last line = %q", snippet.Lines[0])
	}
	if !snippet.Truncated {
		t.Fatal("a window that starts past the first line must be truncated")
	}
}

// TestPackageLevelLookups asserts the convenience entry points open, query and
// close the pack.
func TestPackageLevelLookups(t *testing.T) {
	path := buildQueryPack(t, queryFixtureRows())
	ctx := context.Background()

	result, err := SearchVanilla(ctx, path, SearchOptions{Query: "tick"})
	if err != nil {
		t.Fatalf("SearchVanilla() = %v", err)
	}
	if len(result.Hits) == 0 {
		t.Fatal("SearchVanilla() returned no hits")
	}
	if result.Warning != PrivateWarning {
		t.Fatalf("warning = %q", result.Warning)
	}

	snippet, err := ReadVanillaSnippet(ctx, path, SnippetOptions{
		ClassName: "net.minecraft.world.level.Level",
		Member:    "tick",
	})
	if err != nil {
		t.Fatalf("ReadVanillaSnippet() = %v", err)
	}
	if !strings.Contains(snippet.Body, "tick") {
		t.Fatalf("body = %q", snippet.Body)
	}

	if _, err := SearchVanilla(ctx, filepath.Join(t.TempDir(), "missing.db"), SearchOptions{Query: "tick"}); err == nil {
		t.Fatal("SearchVanilla(missing) = nil error")
	}
	if _, err := ReadVanillaSnippet(ctx, filepath.Join(t.TempDir(), "missing.db"), SnippetOptions{}); err == nil {
		t.Fatal("ReadVanillaSnippet(missing) = nil error")
	}
}
