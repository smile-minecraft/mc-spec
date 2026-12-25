package vanilla

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ManifestURL is the official Mojang version manifest endpoint.
const ManifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"

// Download limits and timeouts.
const (
	// DefaultHTTPTimeout bounds a single artifact download.
	DefaultHTTPTimeout = 5 * time.Minute
	// MaxArtifactBytes caps a single response body. The server jar is roughly
	// 50 MiB, so the cap leaves plenty of head room.
	MaxArtifactBytes = 512 << 20
)

// ErrChecksumMismatch is returned when a downloaded artifact does not match the
// SHA-1 published in the version metadata.
var ErrChecksumMismatch = errors.New("vanilla: sha1 checksum mismatch")

// VersionRef is one entry of the Mojang version manifest.
type VersionRef struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	URL         string `json:"url"`
	SHA1        string `json:"sha1,omitempty"`
	ReleaseTime string `json:"releaseTime,omitempty"`
}

// VersionManifest is the Mojang version manifest document.
type VersionManifest struct {
	Latest struct {
		Release  string `json:"release"`
		Snapshot string `json:"snapshot"`
	} `json:"latest"`
	Versions []VersionRef `json:"versions"`
}

// ParseVersionManifest decodes a version manifest document.
func ParseVersionManifest(data []byte) (*VersionManifest, error) {
	var manifest VersionManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("vanilla: parse version manifest: %w", err)
	}
	if len(manifest.Versions) == 0 {
		return nil, errors.New("vanilla: version manifest lists no versions")
	}
	return &manifest, nil
}

// Find returns the manifest entry of one version id.
func (m *VersionManifest) Find(id string) (VersionRef, bool) {
	if m == nil {
		return VersionRef{}, false
	}
	for _, ref := range m.Versions {
		if ref.ID == id {
			return ref, true
		}
	}
	return VersionRef{}, false
}

// Download is one downloadable artifact of a version.
type Download struct {
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

// VersionMetadata is the per version document the manifest points at. Only the
// downloads the indexer needs are modelled.
type VersionMetadata struct {
	ID        string              `json:"id"`
	Type      string              `json:"type"`
	MainClass string              `json:"mainClass"`
	Downloads map[string]Download `json:"downloads"`
}

// ParseVersionMetadata decodes a version metadata document.
func ParseVersionMetadata(data []byte) (*VersionMetadata, error) {
	var meta VersionMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("vanilla: parse version metadata: %w", err)
	}
	return &meta, nil
}

// ServerDownload returns the server jar entry.
func (m *VersionMetadata) ServerDownload() (Download, bool) {
	if m == nil {
		return Download{}, false
	}
	dl, ok := m.Downloads["server"]
	if !ok || strings.TrimSpace(dl.URL) == "" {
		return Download{}, false
	}
	return dl, true
}

// MappingsDownload returns the official ProGuard mappings entry.
func (m *VersionMetadata) MappingsDownload() (Download, bool) {
	if m == nil {
		return Download{}, false
	}
	dl, ok := m.Downloads["server_mappings"]
	if !ok || strings.TrimSpace(dl.URL) == "" {
		return Download{}, false
	}
	return dl, true
}

// Fetcher downloads the official artifacts through an injectable HTTP client,
// which is what keeps the tests offline.
type Fetcher struct {
	// Client performs the requests. A client with DefaultHTTPTimeout is used
	// when it is nil.
	Client *http.Client
	// ManifestURL overrides the manifest endpoint.
	ManifestURL string
	// MaxBytes caps a single response body. MaxArtifactBytes is used when it is
	// zero.
	MaxBytes int64
}

// NewFetcher returns a Fetcher that uses client.
func NewFetcher(client *http.Client) *Fetcher {
	if client == nil {
		client = &http.Client{Timeout: DefaultHTTPTimeout}
	}
	return &Fetcher{Client: client}
}

// client returns the HTTP client to use.
func (f *Fetcher) client() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	return &http.Client{Timeout: DefaultHTTPTimeout}
}

// manifestURL returns the manifest endpoint to use.
func (f *Fetcher) manifestURL() string {
	if strings.TrimSpace(f.ManifestURL) != "" {
		return f.ManifestURL
	}
	return ManifestURL
}

// maxBytes returns the response size cap.
func (f *Fetcher) maxBytes() int64 {
	if f.MaxBytes > 0 {
		return f.MaxBytes
	}
	return MaxArtifactBytes
}

// get performs a GET request and returns the body, bounded by maxBytes.
func (f *Fetcher) get(ctx context.Context, url string) ([]byte, error) {
	if strings.TrimSpace(url) == "" {
		return nil, errors.New("vanilla: empty URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("vanilla: build request for %q: %w", url, err)
	}
	resp, err := f.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("vanilla: GET %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vanilla: GET %s: unexpected status %s", url, resp.Status)
	}
	limit := f.maxBytes()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("vanilla: GET %s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("vanilla: GET %s: response exceeds %d bytes", url, limit)
	}
	return data, nil
}

// VersionManifest downloads and decodes the version manifest.
func (f *Fetcher) VersionManifest(ctx context.Context) (*VersionManifest, error) {
	data, err := f.get(ctx, f.manifestURL())
	if err != nil {
		return nil, err
	}
	return ParseVersionManifest(data)
}

// VersionMetadata downloads and decodes the metadata document of one version.
func (f *Fetcher) VersionMetadata(ctx context.Context, ref VersionRef) (*VersionMetadata, error) {
	data, err := f.get(ctx, ref.URL)
	if err != nil {
		return nil, err
	}
	meta, err := ParseVersionMetadata(data)
	if err != nil {
		return nil, err
	}
	if meta.ID == "" {
		meta.ID = ref.ID
	}
	return meta, nil
}

// Resolve looks a version up in the manifest and downloads its metadata.
func (f *Fetcher) Resolve(ctx context.Context, version string) (VersionRef, *VersionMetadata, error) {
	manifest, err := f.VersionManifest(ctx)
	if err != nil {
		return VersionRef{}, nil, err
	}
	ref, ok := manifest.Find(version)
	if !ok {
		return VersionRef{}, nil, fmt.Errorf("vanilla: version %q is not in the manifest", version)
	}
	meta, err := f.VersionMetadata(ctx, ref)
	if err != nil {
		return VersionRef{}, nil, err
	}
	return ref, meta, nil
}

// Download fetches one artifact to dest, verifying the published SHA-1 and size
// before the file is moved into place. A failed verification removes the
// partial file, so a corrupt artifact never reaches the index.
func (f *Fetcher) Download(ctx context.Context, dl Download, dest string) (int64, error) {
	if strings.TrimSpace(dl.URL) == "" {
		return 0, errors.New("vanilla: download has no URL")
	}
	if strings.TrimSpace(dest) == "" {
		return 0, errors.New("vanilla: download has no destination")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, fmt.Errorf("vanilla: create directory for %q: %w", dest, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dl.URL, nil)
	if err != nil {
		return 0, fmt.Errorf("vanilla: build request for %q: %w", dl.URL, err)
	}
	resp, err := f.client().Do(req)
	if err != nil {
		return 0, fmt.Errorf("vanilla: GET %s: %w", dl.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("vanilla: GET %s: unexpected status %s", dl.URL, resp.Status)
	}

	partial := dest + ".part"
	file, err := os.Create(partial)
	if err != nil {
		return 0, fmt.Errorf("vanilla: create %q: %w", partial, err)
	}
	digest := sha1.New()
	written, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(resp.Body, f.maxBytes()+1))
	closeErr := file.Close()
	if copyErr != nil {
		_ = os.Remove(partial)
		return 0, fmt.Errorf("vanilla: download %s: %w", dl.URL, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(partial)
		return 0, fmt.Errorf("vanilla: write %q: %w", partial, closeErr)
	}
	if written > f.maxBytes() {
		_ = os.Remove(partial)
		return 0, fmt.Errorf("vanilla: download %s: exceeds %d bytes", dl.URL, f.maxBytes())
	}
	if dl.Size > 0 && written != dl.Size {
		_ = os.Remove(partial)
		return 0, fmt.Errorf("%w: size %d, want %d", ErrChecksumMismatch, written, dl.Size)
	}
	if dl.SHA1 != "" {
		got := hex.EncodeToString(digest.Sum(nil))
		if !strings.EqualFold(got, dl.SHA1) {
			_ = os.Remove(partial)
			return 0, fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, got, dl.SHA1)
		}
	}
	if err := os.Rename(partial, dest); err != nil {
		_ = os.Remove(partial)
		return 0, fmt.Errorf("vanilla: move %q into place: %w", dest, err)
	}
	return written, nil
}

// VerifyFileSHA1 reports whether an existing file still matches a digest. It
// lets the indexer skip a download that already happened.
func VerifyFileSHA1(path, want string) (bool, error) {
	if strings.TrimSpace(want) == "" {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("vanilla: open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	digest := sha1.New()
	if _, err := io.Copy(digest, file); err != nil {
		return false, fmt.Errorf("vanilla: hash %q: %w", path, err)
	}
	return strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), want), nil
}
