package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// hashBufferSize is the chunk size used when streaming a file through the
// SHA-256 hasher.
const hashBufferSize = 64 * 1024

// Hasher accumulates a SHA-256 digest over a stream of bytes.
type Hasher struct {
	h hash.Hash
}

// NewHasher returns a ready to use SHA-256 hasher.
func NewHasher() *Hasher { return &Hasher{h: sha256.New()} }

// Write feeds p into the digest.
func (h *Hasher) Write(p []byte) (int, error) { return h.h.Write(p) }

// Sum returns the lowercase hexadecimal digest computed so far. It does not
// reset the hasher.
func (h *Hasher) Sum() string { return hex.EncodeToString(h.h.Sum(nil)) }

// Reset clears the hasher for reuse.
func (h *Hasher) Reset() { h.h.Reset() }

// HashReader streams r through SHA-256 and returns the lowercase hex digest.
func HashReader(r io.Reader) (string, error) {
	h := NewHasher()
	if _, err := io.CopyBuffer(h, r, make([]byte, hashBufferSize)); err != nil {
		return "", fmt.Errorf("cache: hash stream: %w", err)
	}
	return h.Sum(), nil
}

// HashFile streams the file at path through SHA-256 and returns the lowercase
// hex digest. The file is never fully loaded into memory.
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("cache: open %q: %w", path, err)
	}
	defer f.Close()
	digest, err := HashReader(f)
	if err != nil {
		return "", err
	}
	return digest, nil
}

// VerifyFile checks that the file at path hashes to want. The comparison is
// case-insensitive so uppercase digests are accepted.
func VerifyFile(path, want string) error {
	if !schema.IsValidSHA256Hex(want) {
		return fmt.Errorf("%w: %q is not a sha256 digest", schema.ErrInvalidChecksum, want)
	}
	got, err := HashFile(path)
	if err != nil {
		return err
	}
	if !equalFold(got, want) {
		return fmt.Errorf("%w: %s: got %s, want %s", ErrChecksumMismatch, path, got, want)
	}
	return nil
}

// equalFold compares two hex digests ignoring case.
func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'F' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'F' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// WriteFileAtomic writes data to path through a temporary file in the same
// directory and renames it into place, so a crash can never leave a truncated
// manifest or knowledge pack behind.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cache: create %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("cache: create temporary file in %q: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("cache: write %q: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("cache: sync %q: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cache: close %q: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cache: chmod %q: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cache: replace %q: %w", path, err)
	}
	return nil
}

// LoadManifest reads and validates <root>/manifest.json.
func (c *Cache) LoadManifest() (*schema.Manifest, error) {
	path := c.ManifestPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrManifestNotFound, path)
	}
	if err != nil {
		return nil, fmt.Errorf("cache: read %q: %w", path, err)
	}
	var m schema.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("cache: parse %q: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("cache: invalid manifest %q: %w", path, err)
	}
	return &m, nil
}

// SaveManifest validates and atomically writes <root>/manifest.json.
func (c *Cache) SaveManifest(m *schema.Manifest) error {
	if m == nil {
		return errors.New("cache: nil manifest")
	}
	m.Normalize()
	if err := m.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("cache: encode manifest: %w", err)
	}
	data = append(data, '\n')
	if err := WriteFileAtomic(c.ManifestPath(), data, 0o644); err != nil {
		return err
	}
	return nil
}

// VerifyPack checks that the artifact file exists inside the cache root and
// matches its recorded SHA-256 digest and size.
func (c *Cache) VerifyPack(a schema.PackArtifact) error {
	path, err := c.Resolve(a.Path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cache: stat %q: %w", path, err)
	}
	if a.SizeBytes > 0 && info.Size() != a.SizeBytes {
		return fmt.Errorf("%w: %s: size %d, want %d", ErrChecksumMismatch, path, info.Size(), a.SizeBytes)
	}
	return VerifyFile(path, a.SHA256)
}

// ArtifactFor builds a manifest artifact for a pack file that already exists
// under the cache root, filling in its checksum and size.
func (c *Cache) ArtifactFor(kind schema.PackKind, minecraftVersion, packVersion string) (schema.PackArtifact, error) {
	path, err := c.PackPath(kind, packVersion)
	if err != nil {
		return schema.PackArtifact{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return schema.PackArtifact{}, fmt.Errorf("cache: stat %q: %w", path, err)
	}
	digest, err := HashFile(path)
	if err != nil {
		return schema.PackArtifact{}, err
	}
	rel, err := filepath.Rel(c.root, path)
	if err != nil {
		return schema.PackArtifact{}, fmt.Errorf("cache: relative path for %q: %w", path, err)
	}
	artifact := schema.PackArtifact{
		Kind:             kind,
		MinecraftVersion: minecraftVersion,
		PackVersion:      packVersion,
		Path:             filepath.ToSlash(rel),
		SHA256:           digest,
		SizeBytes:        info.Size(),
		License:          kind.DefaultLicense(),
		Source:           kind.DefaultSource(),
		AuthorityTier:    kind.AuthorityTier(),
		LocalOnly:        kind.LocalOnly(),
		GeneratedAt:      info.ModTime().UTC(),
	}
	artifact.Normalize()
	if err := artifact.Validate(); err != nil {
		return schema.PackArtifact{}, err
	}
	return artifact, nil
}
