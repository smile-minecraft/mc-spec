package vanilla

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// ErrLeakDetected is returned by AuditNoLeak when local-only decompiled
// artifacts were found inside a repository.
var ErrLeakDetected = errors.New("vanilla: local-only decompiled artifacts found in repository")

// Finding kinds reported by Audit.
const (
	// FindingLocalSrcDir is a directory named local-src or vanilla-src.
	FindingLocalSrcDir = "local-src-dir"
	// FindingVanillaDB is a SQLite pack that carries vanilla_src rows.
	FindingVanillaDB = "vanilla-src-db"
	// FindingDecompiledJava is a Java file that carries decompiler output.
	FindingDecompiledJava = "decompiled-java"
)

// Finding describes one local-only artifact found inside a repository.
type Finding struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// leakedDirNames are the directory names that must never appear in a
// repository, because everything below them is local-only.
var leakedDirNames = map[string]bool{
	schema.PackVanillaSrc.String(): true,
	"local-src":                    true,
}

// decompilerMarkers are the header strings a decompiler leaves in its output.
// A Java file carrying one of them is decompiled vanilla source.
var decompilerMarkers = []string{
	"Decompiled with",
	"Vineflower",
	"Fernflower",
	"Source code recreated from a .class file",
	"Decompilation failed",
}

// sqliteMagic is the 16 byte header every SQLite database starts with.
var sqliteMagic = []byte("SQLite format 3\x00")

// Audit scans repoRoot for local-only decompiled artifacts: a local-src or
// vanilla-src directory, a SQLite pack that carries decompiled rows or a Java
// file produced by a decompiler. The .git directory is skipped because it is
// not part of the working tree.
func Audit(repoRoot string) ([]Finding, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return nil, fmt.Errorf("%w: empty repository root", ErrLeakDetected)
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("vanilla: resolve %q: %w", repoRoot, err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("vanilla: inspect %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("vanilla: %q is not a directory", root)
	}

	findings := make([]Finding, 0, 4)
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if name == ".git" {
				return filepath.SkipDir
			}
			if leakedDirNames[name] {
				rel, relErr := filepath.Rel(root, path)
				if relErr != nil {
					rel = path
				}
				findings = append(findings, Finding{
					Path:   rel,
					Kind:   FindingLocalSrcDir,
					Detail: "local-only decompiled directory inside the repository",
				})
				return filepath.SkipDir
			}
			return nil
		}

		switch strings.ToLower(filepath.Ext(name)) {
		case ".db", ".sqlite", ".sqlite3":
			leaked, detail := isVanillaPack(path)
			if leaked {
				findings = append(findings, Finding{
					Path:   relativePath(root, path),
					Kind:   FindingVanillaDB,
					Detail: detail,
				})
			}
		case ".java":
			if detail, ok := hasDecompilerMarker(path); ok {
				findings = append(findings, Finding{
					Path:   relativePath(root, path),
					Kind:   FindingDecompiledJava,
					Detail: detail,
				})
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("vanilla: audit %q: %w", root, walkErr)
	}

	sort.Slice(findings, func(i, j int) bool { return findings[i].Path < findings[j].Path })
	return findings, nil
}

// AuditNoLeak returns ErrLeakDetected when Audit finds any local-only artifact
// below repoRoot. It is the check CI and the packaging step run.
func AuditNoLeak(repoRoot string) error {
	findings, err := Audit(repoRoot)
	if err != nil {
		return err
	}
	if len(findings) == 0 {
		return nil
	}
	parts := make([]string, 0, len(findings))
	for _, finding := range findings {
		parts = append(parts, fmt.Sprintf("%s (%s: %s)", finding.Path, finding.Kind, finding.Detail))
	}
	return fmt.Errorf("%w: %s", ErrLeakDetected, strings.Join(parts, ", "))
}

// relativePath renders a path relative to the repository root.
func relativePath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

// isVanillaPack reports whether path is a SQLite knowledge pack that carries
// decompiled vanilla source. A database that cannot be opened as a pack is not
// a leak, so it is reported as clean.
func isVanillaPack(path string) (bool, string) {
	header, err := readHeader(path, len(sqliteMagic))
	if err != nil || !bytes.Equal(header, sqliteMagic) {
		return false, ""
	}
	d, err := db.OpenReadOnly(path)
	if err != nil {
		return false, ""
	}
	defer func() { _ = d.Close() }()

	meta, err := d.PackMetadata(context.Background())
	if err == nil && meta.PackKind == schema.PackVanillaSrc {
		return true, "pack kind is " + schema.PackVanillaSrc.String()
	}
	var rows int
	if err := d.SQL().QueryRowContext(context.Background(),
		"SELECT COUNT(*) FROM "+schema.TableVanillaSource).Scan(&rows); err != nil {
		return false, ""
	}
	if rows > 0 {
		return true, fmt.Sprintf("vanilla_src table holds %d row(s)", rows)
	}
	return false, ""
}

// readHeader returns the first n bytes of a file.
func readHeader(path string, n int) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	buf := make([]byte, n)
	read, err := file.Read(buf)
	if err != nil && read == 0 {
		return nil, err
	}
	return buf[:read], nil
}

// hasDecompilerMarker reports whether a Java file carries a decompiler banner.
func hasDecompilerMarker(path string) (string, bool) {
	header, err := readHeader(path, 4096)
	if err != nil {
		return "", false
	}
	text := string(header)
	for _, marker := range decompilerMarkers {
		if strings.Contains(text, marker) {
			return "contains decompiler banner: " + marker, true
		}
	}
	return "", false
}
