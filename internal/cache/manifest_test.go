package cache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// newTestCache returns a cache rooted in a temporary directory.
func newTestCache(t *testing.T) *Cache {
	t.Helper()
	c, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	if err := c.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout() = %v", err)
	}
	return c
}

func TestSaveAndLoadManifest(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	if _, err := c.LoadManifest(); !errors.Is(err, ErrManifestNotFound) {
		t.Fatalf("LoadManifest() on an empty cache = %v, want ErrManifestNotFound", err)
	}

	manifest := schema.NewManifest("1.21.4")
	manifest.Generator = "mc-spec-test"
	artifact := schema.PackArtifact{
		Kind:             schema.PackCore,
		MinecraftVersion: "1.21.4",
		PackVersion:      "1.21.4",
		Path:             "packs/core/1.21.4.db",
		SHA256:           strings.Repeat("a", 64),
		SizeBytes:        4096,
	}
	manifest.Upsert(artifact)

	if err := c.SaveManifest(manifest); err != nil {
		t.Fatalf("SaveManifest() = %v", err)
	}
	loaded, err := c.LoadManifest()
	if err != nil {
		t.Fatalf("LoadManifest() = %v", err)
	}
	if len(loaded.Packs) != 1 {
		t.Fatalf("len(Packs) = %d, want 1", len(loaded.Packs))
	}
	got := loaded.Packs[0]
	if got.Kind != schema.PackCore || got.SHA256 != artifact.SHA256 || got.SizeBytes != 4096 {
		t.Errorf("artifact = %+v", got)
	}
	if got.AuthorityTier != schema.TierPrimary {
		t.Errorf("authority tier = %q, want primary", got.AuthorityTier)
	}
	if loaded.SchemaVersion != schema.SchemaVersion {
		t.Errorf("schema version = %d, want %d", loaded.SchemaVersion, schema.SchemaVersion)
	}
	if loaded.MinecraftVersion != "1.21.4" {
		t.Errorf("version = %q, want 1.21.4", loaded.MinecraftVersion)
	}
}

func TestSaveManifestRejectsInvalid(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	manifest := schema.NewManifest("1.21.4")
	manifest.Upsert(schema.PackArtifact{
		Kind:        schema.PackCore,
		PackVersion: "1.21.4",
		Path:        "packs/core/1.21.4.db",
		SHA256:      "not-a-digest",
	})
	if err := c.SaveManifest(manifest); err == nil {
		t.Fatal("SaveManifest() must reject an invalid artifact")
	}
	if err := c.SaveManifest(nil); err == nil {
		t.Fatal("SaveManifest(nil) must fail")
	}
	if _, err := os.Stat(c.ManifestPath()); !errors.Is(err, os.ErrNotExist) {
		t.Error("an invalid manifest must not be written")
	}
}

func TestLoadManifestRejectsCorruptFile(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	if err := os.WriteFile(c.ManifestPath(), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if _, err := c.LoadManifest(); err == nil {
		t.Fatal("LoadManifest() must reject malformed JSON")
	}
}

func TestHashFileAndVerify(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "pack.db")
	content := []byte("mc-spec knowledge pack payload")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	digest, err := HashFile(path)
	if err != nil {
		t.Fatalf("HashFile() = %v", err)
	}
	if !schema.IsValidSHA256Hex(digest) {
		t.Fatalf("HashFile() = %q, want a sha256 digest", digest)
	}
	// SHA-256 of the same payload must be stable.
	again, err := HashFile(path)
	if err != nil {
		t.Fatalf("HashFile() = %v", err)
	}
	if again != digest {
		t.Errorf("HashFile() is not stable: %q then %q", digest, again)
	}
	if err := VerifyFile(path, digest); err != nil {
		t.Errorf("VerifyFile() = %v, want nil", err)
	}
	if err := VerifyFile(path, strings.ToUpper(digest)); err != nil {
		t.Errorf("VerifyFile() with an uppercase digest = %v, want nil", err)
	}
	if err := VerifyFile(path, strings.Repeat("0", 64)); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("VerifyFile() with a wrong digest = %v, want ErrChecksumMismatch", err)
	}
	if err := VerifyFile(path, "bogus"); !errors.Is(err, schema.ErrInvalidChecksum) {
		t.Errorf("VerifyFile() with a malformed digest = %v, want ErrInvalidChecksum", err)
	}
	if _, err := HashFile(filepath.Join(dir, "missing.db")); err == nil {
		t.Error("HashFile() on a missing file must fail")
	}
}

func TestHashReaderStreamsLargeInput(t *testing.T) {
	t.Parallel()

	payload := make([]byte, 3*1024*1024+17)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	digest, err := HashReader(strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("HashReader() = %v", err)
	}
	path := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	fileDigest, err := HashFile(path)
	if err != nil {
		t.Fatalf("HashFile() = %v", err)
	}
	if digest != fileDigest {
		t.Errorf("HashReader() = %q, HashFile() = %q, want them to match", digest, fileDigest)
	}

	h := NewHasher()
	if _, err := h.Write([]byte("abc")); err != nil {
		t.Fatalf("Hasher.Write() = %v", err)
	}
	if got := h.Sum(); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Hasher.Sum() = %q, want the SHA-256 of \"abc\"", got)
	}
	h.Reset()
	if _, err := h.Write([]byte("abc")); err != nil {
		t.Fatalf("Hasher.Write() = %v", err)
	}
	if got := h.Sum(); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Hasher.Sum() after Reset() = %q", got)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "manifest.json")
	if err := WriteFileAtomic(path, []byte("first"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "first" {
		t.Errorf("content = %q, want first", got)
	}
	if err := WriteFileAtomic(path, []byte("second"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() replace = %v", err)
	}
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "second" {
		t.Errorf("content = %q, want second", got)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Errorf("temporary file %q was left behind", entry.Name())
		}
	}
}

func TestArtifactForAndVerifyPack(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	path, err := c.PackPath(schema.PackCore, "1.21.4")
	if err != nil {
		t.Fatalf("PackPath() = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("pack bytes"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	artifact, err := c.ArtifactFor(schema.PackCore, "1.21.4", "1.21.4")
	if err != nil {
		t.Fatalf("ArtifactFor() = %v", err)
	}
	if artifact.Path != "packs/core/1.21.4.db" {
		t.Errorf("Path = %q, want packs/core/1.21.4.db", artifact.Path)
	}
	if artifact.SizeBytes != int64(len("pack bytes")) {
		t.Errorf("SizeBytes = %d, want %d", artifact.SizeBytes, len("pack bytes"))
	}
	if !schema.IsValidSHA256Hex(artifact.SHA256) {
		t.Errorf("SHA256 = %q, want a digest", artifact.SHA256)
	}
	if artifact.AuthorityTier != schema.TierPrimary || artifact.License == "" {
		t.Errorf("artifact metadata = %+v", artifact)
	}
	if err := c.VerifyPack(artifact); err != nil {
		t.Errorf("VerifyPack() = %v, want nil", err)
	}

	// Tampering with the pack must be detected.
	if err := os.WriteFile(path, []byte("tampered!!!!"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := c.VerifyPack(artifact); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("VerifyPack() after tampering = %v, want ErrChecksumMismatch", err)
	}

	if _, err := c.ArtifactFor(schema.PackCore, "1.21.4", "9.9.9"); err == nil {
		t.Error("ArtifactFor() for a missing pack must fail")
	}
}

func TestVerifyPackRejectsEscapingPath(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	artifact := schema.PackArtifact{
		Kind:        schema.PackCore,
		PackVersion: "1.21.4",
		Path:        "../../etc/passwd",
		SHA256:      strings.Repeat("a", 64),
	}
	if err := c.VerifyPack(artifact); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("VerifyPack() = %v, want ErrUnsafePath", err)
	}
}

func TestVerifyPackChecksSize(t *testing.T) {
	t.Parallel()

	c := newTestCache(t)
	path, err := c.PackPath(schema.PackCore, "1.21.4")
	if err != nil {
		t.Fatalf("PackPath() = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("1234567"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	digest, err := HashFile(path)
	if err != nil {
		t.Fatalf("HashFile() = %v", err)
	}
	artifact := schema.PackArtifact{
		Kind:        schema.PackCore,
		PackVersion: "1.21.4",
		Path:        "packs/core/1.21.4.db",
		SHA256:      digest,
		SizeBytes:   999,
	}
	if err := c.VerifyPack(artifact); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("VerifyPack() with a wrong size = %v, want ErrChecksumMismatch", err)
	}
}
