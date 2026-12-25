package schema

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Validation errors returned by the metadata types.
var (
	ErrInvalidPackKind      = errors.New("schema: invalid pack kind")
	ErrInvalidAuthorityTier = errors.New("schema: invalid authority tier")
	ErrMissingField         = errors.New("schema: missing required field")
	ErrInvalidMaxReadLines  = errors.New("schema: invalid max read lines")
	ErrInvalidChecksum      = errors.New("schema: invalid sha256 checksum")
)

// PackMetadata is the single row stored in the pack_meta table. It pins the
// identity, provenance, license and authority tier of a knowledge pack so that
// every query can attach the tier without extra joins.
type PackMetadata struct {
	PackKind         PackKind      `json:"pack_kind"`
	MinecraftVersion string        `json:"minecraft_version"`
	PackVersion      string        `json:"pack_version"`
	Source           string        `json:"source"`
	SourceURL        string        `json:"source_url,omitempty"`
	License          string        `json:"license"`
	LicenseURL       string        `json:"license_url,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier"`
	GeneratedAt      time.Time     `json:"generated_at"`
	Generator        string        `json:"generator,omitempty"`
	LocalOnly        bool          `json:"local_only"`
	MaxReadLines     int           `json:"max_read_lines"`
	Checksum         string        `json:"checksum,omitempty"`
}

// NewPackMetadata returns metadata for kind with every derivable default filled
// in: authority tier, license, source, local-only flag and the read budget.
func NewPackMetadata(kind PackKind, minecraftVersion, packVersion string) PackMetadata {
	m := PackMetadata{
		PackKind:         kind,
		MinecraftVersion: minecraftVersion,
		PackVersion:      packVersion,
	}
	m.Normalize()
	return m
}

// Normalize fills every derivable default from the pack kind. It never
// overrides a value the caller set explicitly.
func (m *PackMetadata) Normalize() {
	if m.AuthorityTier == "" {
		m.AuthorityTier = m.PackKind.AuthorityTier()
	}
	if m.License == "" {
		m.License = m.PackKind.DefaultLicense()
	}
	if m.Source == "" {
		m.Source = m.PackKind.DefaultSource()
	}
	if m.SourceURL == "" {
		m.SourceURL = m.PackKind.DefaultSourceURL()
	}
	if m.PackKind.LocalOnly() {
		m.LocalOnly = true
	}
	if m.MaxReadLines <= 0 {
		m.MaxReadLines = DefaultMaxReadLines
	}
	if m.GeneratedAt.IsZero() {
		m.GeneratedAt = time.Now().UTC()
	}
	m.GeneratedAt = m.GeneratedAt.UTC()
}

// Validate reports the first problem found in the metadata.
func (m PackMetadata) Validate() error {
	if !m.PackKind.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidPackKind, m.PackKind)
	}
	if !m.AuthorityTier.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidAuthorityTier, m.AuthorityTier)
	}
	if strings.TrimSpace(m.MinecraftVersion) == "" {
		return fmt.Errorf("%w: minecraft_version", ErrMissingField)
	}
	if strings.TrimSpace(m.PackVersion) == "" {
		return fmt.Errorf("%w: pack_version", ErrMissingField)
	}
	if strings.TrimSpace(m.Source) == "" {
		return fmt.Errorf("%w: source", ErrMissingField)
	}
	if m.MaxReadLines <= 0 {
		return fmt.Errorf("%w: %d", ErrInvalidMaxReadLines, m.MaxReadLines)
	}
	if m.Checksum != "" && !IsValidSHA256Hex(m.Checksum) {
		return fmt.Errorf("%w: %q", ErrInvalidChecksum, m.Checksum)
	}
	return nil
}

// Authority returns the authority metadata every record of this pack carries.
func (m PackMetadata) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             m.AuthorityTier,
		Source:           m.Source,
		PackKind:         m.PackKind,
		License:          m.License,
		SourceURL:        m.SourceURL,
		MinecraftVersion: m.MinecraftVersion,
		LocalOnly:        m.LocalOnly,
	}
}

// PackArtifact describes one built pack file inside the local cache.
type PackArtifact struct {
	Kind             PackKind      `json:"kind"`
	MinecraftVersion string        `json:"minecraft_version"`
	PackVersion      string        `json:"pack_version"`
	Path             string        `json:"path"`
	SHA256           string        `json:"sha256"`
	SizeBytes        int64         `json:"size_bytes"`
	License          string        `json:"license"`
	Source           string        `json:"source"`
	AuthorityTier    AuthorityTier `json:"authority_tier"`
	LocalOnly        bool          `json:"local_only"`
	GeneratedAt      time.Time     `json:"generated_at,omitempty"`
}

// Normalize fills the derivable defaults of the artifact.
func (a *PackArtifact) Normalize() {
	if a.AuthorityTier == "" {
		a.AuthorityTier = a.Kind.AuthorityTier()
	}
	if a.License == "" {
		a.License = a.Kind.DefaultLicense()
	}
	if a.Source == "" {
		a.Source = a.Kind.DefaultSource()
	}
	if a.Kind.LocalOnly() {
		a.LocalOnly = true
	}
	if a.MinecraftVersion == "" {
		a.MinecraftVersion = a.PackVersion
	}
	a.GeneratedAt = a.GeneratedAt.UTC()
}

// Validate reports the first problem found in the artifact.
func (a PackArtifact) Validate() error {
	if !a.Kind.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidPackKind, a.Kind)
	}
	if !a.AuthorityTier.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidAuthorityTier, a.AuthorityTier)
	}
	if strings.TrimSpace(a.MinecraftVersion) == "" {
		return fmt.Errorf("%w: minecraft_version", ErrMissingField)
	}
	if strings.TrimSpace(a.PackVersion) == "" {
		return fmt.Errorf("%w: pack_version", ErrMissingField)
	}
	if strings.TrimSpace(a.Path) == "" {
		return fmt.Errorf("%w: path", ErrMissingField)
	}
	if !IsValidSHA256Hex(a.SHA256) {
		return fmt.Errorf("%w: %q", ErrInvalidChecksum, a.SHA256)
	}
	if a.SizeBytes < 0 {
		return fmt.Errorf("%w: size_bytes %d", ErrMissingField, a.SizeBytes)
	}
	return nil
}

// Manifest is the content of manifest.json in the local cache. It records every
// pack artifact the user has synced, with checksums for verification.
type Manifest struct {
	SchemaVersion    int            `json:"schema_version"`
	MinecraftVersion string         `json:"minecraft_version"`
	GeneratedAt      time.Time      `json:"generated_at"`
	Generator        string         `json:"generator,omitempty"`
	Packs            []PackArtifact `json:"packs"`
}

// NewManifest returns an empty manifest for a Minecraft version.
func NewManifest(minecraftVersion string) *Manifest {
	return &Manifest{
		SchemaVersion:    SchemaVersion,
		MinecraftVersion: minecraftVersion,
		GeneratedAt:      time.Now().UTC(),
		Packs:            []PackArtifact{},
	}
}

// Find returns the artifact for kind and pack version, if present.
func (m *Manifest) Find(kind PackKind, packVersion string) (PackArtifact, bool) {
	if m == nil {
		return PackArtifact{}, false
	}
	for _, a := range m.Packs {
		if a.Kind == kind && a.PackVersion == packVersion {
			return a, true
		}
	}
	return PackArtifact{}, false
}

// FindKind returns the first artifact of the given kind.
func (m *Manifest) FindKind(kind PackKind) (PackArtifact, bool) {
	if m == nil {
		return PackArtifact{}, false
	}
	for _, a := range m.Packs {
		if a.Kind == kind {
			return a, true
		}
	}
	return PackArtifact{}, false
}

// Upsert replaces an artifact with the same kind and pack version, or appends
// it when it is new.
func (m *Manifest) Upsert(a PackArtifact) {
	for i := range m.Packs {
		if m.Packs[i].Kind == a.Kind && m.Packs[i].PackVersion == a.PackVersion {
			m.Packs[i] = a
			return
		}
	}
	m.Packs = append(m.Packs, a)
}

// Validate reports the first problem found in the manifest.
func (m Manifest) Validate() error {
	if m.SchemaVersion <= 0 {
		return fmt.Errorf("%w: schema_version", ErrMissingField)
	}
	seen := make(map[string]struct{}, len(m.Packs))
	for _, a := range m.Packs {
		if err := a.Validate(); err != nil {
			return err
		}
		key := string(a.Kind) + "@" + a.PackVersion
		if _, dup := seen[key]; dup {
			return fmt.Errorf("schema: duplicate pack artifact %s", key)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// Normalize fills every derivable default of the manifest and its artifacts.
func (m *Manifest) Normalize() {
	if m.SchemaVersion <= 0 {
		m.SchemaVersion = SchemaVersion
	}
	if m.GeneratedAt.IsZero() {
		m.GeneratedAt = time.Now().UTC()
	}
	m.GeneratedAt = m.GeneratedAt.UTC()
	for i := range m.Packs {
		m.Packs[i].Normalize()
	}
}

// IsValidSHA256Hex reports whether s is a lowercase or uppercase 64 character
// hexadecimal SHA-256 digest.
func IsValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		case c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}
