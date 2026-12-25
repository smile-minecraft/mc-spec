package vanilla

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// manifestFixture is the smallest manifest that still exercises the parser.
const manifestFixture = `{
  "latest": {"release": "1.21.4", "snapshot": "24w44a"},
  "versions": [
    {"id": "1.21.4", "type": "release", "url": "%s", "sha1": "abc", "releaseTime": "2024-12-03T10:00:00+00:00"},
    {"id": "1.20.4", "type": "release", "url": "http://example.invalid/1.20.4.json"}
  ]
}`

// metadataFixture is a trimmed version metadata document.
const metadataFixture = `{
  "id": "1.21.4",
  "type": "release",
  "mainClass": "net.minecraft.server.Main",
  "downloads": {
    "server": {"sha1": "%s", "size": %d, "url": "%s"},
    "server_mappings": {"sha1": "%s", "size": %d, "url": "%s"}
  }
}`

// sha1Hex returns the hex SHA-1 of data.
func sha1Hex(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

// TestParseVersionManifest asserts the manifest parser keeps the entries the
// indexer looks up.
func TestParseVersionManifest(t *testing.T) {
	manifest, err := ParseVersionManifest([]byte(strings.Replace(manifestFixture, "%s", "http://example.invalid/1.21.4.json", 1)))
	if err != nil {
		t.Fatalf("ParseVersionManifest() = %v", err)
	}
	if manifest.Latest.Release != "1.21.4" {
		t.Fatalf("latest release = %q", manifest.Latest.Release)
	}
	if len(manifest.Versions) != 2 {
		t.Fatalf("versions = %d, want 2", len(manifest.Versions))
	}
	ref, ok := manifest.Find("1.21.4")
	if !ok {
		t.Fatal("Find(1.21.4) = false")
	}
	if ref.URL != "http://example.invalid/1.21.4.json" {
		t.Fatalf("ref URL = %q", ref.URL)
	}
	if _, ok := manifest.Find("1.0.0"); ok {
		t.Fatal("Find(1.0.0) = true, want false")
	}
	var nilManifest *VersionManifest
	if _, ok := nilManifest.Find("1.21.4"); ok {
		t.Fatal("Find on a nil manifest = true")
	}

	if _, err := ParseVersionManifest([]byte("{")); err == nil {
		t.Fatal("ParseVersionManifest(invalid) = nil error")
	}
	if _, err := ParseVersionManifest([]byte(`{"versions":[]}`)); err == nil {
		t.Fatal("ParseVersionManifest(no versions) = nil error")
	}
}

// TestParseVersionMetadata asserts the downloads the indexer needs are exposed.
func TestParseVersionMetadata(t *testing.T) {
	raw := fmt.Sprintf(metadataFixture,
		"sha-server", 12, "http://example.invalid/artifact",
		"sha-mappings", 12, "http://example.invalid/artifact")
	meta, err := ParseVersionMetadata([]byte(raw))
	if err != nil {
		t.Fatalf("ParseVersionMetadata() = %v", err)
	}
	if meta.ID != "1.21.4" || meta.MainClass != "net.minecraft.server.Main" {
		t.Fatalf("metadata = %+v", meta)
	}
	server, ok := meta.ServerDownload()
	if !ok || server.URL != "http://example.invalid/artifact" {
		t.Fatalf("ServerDownload() = %+v, %v", server, ok)
	}
	mappings, ok := meta.MappingsDownload()
	if !ok || mappings.URL != "http://example.invalid/artifact" {
		t.Fatalf("MappingsDownload() = %+v, %v", mappings, ok)
	}

	empty := &VersionMetadata{Downloads: map[string]Download{"server": {URL: ""}}}
	if _, ok := empty.ServerDownload(); ok {
		t.Fatal("ServerDownload() on an empty entry = true")
	}
	if _, ok := empty.MappingsDownload(); ok {
		t.Fatal("MappingsDownload() on a missing entry = true")
	}
	var nilMeta *VersionMetadata
	if _, ok := nilMeta.ServerDownload(); ok {
		t.Fatal("ServerDownload() on a nil metadata = true")
	}
}

// TestFetcherResolve walks the manifest, the metadata and the artifacts through
// an offline HTTP server.
func TestFetcherResolve(t *testing.T) {
	jar := []byte("pretend this is a server jar")
	mappings := []byte("net.minecraft.world.level.Level -> bsr:\n")

	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Replace(manifestFixture, "%s", server.URL+"/1.21.4.json", 1)))
	})
	mux.HandleFunc("/1.21.4.json", func(w http.ResponseWriter, r *http.Request) {
		raw := fmt.Sprintf(metadataFixture,
			sha1Hex(jar), len(jar), server.URL+"/server.jar",
			sha1Hex(mappings), len(mappings), server.URL+"/mappings.txt")
		_, _ = w.Write([]byte(raw))
	})
	mux.HandleFunc("/server.jar", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(jar) })
	mux.HandleFunc("/mappings.txt", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(mappings) })
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	server = httptest.NewServer(mux)
	defer server.Close()

	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"

	ref, meta, err := fetcher.Resolve(context.Background(), "1.21.4")
	if err != nil {
		t.Fatalf("Resolve() = %v", err)
	}
	if ref.ID != "1.21.4" {
		t.Fatalf("ref = %+v", ref)
	}
	if _, ok := meta.ServerDownload(); !ok {
		t.Fatal("ServerDownload() = false")
	}
	if _, _, err := fetcher.Resolve(context.Background(), "9.9.9"); err == nil {
		t.Fatal("Resolve(9.9.9) = nil error")
	}

	dest := filepath.Join(t.TempDir(), "server.jar")
	dl := Download{SHA1: sha1Hex(jar), Size: int64(len(jar)), URL: server.URL + "/server.jar"}
	written, err := fetcher.Download(context.Background(), dl, dest)
	if err != nil {
		t.Fatalf("Download() = %v", err)
	}
	if written != int64(len(jar)) {
		t.Fatalf("written = %d, want %d", written, len(jar))
	}
	stored, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("ReadFile() = %v", err)
	}
	if string(stored) != string(jar) {
		t.Fatalf("downloaded content = %q", stored)
	}
	if _, err := os.Stat(dest + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial file left behind: %v", err)
	}

	ok, err := VerifyFileSHA1(dest, dl.SHA1)
	if err != nil || !ok {
		t.Fatalf("VerifyFileSHA1() = %v, %v", ok, err)
	}
	ok, err = VerifyFileSHA1(dest, "deadbeef")
	if err != nil || ok {
		t.Fatalf("VerifyFileSHA1(mismatch) = %v, %v", ok, err)
	}
	ok, err = VerifyFileSHA1(filepath.Join(t.TempDir(), "missing"), dl.SHA1)
	if err != nil || ok {
		t.Fatalf("VerifyFileSHA1(missing) = %v, %v", ok, err)
	}
	ok, err = VerifyFileSHA1(dest, "")
	if err != nil || ok {
		t.Fatalf("VerifyFileSHA1(empty digest) = %v, %v", ok, err)
	}

	// A wrong digest removes the partial file and reports the mismatch.
	bad := filepath.Join(t.TempDir(), "server.jar")
	badDL := Download{SHA1: strings.Repeat("0", 40), Size: int64(len(jar)), URL: server.URL + "/server.jar"}
	if _, err := fetcher.Download(context.Background(), badDL, bad); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Download(bad digest) = %v, want ErrChecksumMismatch", err)
	}
	if _, err := os.Stat(bad); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("mismatched download left a file behind: %v", err)
	}

	// A wrong size is refused as well.
	badSize := filepath.Join(t.TempDir(), "server.jar")
	sizeDL := Download{SHA1: sha1Hex(jar), Size: int64(len(jar)) + 5, URL: server.URL + "/server.jar"}
	if _, err := fetcher.Download(context.Background(), sizeDL, badSize); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Download(bad size) = %v, want ErrChecksumMismatch", err)
	}

	// A non 200 answer is reported, not silently accepted.
	statusDest := filepath.Join(t.TempDir(), "boom.bin")
	if _, err := fetcher.Download(context.Background(), Download{URL: server.URL + "/boom"}, statusDest); err == nil {
		t.Fatal("Download(500) = nil error")
	}
	if _, err := fetcher.Download(context.Background(), Download{URL: ""}, statusDest); err == nil {
		t.Fatal("Download(no URL) = nil error")
	}
	if _, err := fetcher.Download(context.Background(), Download{URL: server.URL + "/server.jar"}, ""); err == nil {
		t.Fatal("Download(no destination) = nil error")
	}
}

// TestFetcherVersionManifestUsesEndpoint asserts the manifest endpoint override
// is honoured and a bad endpoint fails loudly.
func TestFetcherVersionManifestUsesEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client())
	fetcher.ManifestURL = server.URL + "/manifest.json"
	if _, err := fetcher.VersionManifest(context.Background()); err == nil {
		t.Fatal("VersionManifest() on a failing endpoint = nil error")
	}

	fetcher.MaxBytes = 8
	fetcher.ManifestURL = ""
	if _, err := fetcher.VersionManifest(context.Background()); err == nil {
		t.Fatal("VersionManifest() with a tiny budget = nil error")
	}
}
