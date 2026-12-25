package tests

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/cli"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	packsync "github.com/smile-minecraft/mc-spec/internal/sync"
)

// releaseAsset is one pack shipped by the fake GitHub release.
type releaseAsset struct {
	Kind        schema.PackKind
	PackVersion string
	Version     string
	Asset       string
	Payload     []byte
	Compress    bool
}

// releaseServer serves a fake GitHub release over httptest and records every
// request path it answers.
type releaseServer struct {
	URL      string
	mu       sync.Mutex
	requests map[string]int
}

// count returns how often path was requested.
func (r *releaseServer) count(path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests[path]
}

// total returns the total number of pack downloads, ignoring manifest.json.
func (r *releaseServer) totalPackRequests() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	total := 0
	for path, count := range r.requests {
		if strings.HasSuffix(path, "manifest.json") {
			continue
		}
		total += count
	}
	return total
}

// newReleaseServer publishes assets as release tag over httptest.
func newReleaseServer(t *testing.T, tag, version string, assets []releaseAsset) *releaseServer {
	t.Helper()
	files := map[string][]byte{}
	manifest := schema.NewManifest(version)
	manifest.GeneratedAt = fixedTime
	manifest.Generator = "mc-spec-test"

	for _, asset := range assets {
		payload := asset.Payload
		if asset.Compress {
			payload = gzipBytes(t, payload)
		}
		files["/"+tag+"/"+asset.Asset] = payload
		manifest.Packs = append(manifest.Packs, schema.PackArtifact{
			Kind:             asset.Kind,
			MinecraftVersion: asset.Version,
			PackVersion:      asset.PackVersion,
			Path:             asset.Asset,
			SHA256:           sha256Hex(payload),
			SizeBytes:        int64(len(payload)),
			License:          schema.LicenseMIT,
			Source:           "mc-spec-test",
			AuthorityTier:    schema.TierPrimary,
			GeneratedAt:      fixedTime,
		})
	}
	manifest.Normalize()
	if err := manifest.Validate(); err != nil {
		t.Fatalf("invalid release manifest: %v", err)
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode release manifest: %v", err)
	}
	files["/"+tag+"/manifest.json"] = encoded

	recorder := &releaseServer{requests: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder.mu.Lock()
		recorder.requests[r.URL.Path]++
		recorder.mu.Unlock()
		payload, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	recorder.URL = server.URL
	return recorder
}

// gzipBytes compresses payload.
func gzipBytes(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	if _, err := writer.Write(payload); err != nil {
		t.Fatalf("gzip payload: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip payload: %v", err)
	}
	return buffer.Bytes()
}

// sha256Hex returns the lowercase hexadecimal SHA-256 of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// newEmptyCache returns an empty cache rooted at a real temporary directory.
func newEmptyCache(t *testing.T) (*cache.Cache, string) {
	t.Helper()
	root := realTempDir(t)
	handle, err := cache.New(root)
	if err != nil {
		t.Fatalf("open cache %s: %v", root, err)
	}
	if err := handle.EnsureLayout(); err != nil {
		t.Fatalf("prepare cache layout: %v", err)
	}
	return handle, root
}

// TestSyncInstallsVerifiesAndCaches covers the download, checksum, decompress
// and cache hit behaviour of one sync.
func TestSyncInstallsVerifiesAndCaches(t *testing.T) {
	ctx := context.Background()
	handle, _ := newEmptyCache(t)

	corePayload := []byte("core database payload for " + testVersion)
	wikiPayload := []byte("wiki database payload for " + testVersion)
	docsPayload := []byte("docs database payload for " + testVersion)
	release := newReleaseServer(t, "v"+testVersion, testVersion, []releaseAsset{
		{Kind: schema.PackCore, PackVersion: testPackVersion, Version: testVersion, Asset: "core-" + testVersion + ".db", Payload: corePayload},
		{Kind: schema.PackWiki, PackVersion: testPackVersion, Version: testVersion, Asset: "wiki-" + testVersion + ".db.gz", Payload: wikiPayload, Compress: true},
		{Kind: schema.PackDocs, PackVersion: testPackVersion, Version: testVersion, Asset: "docs-" + testVersion + ".db", Payload: docsPayload},
	})

	options := packsync.Options{
		Version: testVersion,
		BaseURL: release.URL,
		Cache:   handle,
	}
	result, err := packsync.Run(ctx, options)
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if len(result.Packs) != 3 {
		t.Fatalf("synced %d packs, want 3: %+v", len(result.Packs), result.Packs)
	}
	for _, pack := range result.Packs {
		if !pack.Downloaded || pack.Cached {
			t.Errorf("pack %s: downloaded=%v cached=%v, want a fresh download", pack.Kind, pack.Downloaded, pack.Cached)
		}
		if !fileExists(pack.Path) {
			t.Errorf("pack %s was not installed at %s", pack.Kind, pack.Path)
		}
		if len(pack.SHA256) != 64 {
			t.Errorf("pack %s recorded an invalid digest %q", pack.Kind, pack.SHA256)
		}
	}

	// The gzip asset must be installed decompressed and byte identical.
	wikiPath, err := handle.PackPath(schema.PackWiki, testPackVersion)
	if err != nil {
		t.Fatalf("resolve wiki pack path: %v", err)
	}
	installed, err := os.ReadFile(wikiPath)
	if err != nil {
		t.Fatalf("read the installed wiki pack: %v", err)
	}
	if !bytes.Equal(installed, wikiPayload) {
		t.Fatalf("the .db.gz asset was not installed decompressed: %q", installed)
	}

	// The cache manifest must now describe every installed pack.
	manifest, err := handle.LoadManifest()
	if err != nil {
		t.Fatalf("load cache manifest: %v", err)
	}
	if len(manifest.Packs) != 3 {
		t.Fatalf("cache manifest lists %d packs, want 3", len(manifest.Packs))
	}
	if artifact, ok := manifest.Find(schema.PackCore, testPackVersion); !ok {
		t.Fatalf("cache manifest has no core artifact")
	} else if artifact.SHA256 != sha256Hex(corePayload) {
		t.Fatalf("cache manifest core digest = %q, want %q", artifact.SHA256, sha256Hex(corePayload))
	}

	// A second sync must hit the cache and download nothing.
	downloads := release.totalPackRequests()
	second, err := packsync.Run(ctx, options)
	if err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	for _, pack := range second.Packs {
		if pack.Cached != true || pack.Downloaded {
			t.Errorf("pack %s: cached=%v downloaded=%v, want a cache hit", pack.Kind, pack.Cached, pack.Downloaded)
		}
	}
	if release.totalPackRequests() != downloads {
		t.Fatalf("a cache hit must not download again: %d -> %d", downloads, release.totalPackRequests())
	}

	// --force must re-download everything.
	forced := options
	forced.Force = true
	third, err := packsync.Run(ctx, forced)
	if err != nil {
		t.Fatalf("forced sync failed: %v", err)
	}
	for _, pack := range third.Packs {
		if pack.Cached || !pack.Downloaded {
			t.Errorf("pack %s: cached=%v downloaded=%v, want a forced download", pack.Kind, pack.Cached, pack.Downloaded)
		}
	}
	if release.totalPackRequests() != downloads*2 {
		t.Fatalf("a forced sync must download every pack again: %d -> %d", downloads, release.totalPackRequests())
	}
}

// TestSyncRejectsBadChecksumAndVanillaSrc covers the fail closed guards.
func TestSyncRejectsBadChecksumAndVanillaSrc(t *testing.T) {
	ctx := context.Background()

	// A tampered asset must never be installed.
	handle, _ := newEmptyCache(t)
	release := newReleaseServer(t, "v"+testVersion, testVersion, []releaseAsset{
		{Kind: schema.PackCore, PackVersion: testPackVersion, Version: testVersion, Asset: "core-" + testVersion + ".db", Payload: []byte("the real payload")},
	})
	tampered := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "manifest.json") {
			resp, err := http.Get(release.URL + r.URL.Path)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			_, _ = w.Write([]byte(readAll(t, resp)))
			return
		}
		_, _ = w.Write([]byte("a completely different payload"))
	}))
	t.Cleanup(tampered.Close)

	_, err := packsync.Run(ctx, packsync.Options{
		Version: testVersion,
		BaseURL: tampered.URL,
		Cache:   handle,
	})
	if !errors.Is(err, packsync.ErrChecksumMismatch) {
		t.Fatalf("expected a checksum mismatch, got %v", err)
	}
	corePath, err := handle.PackPath(schema.PackCore, testPackVersion)
	if err != nil {
		t.Fatalf("resolve core pack path: %v", err)
	}
	if fileExists(corePath) {
		t.Fatalf("a tampered asset must not be installed at %s", corePath)
	}

	// vanilla-src is never distributable.
	_, err = packsync.Run(ctx, packsync.Options{
		Version: testVersion,
		Packs:   []schema.PackKind{schema.PackVanillaSrc},
		BaseURL: release.URL,
		Cache:   handle,
	})
	if !errors.Is(err, packsync.ErrUnsupportedPack) {
		t.Fatalf("expected vanilla-src to be rejected, got %v", err)
	}

	// A version is mandatory.
	if _, err := packsync.Run(ctx, packsync.Options{Cache: handle}); !errors.Is(err, packsync.ErrVersionRequired) {
		t.Fatalf("expected a version requirement, got %v", err)
	}
}

// TestSyncCLIAndMCP covers the sync command on both surfaces.
func TestSyncCLIAndMCP(t *testing.T) {
	handle, root := newEmptyCache(t)
	payload := []byte("core database payload for the cli sync")
	release := newReleaseServer(t, "v"+testVersion, testVersion, []releaseAsset{
		{Kind: schema.PackCore, PackVersion: testPackVersion, Version: testVersion, Asset: "core-" + testVersion + ".db", Payload: payload},
	})

	var stdout, stderr bytes.Buffer
	code := cli.Run([]string{
		"sync", "--json",
		"--version", testVersion,
		"--base-url", release.URL,
		"--cache-dir", root,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("mc-spec sync exited with %d: %s", code, stderr.String())
	}
	var result packsync.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode sync output: %v\n%s", err, stdout.String())
	}
	if len(result.Packs) != 1 || result.Packs[0].Kind != schema.PackCore {
		t.Fatalf("cli sync installed %+v", result.Packs)
	}
	if !result.Packs[0].Downloaded {
		t.Fatalf("the first cli sync must download: %+v", result.Packs[0])
	}
	if _, err := handle.LoadManifest(); err != nil {
		t.Fatalf("the cli sync did not update the cache manifest: %v", err)
	}

	// The same release through the MCP tool surface must hit the cache.
	replies := mcpSession(t, root, []map[string]any{
		rpcMessage(1, "initialize", map[string]any{"protocolVersion": "2024-11-05"}),
		toolCall(2, "spec_sync", map[string]any{
			"version":  testVersion,
			"base_url": release.URL,
			"packs":    []string{"core"},
		}),
		rpcMessage(3, "shutdown", nil),
	})
	var synced packsync.Result
	decodeTool(t, replies, 2, &synced)
	if len(synced.Packs) != 1 {
		t.Fatalf("spec_sync installed %+v", synced.Packs)
	}
	if !synced.Packs[0].Cached || synced.Packs[0].Downloaded {
		t.Fatalf("spec_sync must reuse the cache: %+v", synced.Packs[0])
	}
}

// fileExists reports whether path is an existing regular file.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// readAll drains an HTTP response body.
func readAll(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return buffer.Bytes()
}
