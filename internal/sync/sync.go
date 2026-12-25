// Package sync downloads mc-spec knowledge packs from GitHub Releases on
// demand and installs them into the local cache.
//
// A release publishes a manifest.json describing every pack artifact of one
// Minecraft version together with its SHA-256 digest. This package
// fetches that manifest, downloads only the packs the user asked for, verifies
// every byte against the published digest, transparently decompresses
// .db.gz assets, and installs the result atomically under
// <cache>/packs/<pack>/<version>.db before updating the local manifest.json.
//
// The strictly local decompiled vanilla index (vanilla-src) is never
// distributable, so it is rejected outright: it may only be produced on the
// user's machine by "mc-spec index-vanilla".
package sync

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	pathpkg "path"
	"strings"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Release layout constants.
const (
	// DefaultOwner is the GitHub organisation that publishes the releases.
	DefaultOwner = "smile-minecraft"
	// DefaultRepo is the GitHub repository that publishes the releases.
	DefaultRepo = "mc-spec"
	// DefaultBaseURL is the release download base of the default repository.
	DefaultBaseURL = "https://github.com/" + DefaultOwner + "/" + DefaultRepo + "/releases/download"
	// ManifestAsset is the manifest file name inside a release tag.
	ManifestAsset = "manifest.json"
	// GzipSuffix marks a compressed pack asset.
	GzipSuffix = ".gz"
)

// Download bounds. They keep a hostile or misconfigured server from streaming
// an unbounded body into memory.
const (
	// DefaultTimeout bounds one HTTP request when the caller passes no client.
	DefaultTimeout = 60 * time.Second
	// MaxManifestBytes caps manifest.json.
	MaxManifestBytes = 8 << 20
	// MaxAssetBytes caps a single pack download and its decompressed form.
	MaxAssetBytes = 1 << 30
)

// Errors returned by this package.
var (
	// ErrUnsupportedPack is returned for a pack kind that is never distributed
	// through releases, which is vanilla-src.
	ErrUnsupportedPack = errors.New("sync: pack kind is not distributable")
	// ErrVersionRequired is returned when no Minecraft version is given.
	ErrVersionRequired = errors.New("sync: minecraft version is required")
	// ErrHTTPStatus is returned for a non 200 response.
	ErrHTTPStatus = errors.New("sync: unexpected http status")
	// ErrTooLarge is returned when a download exceeds its size budget.
	ErrTooLarge = errors.New("sync: download too large")
	// ErrChecksumMismatch is returned when a download does not match the
	// digest published in the release manifest.
	ErrChecksumMismatch = errors.New("sync: checksum mismatch")
	// ErrNoPackInManifest is returned when the release manifest holds none of
	// the requested packs.
	ErrNoPackInManifest = errors.New("sync: pack not found in release manifest")
	// ErrInvalidManifest is returned when manifest.json cannot be used.
	ErrInvalidManifest = errors.New("sync: invalid release manifest")
)

// DistributablePacks returns the pack kinds a release may ship, in the order
// a sync installs them.
func DistributablePacks() []schema.PackKind {
	return []schema.PackKind{schema.PackCore, schema.PackWiki, schema.PackDocs}
}

// Options configures one sync run.
type Options struct {
	// Version is the Minecraft version to sync. It selects the release
	// tag (v<version>) and filters the packs of the release manifest.
	Version string
	// Packs restricts the sync to some pack kinds. An empty slice syncs every
	// distributable pack the release manifest lists.
	Packs []schema.PackKind
	// BaseURL overrides the release download base URL. It exists so tests can
	// point the sync at an httptest server.
	BaseURL string
	// Tag overrides the release tag. It defaults to "v" + Version.
	Tag string
	// ManifestURL overrides the fully qualified manifest URL.
	ManifestURL string
	// Client overrides the HTTP client.
	Client *http.Client
	// Cache overrides the cache handle. The default cache root is used when it
	// is nil.
	Cache *cache.Cache
	// Force re-downloads a pack even when the local copy already matches its
	// recorded SHA-256.
	Force bool
	// Progress, when set, receives one human readable line per step.
	Progress func(line string)
}

// PackResult describes what happened to one pack.
type PackResult struct {
	Kind             schema.PackKind `json:"kind"`
	MinecraftVersion string          `json:"minecraft_version"`
	PackVersion      string          `json:"pack_version"`
	Path             string          `json:"path"`
	Asset            string          `json:"asset"`
	SHA256           string          `json:"sha256"`
	SizeBytes        int64           `json:"size_bytes"`
	Compressed       bool            `json:"compressed"`
	// Cached reports that the local copy already matched the recorded digest
	// and no download happened.
	Cached bool `json:"cached"`
	// Downloaded reports that bytes were fetched from the release.
	Downloaded      bool  `json:"downloaded"`
	DownloadedBytes int64 `json:"downloaded_bytes,omitempty"`
}

// Skipped describes a requested pack the release manifest does not carry.
type Skipped struct {
	Kind   schema.PackKind `json:"kind"`
	Reason string          `json:"reason"`
}

// Result reports what one sync run did.
type Result struct {
	Version     string           `json:"version"`
	Tag         string           `json:"tag"`
	ManifestURL string           `json:"manifest_url"`
	CacheRoot   string           `json:"cache_root"`
	Manifest    *schema.Manifest `json:"manifest,omitempty"`
	Packs       []PackResult     `json:"packs"`
	Skipped     []Skipped        `json:"skipped"`
}

// Run downloads the requested packs and installs them into the cache.
func Run(ctx context.Context, opts Options) (*Result, error) {
	opts, err := opts.normalize()
	if err != nil {
		return nil, err
	}
	manifestURL := opts.ManifestURL
	if manifestURL == "" {
		manifestURL = strings.TrimRight(opts.BaseURL, "/") + "/" + opts.Tag + "/" + ManifestAsset
	}

	client := &fetcher{http: opts.Client}
	opts.Progress("fetch " + manifestURL)
	raw, err := client.fetch(ctx, manifestURL, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	remote, err := parseManifest(raw)
	if err != nil {
		return nil, err
	}

	result := &Result{
		Version:     opts.Version,
		Tag:         opts.Tag,
		ManifestURL: manifestURL,
		CacheRoot:   opts.Cache.Root(),
		Manifest:    remote,
		Packs:       []PackResult{},
		Skipped:     []Skipped{},
	}

	local, err := loadLocalManifest(opts.Cache)
	if err != nil {
		return nil, err
	}

	for _, kind := range opts.Packs {
		artifact, ok := selectArtifact(remote, kind, opts.Version)
		if !ok {
			result.Skipped = append(result.Skipped, Skipped{
				Kind:   kind,
				Reason: "release manifest lists no artifact for version " + opts.Version,
			})
			continue
		}
		pack, err := installPack(ctx, client, opts, local, artifact)
		if err != nil {
			return nil, err
		}
		result.Packs = append(result.Packs, pack)
	}
	if len(result.Packs) == 0 {
		return nil, fmt.Errorf("%w: version %s", ErrNoPackInManifest, opts.Version)
	}

	if err := saveLocalManifest(opts.Cache, local, result.Packs, opts.Version); err != nil {
		return nil, err
	}
	return result, nil
}

// normalize validates the options and fills every derivable default.
func (o Options) normalize() (Options, error) {
	o.Version = strings.TrimSpace(o.Version)
	if o.Version == "" {
		return Options{}, ErrVersionRequired
	}
	if !cache.IsValidSegment(o.Version) {
		return Options{}, fmt.Errorf("%w: version %q", cache.ErrUnsafePath, o.Version)
	}
	if strings.TrimSpace(o.BaseURL) == "" {
		o.BaseURL = DefaultBaseURL
	}
	o.BaseURL = strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	o.Tag = strings.TrimSpace(o.Tag)
	if o.Tag == "" {
		o.Tag = "v" + o.Version
	}
	if !cache.IsValidSegment(o.Tag) {
		return Options{}, fmt.Errorf("%w: tag %q", cache.ErrUnsafePath, o.Tag)
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: DefaultTimeout}
	}
	if o.Cache == nil {
		handle, err := cache.Open()
		if err != nil {
			return Options{}, err
		}
		o.Cache = handle
	}
	if err := o.Cache.EnsureLayout(); err != nil {
		return Options{}, err
	}
	if len(o.Packs) == 0 {
		o.Packs = DistributablePacks()
	}
	for _, kind := range o.Packs {
		if kind == schema.PackVanillaSrc {
			return Options{}, fmt.Errorf("%w: %q is local-only", ErrUnsupportedPack, kind)
		}
		if !kind.Valid() {
			return Options{}, fmt.Errorf("%w: %q", ErrUnsupportedPack, kind)
		}
	}
	if o.Progress == nil {
		o.Progress = func(string) {}
	}
	return o, nil
}

// fetcher wraps the HTTP client so every request shares the same guards.
type fetcher struct {
	http *http.Client
}

// fetch downloads target and returns at most limit bytes.
func (f *fetcher) fetch(ctx context.Context, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("sync: build request for %q: %w", target, err)
	}
	req.Header.Set("User-Agent", "mc-spec-sync")
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sync: download %q: %w", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s returned %s", ErrHTTPStatus, target, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("sync: read %q: %w", target, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrTooLarge, target, limit)
	}
	return data, nil
}

// parseManifest decodes and validates a release manifest.
func parseManifest(raw []byte) (*schema.Manifest, error) {
	var manifest schema.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidManifest, err)
	}
	if err := manifest.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidManifest, err)
	}
	return &manifest, nil
}

// selectArtifact picks the artifact of kind that belongs to version. The first
// artifact whose minecraft version matches wins; when the manifest itself
// declares the requested version every artifact of that kind qualifies.
func selectArtifact(manifest *schema.Manifest, kind schema.PackKind, version string) (schema.PackArtifact, bool) {
	if manifest == nil {
		return schema.PackArtifact{}, false
	}
	var fallback schema.PackArtifact
	var hasFallback bool
	for _, artifact := range manifest.Packs {
		if artifact.Kind != kind {
			continue
		}
		if strings.EqualFold(artifact.MinecraftVersion, version) {
			return artifact, true
		}
		if !hasFallback {
			fallback = artifact
			hasFallback = true
		}
	}
	if hasFallback && strings.EqualFold(manifest.MinecraftVersion, version) {
		return fallback, true
	}
	return schema.PackArtifact{}, false
}

// loadLocalManifest reads the cache manifest, returning an empty one when the
// cache has never been synced.
func loadLocalManifest(c *cache.Cache) (*schema.Manifest, error) {
	manifest, err := c.LoadManifest()
	if err == nil {
		return manifest, nil
	}
	if errors.Is(err, cache.ErrManifestNotFound) {
		return schema.NewManifest(""), nil
	}
	return nil, err
}

// installPack downloads and installs one artifact unless the local copy already
// matches the digest recorded in the local manifest.
func installPack(ctx context.Context, client *fetcher, opts Options, local *schema.Manifest, artifact schema.PackArtifact) (PackResult, error) {
	localPath, err := opts.Cache.PackPath(artifact.Kind, artifact.PackVersion)
	if err != nil {
		return PackResult{}, err
	}
	pack := PackResult{
		Kind:             artifact.Kind,
		MinecraftVersion: artifact.MinecraftVersion,
		PackVersion:      artifact.PackVersion,
		Path:             localPath,
	}

	if !opts.Force {
		if known, ok := local.Find(artifact.Kind, artifact.PackVersion); ok && known.SHA256 != "" {
			if err := cache.VerifyFile(localPath, known.SHA256); err == nil {
				pack.Asset = pathpkg.Base(strings.ReplaceAll(strings.TrimSpace(artifact.Path), "\\", "/"))
				pack.SHA256 = known.SHA256
				pack.SizeBytes = known.SizeBytes
				pack.Cached = true
				opts.Progress(fmt.Sprintf("cached %s %s", artifact.Kind, artifact.PackVersion))
				return pack, nil
			}
		}
	}

	asset := pathpkg.Base(strings.ReplaceAll(strings.TrimSpace(artifact.Path), "\\", "/"))
	if asset == "" || asset == "." || asset == "/" {
		return PackResult{}, fmt.Errorf("%w: %q has no asset name", ErrInvalidManifest, artifact.Path)
	}
	pack.Asset = asset
	pack.Compressed = strings.HasSuffix(asset, GzipSuffix)

	target := strings.TrimRight(opts.BaseURL, "/") + "/" + opts.Tag + "/" + asset
	opts.Progress("download " + target)
	body, err := client.fetch(ctx, target, MaxAssetBytes)
	if err != nil {
		return PackResult{}, err
	}
	pack.Downloaded = true
	pack.DownloadedBytes = int64(len(body))

	if !schema.IsValidSHA256Hex(artifact.SHA256) {
		return PackResult{}, fmt.Errorf("%w: %q has no usable sha256", ErrInvalidManifest, asset)
	}
	got := digest(body)
	if !strings.EqualFold(got, artifact.SHA256) {
		return PackResult{}, fmt.Errorf("%w: %s: got %s, want %s", ErrChecksumMismatch, asset, got, artifact.SHA256)
	}

	if pack.Compressed {
		opts.Progress("decompress " + asset)
		plain, err := gunzip(body)
		if err != nil {
			return PackResult{}, err
		}
		body = plain
	}

	if err := cache.WriteFileAtomic(localPath, body, 0o644); err != nil {
		return PackResult{}, err
	}
	installed, err := opts.Cache.ArtifactFor(artifact.Kind, artifact.MinecraftVersion, artifact.PackVersion)
	if err != nil {
		return PackResult{}, err
	}
	pack.SHA256 = installed.SHA256
	pack.SizeBytes = installed.SizeBytes
	opts.Progress(fmt.Sprintf("installed %s %s (%d bytes)", artifact.Kind, artifact.PackVersion, installed.SizeBytes))
	return pack, nil
}

// saveLocalManifest records every installed pack in <cache>/manifest.json.
func saveLocalManifest(c *cache.Cache, local *schema.Manifest, packs []PackResult, version string) error {
	if local == nil {
		local = schema.NewManifest(version)
	}
	if strings.TrimSpace(local.MinecraftVersion) == "" {
		local.MinecraftVersion = version
	}
	for _, pack := range packs {
		artifact, err := c.ArtifactFor(pack.Kind, pack.MinecraftVersion, pack.PackVersion)
		if err != nil {
			return err
		}
		local.Upsert(artifact)
	}
	local.GeneratedAt = time.Now().UTC()
	return c.SaveManifest(local)
}

// gunzip decompresses a gzip stream under the same size budget as a download.
func gunzip(data []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("sync: open gzip stream: %w", err)
	}
	defer func() { _ = reader.Close() }()
	plain, err := io.ReadAll(io.LimitReader(reader, MaxAssetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("sync: decompress pack: %w", err)
	}
	if int64(len(plain)) > MaxAssetBytes {
		return nil, fmt.Errorf("%w: decompressed pack exceeds %d bytes", ErrTooLarge, MaxAssetBytes)
	}
	return plain, nil
}

// digest returns the lowercase hexadecimal SHA-256 of data.
func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
