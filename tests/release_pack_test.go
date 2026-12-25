package tests

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	packsync "github.com/smile-minecraft/mc-spec/internal/sync"
	"github.com/smile-minecraft/mc-spec/internal/vanilla"
)

// Release packaging contract.
const (
	// releaseOutEnv overrides the directory that receives the packaged release
	// artifacts. The release workflow sets it so the guard script can inspect
	// the same directory the test wrote.
	releaseOutEnv = "MC_SPEC_RELEASE_DIR"
	// releaseGenerator is recorded in the manifest of a packaged release.
	releaseGenerator = "mc-spec-release"
	// releaseManifestName is the manifest asset of a release.
	releaseManifestName = "manifest.json"
	// releaseChecksumSuffix is appended to every pack asset for its sha256sum
	// compatible checksum file.
	releaseChecksumSuffix = ".sha256"
)

// releaseKinds lists the packs a release ships, in publish order. The
// strictly local vanilla-src index is never part of a release.
var releaseKinds = []schema.PackKind{schema.PackCore, schema.PackWiki, schema.PackDocs}

// releaseAssetName returns the asset file name of one pack, for example
// "core-1.21.db.gz". The name is what mc-spec sync resolves out of the
// manifest, so it must never carry a path separator.
func releaseAssetName(kind schema.PackKind, version string) string {
	return string(kind) + "-" + version + ".db.gz"
}

// gzipPackAsset compresses data without a timestamp so two builds of the same
// pack produce byte identical assets.
func gzipPackAsset(t testing.TB, data []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(data); err != nil {
		t.Fatalf("gzip pack: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip stream: %v", err)
	}
	return buffer.Bytes()
}

// releaseSources returns the fixture pack path of every distributable kind.
func releaseSources(fx *fixture) map[schema.PackKind]string {
	return map[schema.PackKind]string{
		schema.PackCore: fx.CorePath,
		schema.PackWiki: fx.WikiPath,
		schema.PackDocs: fx.DocsPath,
	}
}

// packageRelease writes the gzipped packs, their checksum files and the
// release manifest into outDir, exactly as the release workflow publishes
// them. The returned manifest is the one written to manifest.json.
func packageRelease(t testing.TB, fx *fixture, outDir string) *schema.Manifest {
	t.Helper()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("create release directory %s: %v", outDir, err)
	}
	sources := releaseSources(fx)
	manifest := schema.NewManifest(fx.Version)
	manifest.GeneratedAt = fixedTime
	manifest.Generator = releaseGenerator

	for _, kind := range releaseKinds {
		source := sources[kind]
		if source == "" {
			t.Fatalf("no fixture pack for %s", kind)
		}
		plain, err := os.ReadFile(source)
		if err != nil {
			t.Fatalf("read %s pack %s: %v", kind, source, err)
		}
		asset := releaseAssetName(kind, fx.Version)
		compressed := gzipPackAsset(t, plain)
		assetPath := filepath.Join(outDir, asset)
		if err := os.WriteFile(assetPath, compressed, 0o644); err != nil {
			t.Fatalf("write release asset %s: %v", assetPath, err)
		}
		digest := sha256Hex(compressed)
		checksum := digest + "  " + asset + "\n"
		if err := os.WriteFile(assetPath+releaseChecksumSuffix, []byte(checksum), 0o644); err != nil {
			t.Fatalf("write checksum file of %s: %v", asset, err)
		}
		manifest.Packs = append(manifest.Packs, schema.PackArtifact{
			Kind:             kind,
			MinecraftVersion: fx.Version,
			PackVersion:      testPackVersion,
			Path:             asset,
			SHA256:           digest,
			SizeBytes:        int64(len(compressed)),
			License:          kind.DefaultLicense(),
			Source:           kind.DefaultSource(),
			AuthorityTier:    kind.AuthorityTier(),
			LocalOnly:        kind.LocalOnly(),
			GeneratedAt:      fixedTime,
		})
	}

	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		t.Fatalf("release manifest is invalid: %v", err)
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("encode release manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, releaseManifestName), append(encoded, '\n'), 0o644); err != nil {
		t.Fatalf("write release manifest: %v", err)
	}
	return manifest
}

// releaseGuardFindings inspects a packaged release directory and returns every
// contract violation it found. An empty result means the directory may be
// published.
func releaseGuardFindings(t testing.TB, outDir string, version string) []string {
	t.Helper()
	problems := make([]string, 0, 4)

	allowed := map[string]bool{releaseManifestName: true}
	for _, kind := range releaseKinds {
		asset := releaseAssetName(kind, version)
		allowed[asset] = true
		allowed[asset+releaseChecksumSuffix] = true
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		return []string{"read release directory: " + err.Error()}
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			problems = append(problems, "release directory contains a subdirectory: "+name)
			continue
		}
		if !allowed[name] {
			problems = append(problems, "unexpected release asset: "+name)
		}
		lowered := strings.ToLower(name)
		if strings.Contains(lowered, "vanilla") || strings.Contains(lowered, "local-src") {
			problems = append(problems, "local-only artifact name in release directory: "+name)
		}
		if strings.HasSuffix(lowered, ".java") {
			problems = append(problems, "decompiled java file in release directory: "+name)
		}
	}

	raw, err := os.ReadFile(filepath.Join(outDir, releaseManifestName))
	if err != nil {
		return append(problems, "read release manifest: "+err.Error())
	}
	var manifest schema.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return append(problems, "decode release manifest: "+err.Error())
	}
	if err := manifest.Validate(); err != nil {
		problems = append(problems, "invalid release manifest: "+err.Error())
	}

	seen := map[schema.PackKind]bool{}
	for _, artifact := range manifest.Packs {
		if artifact.LocalOnly || artifact.Kind == schema.PackVanillaSrc {
			problems = append(problems, "manifest ships a local-only pack: "+string(artifact.Kind))
			continue
		}
		if !isReleaseKind(artifact.Kind) {
			problems = append(problems, "manifest ships an unsupported pack: "+string(artifact.Kind))
			continue
		}
		if seen[artifact.Kind] {
			problems = append(problems, "manifest ships "+string(artifact.Kind)+" twice")
		}
		seen[artifact.Kind] = true
		if strings.ContainsAny(artifact.Path, "/\\") || strings.Contains(artifact.Path, "..") {
			problems = append(problems, "manifest path escapes the release: "+artifact.Path)
		}
		if !strings.HasSuffix(artifact.Path, ".db.gz") {
			problems = append(problems, "manifest asset is not a compressed pack: "+artifact.Path)
		}
		if artifact.License == "" || artifact.AuthorityTier == "" {
			problems = append(problems, "manifest artifact "+artifact.Path+" carries no license or authority tier")
		}
		assetPath := filepath.Join(outDir, artifact.Path)
		payload, err := os.ReadFile(assetPath)
		if err != nil {
			problems = append(problems, "manifest asset is missing: "+artifact.Path)
			continue
		}
		if got := sha256Hex(payload); !strings.EqualFold(got, artifact.SHA256) {
			problems = append(problems, "manifest digest mismatch for "+artifact.Path)
		}
		if int64(len(payload)) != artifact.SizeBytes {
			problems = append(problems, "manifest size mismatch for "+artifact.Path)
		}
		checksumRaw, err := os.ReadFile(assetPath + releaseChecksumSuffix)
		if err != nil {
			problems = append(problems, "checksum file is missing: "+artifact.Path+releaseChecksumSuffix)
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(string(checksumRaw)), artifact.SHA256+"  "+artifact.Path) {
			problems = append(problems, "checksum file does not match "+artifact.Path)
		}
		if !hasSQLiteHeader(t, payload) {
			problems = append(problems, "asset "+artifact.Path+" does not decompress to a SQLite pack")
		}
	}
	for _, kind := range releaseKinds {
		if !seen[kind] {
			problems = append(problems, "manifest is missing the "+string(kind)+" pack")
		}
	}
	sort.Strings(problems)
	return problems
}

// isReleaseKind reports whether kind may be shipped in a release.
func isReleaseKind(kind schema.PackKind) bool {
	for _, allowed := range releaseKinds {
		if allowed == kind {
			return true
		}
	}
	return false
}

// hasSQLiteHeader reports whether the gzip payload decompresses to a SQLite
// database.
func hasSQLiteHeader(t testing.TB, payload []byte) bool {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return false
	}
	defer reader.Close()
	header := make([]byte, len(sqliteMagic))
	if _, err := io.ReadFull(reader, header); err != nil {
		return false
	}
	return bytes.Equal(header, sqliteMagic)
}

// sqliteMagic is the header every SQLite database starts with.
var sqliteMagic = []byte("SQLite format 3\x00")

// serveRelease publishes a packaged release directory over httptest using the
// GitHub Releases URL layout: /<tag>/<asset>.
func serveRelease(t *testing.T, outDir, tag string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/" + tag + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
			http.NotFound(w, r)
			return
		}
		payload, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestReleasePackaging builds the release artifacts of a knowledge pack release
// and asserts every guard of the publishing pipeline: the artifact names, the
// checksums, the manifest contents and the absence of local-only artifacts.
// When MC_SPEC_RELEASE_DIR is set the artifacts are written there instead of a
// temporary directory, so the release workflow can inspect the same directory.
func TestReleasePackaging(t *testing.T) {
	fx := newFixture(t)
	outDir := strings.TrimSpace(os.Getenv(releaseOutEnv))
	if outDir == "" {
		outDir = t.TempDir()
	}

	manifest := packageRelease(t, fx, outDir)
	if len(manifest.Packs) != len(releaseKinds) {
		t.Fatalf("release manifest carries %d packs, want %d", len(manifest.Packs), len(releaseKinds))
	}
	if problems := releaseGuardFindings(t, outDir, fx.Version); len(problems) > 0 {
		t.Fatalf("release directory violates the packaging contract: %v", problems)
	}
	if err := vanilla.AuditNoLeak(outDir); err != nil {
		t.Fatalf("release directory leaks local-only artifacts: %v", err)
	}
	for _, artifact := range manifest.Packs {
		if artifact.AuthorityTier == schema.TierArbiter {
			t.Errorf("pack %s claims the arbiter tier", artifact.Kind)
		}
	}
	wiki, ok := manifest.Find(schema.PackWiki, testPackVersion)
	if !ok {
		t.Fatalf("release manifest has no wiki pack: %+v", manifest.Packs)
	}
	if wiki.License != schema.LicenseWikiCCBYSA {
		t.Fatalf("wiki pack license = %q, want %q", wiki.License, schema.LicenseWikiCCBYSA)
	}
}

// TestReleasePackagingIsDeterministic asserts two packaging runs of the same
// fixture produce byte identical assets, so a re-run of the workflow never
// republishes different bytes for the same version.
func TestReleasePackagingIsDeterministic(t *testing.T) {
	fx := newFixture(t)
	first := t.TempDir()
	second := t.TempDir()
	packageRelease(t, fx, first)
	packageRelease(t, fx, second)
	for _, kind := range releaseKinds {
		asset := releaseAssetName(kind, fx.Version)
		a, err := os.ReadFile(filepath.Join(first, asset))
		if err != nil {
			t.Fatalf("read %s from the first build: %v", asset, err)
		}
		b, err := os.ReadFile(filepath.Join(second, asset))
		if err != nil {
			t.Fatalf("read %s from the second build: %v", asset, err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("asset %s is not reproducible across builds", asset)
		}
	}
}

// TestReleaseArtifactsSyncBackIntoCache serves a packaged release over HTTP and
// runs the real sync pipeline against it, which proves the published layout is
// exactly what mc-spec sync consumes.
func TestReleaseArtifactsSyncBackIntoCache(t *testing.T) {
	fx := newFixture(t)
	outDir := t.TempDir()
	packageRelease(t, fx, outDir)

	tag := "v" + fx.Version
	server := serveRelease(t, outDir, tag)

	cacheRoot := realTempDir(t)
	handle, err := cache.New(cacheRoot)
	if err != nil {
		t.Fatalf("open sync cache %s: %v", cacheRoot, err)
	}
	if err := handle.EnsureLayout(); err != nil {
		t.Fatalf("prepare sync cache layout: %v", err)
	}

	result, err := packsync.Run(context.Background(), packsync.Options{
		Version: fx.Version,
		BaseURL: server.URL,
		Tag:     tag,
		Cache:   handle,
	})
	if err != nil {
		t.Fatalf("sync the packaged release: %v", err)
	}
	if len(result.Packs) != len(releaseKinds) {
		t.Fatalf("sync installed %d packs, want %d", len(result.Packs), len(releaseKinds))
	}
	for _, pack := range result.Packs {
		if !pack.Downloaded {
			t.Errorf("pack %s was not downloaded from the release", pack.Kind)
		}
		if !pack.Compressed {
			t.Errorf("pack %s was not shipped compressed", pack.Kind)
		}
		if pack.Asset != releaseAssetName(pack.Kind, fx.Version) {
			t.Errorf("pack %s asset = %q", pack.Kind, pack.Asset)
		}
	}

	engine, err := query.Open(query.Options{Cache: handle, Version: fx.Version})
	if err != nil {
		t.Fatalf("open query engine over the synced cache: %v", err)
	}
	defer func() { _ = engine.Close() }()
	packets, err := engine.LookupPacket(context.Background(), query.PacketQuery{
		Query:   "give_item",
		Version: fx.Version,
		Limit:   5,
	})
	if err != nil {
		t.Fatalf("query the synced core pack: %v", err)
	}
	if packets.Count == 0 {
		t.Fatalf("the synced core pack answered without a hit: %+v", packets)
	}
}

// TestRepoRootHasNoVanillaLeak asserts the working tree of the project carries
// no local-only decompiled artifact, which is the same guard the release
// workflow runs before it publishes anything.
func TestRepoRootHasNoVanillaLeak(t *testing.T) {
	root, err := filepath.Abs(filepath.Join(".."))
	if err != nil {
		t.Fatalf("resolve the repository root: %v", err)
	}
	if err := vanilla.AuditNoLeak(root); err != nil {
		t.Fatalf("repository %s leaks local-only artifacts: %v", root, err)
	}
}
