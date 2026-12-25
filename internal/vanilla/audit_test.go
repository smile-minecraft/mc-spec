package vanilla

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// cleanRepo builds a temporary repository with a README and a normal core pack.
func cleanRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("create .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# mc-spec"), 0o644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	writeCorePack(t, filepath.Join(root, "packs", "core-1.21.4.db"))
	return root
}

// writeCorePack writes a distributable core pack that carries no vanilla rows.
func writeCorePack(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create pack directory: %v", err)
	}
	d, err := db.OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite(%q) = %v", path, err)
	}
	defer func() { _ = d.Close() }()
	meta := schema.NewPackMetadata(schema.PackCore, "1.21.4", "1.21.4")
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata() = %v", err)
	}
	if err := d.UpsertPackets(context.Background(), []schema.Packet{
		{PacketID: 0x50, Name: "SetHealth", Direction: "s2c", State: "play"},
	}); err != nil {
		t.Fatalf("UpsertPackets() = %v", err)
	}
}

// writeVanillaPack writes a local-src pack that carries decompiled rows.
func writeVanillaPack(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create pack directory: %v", err)
	}
	d, err := db.OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite(%q) = %v", path, err)
	}
	defer func() { _ = d.Close() }()
	meta := schema.NewPackMetadata(schema.PackVanillaSrc, "1.21.4", "1.21.4")
	meta.LocalOnly = true
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata() = %v", err)
	}
	if err := d.UpsertVanillaSources(context.Background(), []schema.VanillaSource{
		{
			ClassName: "net.minecraft.world.level.Level", Member: "tick", MemberKind: MemberKindMethod,
			Signature: "public void tick()", Descriptor: "public void tick()",
			Body: "public void tick() {\n}", BodyLines: 2,
			MinecraftVersion: "1.21.4", LocalOnly: true,
		},
	}); err != nil {
		t.Fatalf("UpsertVanillaSources() = %v", err)
	}
}

// TestAuditNoLeakAcceptsCleanRepository asserts a repository with a normal pack
// and no local-src tree passes the audit.
func TestAuditNoLeakAcceptsCleanRepository(t *testing.T) {
	root := cleanRepo(t)

	findings, err := Audit(root)
	if err != nil {
		t.Fatalf("Audit() = %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("Audit() = %+v, want no findings", findings)
	}
	if err := AuditNoLeak(root); err != nil {
		t.Fatalf("AuditNoLeak() = %v, want nil", err)
	}
}

// TestAuditNoLeakRejectsLocalSrcDirectory asserts a local-src tree in the
// repository is reported.
func TestAuditNoLeakRejectsLocalSrcDirectory(t *testing.T) {
	root := cleanRepo(t)
	localSrc := filepath.Join(root, "local-src", "1.21.4")
	if err := os.MkdirAll(localSrc, 0o755); err != nil {
		t.Fatalf("create local-src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localSrc, "Level.java"), []byte("class Level {}"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	err := AuditNoLeak(root)
	if !errors.Is(err, ErrLeakDetected) {
		t.Fatalf("AuditNoLeak() = %v, want ErrLeakDetected", err)
	}
	if !strings.Contains(err.Error(), "local-src-dir") {
		t.Fatalf("AuditNoLeak() = %v, want the local-src finding", err)
	}
}

// TestAuditNoLeakRejectsVanillaSrcPack asserts a pack carrying vanilla rows is
// reported wherever it lives.
func TestAuditNoLeakRejectsVanillaSrcPack(t *testing.T) {
	root := cleanRepo(t)
	writeVanillaPack(t, filepath.Join(root, "packs", "vanilla-1.21.4.db"))

	findings, err := Audit(root)
	if err != nil {
		t.Fatalf("Audit() = %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("Audit() = %+v, want one finding", findings)
	}
	if findings[0].Kind != FindingVanillaDB {
		t.Fatalf("finding kind = %q, want %q", findings[0].Kind, FindingVanillaDB)
	}
	if !strings.HasSuffix(findings[0].Path, "vanilla-1.21.4.db") {
		t.Fatalf("finding path = %q", findings[0].Path)
	}
	if err := AuditNoLeak(root); !errors.Is(err, ErrLeakDetected) {
		t.Fatalf("AuditNoLeak() = %v, want ErrLeakDetected", err)
	}
}

// TestAuditNoLeakRejectsDecompiledJava asserts decompiler output committed into
// the repository is reported.
func TestAuditNoLeakRejectsDecompiledJava(t *testing.T) {
	root := cleanRepo(t)
	source := filepath.Join(root, "src", "main", "java", "net", "minecraft", "Level.java")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatalf("create source directory: %v", err)
	}
	body := "/* Decompiled with Vineflower 1.10.1 */\npackage net.minecraft;\nclass Level {}\n"
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	findings, err := Audit(root)
	if err != nil {
		t.Fatalf("Audit() = %v", err)
	}
	if len(findings) != 1 || findings[0].Kind != FindingDecompiledJava {
		t.Fatalf("Audit() = %+v, want one decompiled-java finding", findings)
	}
}

// TestAuditIgnoresPlainJavaAndGarbageFiles asserts ordinary Java sources and
// non SQLite files are not reported.
func TestAuditIgnoresPlainJavaAndGarbageFiles(t *testing.T) {
	root := cleanRepo(t)
	if err := os.WriteFile(filepath.Join(root, "Main.java"), []byte("class Main { public static void main(String[] a) {} }"), 0o644); err != nil {
		t.Fatalf("write java: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.db"), []byte("not a database"), 0o644); err != nil {
		t.Fatalf("write notes: %v", err)
	}

	findings, err := Audit(root)
	if err != nil {
		t.Fatalf("Audit() = %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("Audit() = %+v, want no findings", findings)
	}
}

// TestAuditSkipsGitDirectory asserts a local-src tree inside .git is ignored,
// because .git is not part of the working tree.
func TestAuditSkipsGitDirectory(t *testing.T) {
	root := cleanRepo(t)
	if err := os.MkdirAll(filepath.Join(root, ".git", "local-src"), 0o755); err != nil {
		t.Fatalf("create .git/local-src: %v", err)
	}
	if err := AuditNoLeak(root); err != nil {
		t.Fatalf("AuditNoLeak() = %v, want nil", err)
	}
}

// TestAuditRejectsMissingRepository asserts the audit fails loudly when the
// repository cannot be inspected.
func TestAuditRejectsMissingRepository(t *testing.T) {
	if _, err := Audit(""); err == nil {
		t.Fatal("Audit(\"\") = nil error")
	}
	if _, err := Audit(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("Audit(missing) = nil error")
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if _, err := Audit(file); err == nil {
		t.Fatal("Audit(file) = nil error")
	}
}
