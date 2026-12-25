package vanilla

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// javaFixture is a decompiled style source file that exercises the brace
// tracking: a block comment, a string literal with braces, a static initializer
// and two methods, one of them nested.
const javaFixture = `package net.minecraft.world.level;

import java.util.List;

/* a block comment with { braces } inside */
public class Level {
   private static final String BRACES = "{ not a brace }";
   private int depth;

   static {
      System.out.println("static init");
   }

   public void tick() {
      if (this.depth > 0) {
         this.depth--;
      }
      for (int i = 0; i < 3; i++) {
         System.out.println("tick " + i);
      }
   }

   public List<String> names(int count, String prefix) throws java.io.IOException {
      return null;
   }
}
`

// lineOf returns the one based line number of the first line that contains the
// given text.
func lineOf(t *testing.T, source, needle string) int {
	t.Helper()
	for i, line := range strings.Split(source, "\n") {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	t.Fatalf("line %q not found", needle)
	return 0
}

// TestSplitJavaExtractsClassAndMethods asserts the splitter reports the class
// chunk and every method, and skips the static initializer.
func TestSplitJavaExtractsClassAndMethods(t *testing.T) {
	chunks := SplitJava("net/minecraft/world/level/Level.java", javaFixture)
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3: %+v", len(chunks), chunkSummaries(chunks))
	}

	class := chunks[0]
	if class.MemberKind != MemberKindClass {
		t.Fatalf("first chunk kind = %q, want %q", class.MemberKind, MemberKindClass)
	}
	if class.ClassName != "net.minecraft.world.level.Level" {
		t.Fatalf("class name = %q", class.ClassName)
	}
	if class.Package != "net.minecraft.world.level" {
		t.Fatalf("package = %q", class.Package)
	}
	if class.Member != "" {
		t.Fatalf("class chunk member = %q, want empty", class.Member)
	}
	if class.Descriptor != MemberKindClass {
		t.Fatalf("class descriptor = %q", class.Descriptor)
	}
	if class.LineStart != lineOf(t, javaFixture, "public class Level {") {
		t.Fatalf("class line start = %d", class.LineStart)
	}
	if class.LineEnd != strings.Count(javaFixture, "\n") {
		t.Fatalf("class line end = %d, want the last line", class.LineEnd)
	}
	if class.BodyLines != class.LineEnd-class.LineStart+1 {
		t.Fatalf("class body lines = %d, want %d", class.BodyLines, class.LineEnd-class.LineStart+1)
	}
	if !strings.Contains(class.Body, "public void tick()") {
		t.Fatal("class body does not cover the methods")
	}
	if class.SourceFile != "net/minecraft/world/level/Level.java" {
		t.Fatalf("source file = %q", class.SourceFile)
	}

	tick := chunks[1]
	if tick.Member != "tick" || tick.MemberKind != MemberKindMethod {
		t.Fatalf("second chunk = %+v", tick)
	}
	if tick.LineStart != lineOf(t, javaFixture, "public void tick() {") {
		t.Fatalf("tick line start = %d", tick.LineStart)
	}
	if tick.LineEnd != lineOf(t, javaFixture, "public List<String> names")-2 {
		t.Fatalf("tick line end = %d", tick.LineEnd)
	}
	if tick.Signature != "public void tick()" {
		t.Fatalf("tick signature = %q", tick.Signature)
	}
	if tick.Descriptor != tick.Signature {
		t.Fatalf("tick descriptor = %q", tick.Descriptor)
	}
	if !strings.Contains(tick.Body, "this.depth--;") || strings.Contains(tick.Body, "return null") {
		t.Fatalf("tick body = %q", tick.Body)
	}

	names := chunks[2]
	if names.Member != "names" {
		t.Fatalf("third chunk = %+v", names)
	}
	if names.Signature != "public List<String> names(int count, String prefix) throws java.io.IOException" {
		t.Fatalf("names signature = %q", names.Signature)
	}
	if names.LineEnd != lineOf(t, javaFixture, "return null;")+1 {
		t.Fatalf("names line end = %d", names.LineEnd)
	}

	for _, chunk := range chunks {
		if chunk.Member == "static" || chunk.Member == "if" || chunk.Member == "for" {
			t.Fatalf("control flow extracted as a method: %+v", chunk)
		}
	}
}

// chunkSummaries renders the chunks for readable failures.
func chunkSummaries(chunks []Chunk) []string {
	out := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		out = append(out, chunk.MemberKind+":"+chunk.Member+"@"+chunk.Signature)
	}
	return out
}

// TestSplitJavaHandlesSeveralTopLevelClasses asserts each top level class gets
// its own chunk and its own methods.
func TestSplitJavaHandlesSeveralTopLevelClasses(t *testing.T) {
	source := strings.Join([]string{
		"package a.b;",
		"",
		"public class First {",
		"   public void one() {",
		"   }",
		"}",
		"",
		"class Second {",
		"   public void two() {",
		"   }",
		"}",
	}, "\n")

	chunks := SplitJava("a/b/Second.java", source)
	if len(chunks) != 4 {
		t.Fatalf("chunks = %d, want 4: %v", len(chunks), chunkSummaries(chunks))
	}
	if chunks[0].ClassName != "a.b.First" || chunks[2].ClassName != "a.b.Second" {
		t.Fatalf("class names = %q, %q", chunks[0].ClassName, chunks[2].ClassName)
	}
	if chunks[1].Member != "one" || chunks[3].Member != "two" {
		t.Fatalf("methods = %q, %q", chunks[1].Member, chunks[3].Member)
	}
}

// TestSplitJavaIgnoresNonSourceInput asserts garbage in yields no chunks.
func TestSplitJavaIgnoresNonSourceInput(t *testing.T) {
	if chunks := SplitJava("x.java", ""); len(chunks) != 0 {
		t.Fatalf("chunks = %+v, want none", chunks)
	}
	if chunks := SplitJava("x.java", "not java at all"); len(chunks) != 0 {
		t.Fatalf("chunks = %+v, want none", chunks)
	}
	if chunks := SplitJava("x.java", "public class Broken {\n   public void half() {\n"); len(chunks) == 0 {
		t.Fatal("an unterminated class produced no chunk")
	}
}

// TestCollectChunksWalksTheSourceTree asserts the collector is deterministic
// and only reads Java files.
func TestCollectChunksWalksTheSourceTree(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create %q: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write %q: %v", rel, err)
		}
	}
	write("net/minecraft/world/level/Level.java", javaFixture)
	write("net/minecraft/server/Main.java", "package net.minecraft.server;\npublic class Main {\n   public static void main(String[] args) {\n   }\n}\n")
	write("net/minecraft/notes.txt", "not java")

	chunks, err := CollectChunks(root)
	if err != nil {
		t.Fatalf("CollectChunks() = %v", err)
	}
	if len(chunks) != 5 {
		t.Fatalf("chunks = %d, want 5: %v", len(chunks), chunkSummaries(chunks))
	}
	if chunks[0].SourceFile != "net/minecraft/server/Main.java" {
		t.Fatalf("first source file = %q, want the sorted first file", chunks[0].SourceFile)
	}
	for _, chunk := range chunks {
		if strings.HasSuffix(chunk.SourceFile, ".txt") {
			t.Fatalf("collected a non Java file: %q", chunk.SourceFile)
		}
	}
}

// TestCollectChunksRejectsMissingRoot asserts a bad root fails loudly.
func TestCollectChunksRejectsMissingRoot(t *testing.T) {
	if _, err := CollectChunks(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("CollectChunks(missing) = nil error")
	}
}
