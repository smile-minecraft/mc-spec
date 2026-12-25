package vanilla

import (
	"errors"
	"testing"
)

// mappingsFixture is a trimmed ProGuard mapping file in the shape Mojang
// publishes in server_mappings.txt.
const mappingsFixture = `# Mojang official mappings
net.minecraft.world.level.Level -> bsr:
    java.lang.String name -> a
    1:5:void tick() -> b
    void setBlockState(net.minecraft.world.level.block.state.BlockState) -> c
    void setBlockState(net.minecraft.world.level.block.state.BlockState,int) -> d
    10:20:net.minecraft.world.level.Level getLevel():30:35 -> e
net.minecraft.server.Main -> net.minecraft.server.Main:
    1:1:void main(java.lang.String[]) -> main
`

// TestParseMappings asserts the parser resolves both directions and keeps the
// members of every class.
func TestParseMappings(t *testing.T) {
	set, err := ParseMappings([]byte(mappingsFixture))
	if err != nil {
		t.Fatalf("ParseMappings() = %v", err)
	}
	if set.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", set.Len())
	}
	if len(set.Classes()) != 2 {
		t.Fatalf("Classes() = %d, want 2", len(set.Classes()))
	}

	level, ok := set.Class("net.minecraft.world.level.Level")
	if !ok {
		t.Fatal("Class(Level) = false")
	}
	if level.Obfuscated != "bsr" {
		t.Fatalf("obfuscated class name = %q, want bsr", level.Obfuscated)
	}
	if len(level.Fields) != 1 {
		t.Fatalf("fields = %d, want 1", len(level.Fields))
	}
	if len(level.Methods) != 4 {
		t.Fatalf("methods = %d, want 4: %+v", len(level.Methods), level.Methods)
	}

	if got := set.ObfuscatedClassName("net.minecraft.world.level.Level"); got != "bsr" {
		t.Fatalf("ObfuscatedClassName() = %q", got)
	}
	if got := set.OfficialClassName("bsr"); got != "net.minecraft.world.level.Level" {
		t.Fatalf("OfficialClassName() = %q", got)
	}
	if got := set.ObfuscatedMethodName("net.minecraft.world.level.Level", "tick"); got != "b" {
		t.Fatalf("ObfuscatedMethodName(tick) = %q", got)
	}
	if got := set.ObfuscatedMethodName("net.minecraft.world.level.Level", "getLevel"); got != "e" {
		t.Fatalf("ObfuscatedMethodName(getLevel) = %q", got)
	}
	if got := set.ObfuscatedFieldName("net.minecraft.world.level.Level", "name"); got != "a" {
		t.Fatalf("ObfuscatedFieldName(name) = %q", got)
	}
	if got := set.ObfuscatedMethodName("net.minecraft.server.Main", "main"); got != "main" {
		t.Fatalf("ObfuscatedMethodName(main) = %q", got)
	}

	// Unmapped lookups return empty strings instead of guessing.
	if got := set.ObfuscatedClassName("net.minecraft.Unknown"); got != "" {
		t.Fatalf("ObfuscatedClassName(unknown) = %q", got)
	}
	if got := set.ObfuscatedMethodName("net.minecraft.world.level.Level", "nope"); got != "" {
		t.Fatalf("ObfuscatedMethodName(nope) = %q", got)
	}
	if _, ok := set.ClassByObfuscated("zzz"); ok {
		t.Fatal("ClassByObfuscated(zzz) = true")
	}
	if _, ok := set.ClassByObfuscated("bsr"); !ok {
		t.Fatal("ClassByObfuscated(bsr) = false")
	}

	// Overloads keep their own obfuscated names.
	byName := map[string]string{}
	for _, method := range level.Methods {
		byName[method.Official] = method.Obfuscated
	}
	if byName["void setBlockState(net.minecraft.world.level.block.state.BlockState)"] != "c" {
		t.Fatalf("overload c = %q", byName["void setBlockState(net.minecraft.world.level.block.state.BlockState)"])
	}
	if byName["void setBlockState(net.minecraft.world.level.block.state.BlockState,int)"] != "d" {
		t.Fatalf("overload d = %q", byName["void setBlockState(net.minecraft.world.level.block.state.BlockState,int)"])
	}
}

// TestParseMappingsRejectsEmptyInput asserts a file without classes is refused.
func TestParseMappingsRejectsEmptyInput(t *testing.T) {
	if _, err := ParseMappings([]byte("# only a comment\n")); !errors.Is(err, ErrInvalidMappings) {
		t.Fatalf("ParseMappings(comment) = %v, want ErrInvalidMappings", err)
	}
	if _, err := ParseMappings(nil); !errors.Is(err, ErrInvalidMappings) {
		t.Fatalf("ParseMappings(nil) = %v, want ErrInvalidMappings", err)
	}
}

// TestMappingSetNilSafety asserts every lookup tolerates a nil set.
func TestMappingSetNilSafety(t *testing.T) {
	var set *MappingSet
	if set.Len() != 0 {
		t.Fatal("Len() on a nil set is not zero")
	}
	if set.Classes() != nil {
		t.Fatal("Classes() on a nil set is not nil")
	}
	if _, ok := set.Class("x"); ok {
		t.Fatal("Class() on a nil set = true")
	}
	if _, ok := set.ClassByObfuscated("x"); ok {
		t.Fatal("ClassByObfuscated() on a nil set = true")
	}
	if got := set.ObfuscatedMethodName("x", "y"); got != "" {
		t.Fatalf("ObfuscatedMethodName() on a nil set = %q", got)
	}
	if got := set.ObfuscatedFieldName("x", "y"); got != "" {
		t.Fatalf("ObfuscatedFieldName() on a nil set = %q", got)
	}
	if got := set.ObfuscatedClassName("x"); got != "" {
		t.Fatalf("ObfuscatedClassName() on a nil set = %q", got)
	}
	if got := set.OfficialClassName("x"); got != "" {
		t.Fatalf("OfficialClassName() on a nil set = %q", got)
	}
}
