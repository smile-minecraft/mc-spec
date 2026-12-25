package docs

import (
	"strings"
	"testing"
)

// rustdocSample is a trimmed rustdoc JSON document for a PumpkinMC style crate.
const rustdocSample = `{
  "format_version": 28,
  "root": "0",
  "index": {
    "0": {"id": "0", "crate_id": 0, "name": "pumpkin", "visibility": "public",
      "docs": "The Pumpkin server crate.", "deprecation": null,
      "inner": {"module": {"is_crate": true, "items": ["1", "10", "20"], "is_stripped": false}}},
    "1": {"id": "1", "crate_id": 0, "name": "world", "visibility": "public",
      "docs": "World management.", "deprecation": null,
      "inner": {"module": {"is_crate": false, "items": ["11", "12", "13"], "is_stripped": false}}},
    "10": {"id": "10", "crate_id": 0, "name": "Server", "visibility": "public",
      "docs": "The running server.", "deprecation": null,
      "inner": {"struct": {"kind": "plain", "generics": {"params": []}, "fields": [], "impls": ["20"]}}},
    "11": {"id": "11", "crate_id": 0, "name": "World", "visibility": "public",
      "docs": "A loaded world.\n\nWorlds are loaded lazily.", "deprecation": null,
      "inner": {"struct": {"kind": "plain", "generics": {"params": [{"name": "T", "kind": {"type": {}}}]}, "fields": [], "impls": []}}},
    "12": {"id": "12", "crate_id": 0, "name": "get_block", "visibility": "public",
      "docs": "Returns the block at the given position.",
      "deprecation": {"since": "0.2.0", "note": "Use World::block instead."},
      "inner": {"function": {
        "sig": {"inputs": [["pos", {"primitive": "i64"}]],
          "output": {"resolved_path": {"path": "Block", "id": "30", "args": {"angle_bracketed": {"args": []}}}},
          "is_cdecl": false},
        "generics": {"params": []},
        "header": {"is_const": false, "is_unsafe": false, "is_async": false, "abi": "Rust"},
        "has_body": true}}},
    "13": {"id": "13", "crate_id": 0, "name": "WorldKind", "visibility": "public",
      "docs": "The kind of world.", "deprecation": null,
      "inner": {"enum": {"generics": {"params": []}, "variants": [], "impls": []}}},
    "20": {"id": "20", "crate_id": 0, "name": null, "visibility": "default", "docs": null,
      "deprecation": null,
      "inner": {"impl": {"is_unsafe": false, "generics": {"params": []},
        "provided_trait_methods": [], "trait": null,
        "for": {"resolved_path": {"path": "Server", "id": "10", "args": {"angle_bracketed": {"args": []}}}},
        "items": ["21"], "is_negative": false, "is_synthetic": false, "blanket_impl": null}}},
    "21": {"id": "21", "crate_id": 0, "name": "stop", "visibility": "public",
      "docs": "Stops the server.", "deprecation": null,
      "inner": {"function": {
        "sig": {"inputs": [], "output": null, "is_cdecl": false},
        "generics": {"params": []},
        "header": {"is_const": false, "is_unsafe": false, "is_async": false, "abi": "Rust"},
        "has_body": true}}}
  },
  "paths": {
    "11": {"crate_id": 0, "path": ["pumpkin", "world", "World"], "kind": "struct"},
    "12": {"crate_id": 0, "path": ["pumpkin", "world", "get_block"], "kind": "function"}
  }
}`

func TestParseRustdoc(t *testing.T) {
	symbols, err := ParseRustdoc(Source{
		Path:        "pumpkin.json",
		Module:      ModulePumpkin,
		CoreVersion: "0.2.0",
		Content:     []byte(rustdocSample),
	})
	if err != nil {
		t.Fatalf("ParseRustdoc: %v", err)
	}
	if len(symbols) != 7 {
		t.Fatalf("got %d symbols, want 7: %+v", len(symbols), symbols)
	}

	crate := findSymbol(t, symbols, "pumpkin", "pumpkin")
	if crate.Kind != "module" || crate.Package != "pumpkin" {
		t.Errorf("crate module = %+v", crate)
	}
	if crate.Signature != "pub mod pumpkin" {
		t.Errorf("crate signature = %q", crate.Signature)
	}

	module := findSymbol(t, symbols, "world", "world")
	if module.Package != "pumpkin::world" {
		t.Errorf("module package = %q, want pumpkin::world", module.Package)
	}

	world := findSymbol(t, symbols, "pumpkin::world", "World")
	if world.Kind != "struct" {
		t.Errorf("World kind = %q, want struct", world.Kind)
	}
	if world.Signature != "pub struct World<T>" {
		t.Errorf("World signature = %q", world.Signature)
	}
	if world.Summary != "A loaded world." {
		t.Errorf("World summary = %q", world.Summary)
	}
	if !strings.Contains(world.Body, "Worlds are loaded lazily.") {
		t.Errorf("World body lost the second paragraph: %q", world.Body)
	}

	block := findSymbol(t, symbols, "pumpkin::world", "get_block")
	if block.Kind != "function" {
		t.Errorf("get_block kind = %q, want function", block.Kind)
	}
	if block.Signature != "pub fn get_block(pos: i64) -> Block" {
		t.Errorf("get_block signature = %q", block.Signature)
	}
	if block.ReturnType != "Block" {
		t.Errorf("get_block return type = %q, want Block", block.ReturnType)
	}
	if len(block.Parameters) != 1 || block.Parameters[0].Name != "pos" || block.Parameters[0].Type != "i64" {
		t.Errorf("get_block parameters = %+v", block.Parameters)
	}
	if !block.Deprecated {
		t.Error("get_block must be flagged as deprecated")
	}
	if block.DeprecatedSince != "0.2.0" {
		t.Errorf("get_block deprecated since = %q, want 0.2.0", block.DeprecatedSince)
	}
	if block.Replacement != "World::block" {
		t.Errorf("get_block replacement = %q, want World::block", block.Replacement)
	}
	if !strings.Contains(block.Body, "Deprecated since 0.2.0.") {
		t.Errorf("get_block body lost the deprecation notice: %q", block.Body)
	}

	kind := findSymbol(t, symbols, "pumpkin::world", "WorldKind")
	if kind.Kind != "enum" {
		t.Errorf("WorldKind kind = %q, want enum", kind.Kind)
	}
	if kind.Signature != "pub enum WorldKind" {
		t.Errorf("WorldKind signature = %q", kind.Signature)
	}

	server := findSymbol(t, symbols, "pumpkin", "Server")
	if server.Signature != "pub struct Server" {
		t.Errorf("Server signature = %q", server.Signature)
	}

	stop := findSymbol(t, symbols, "Server", "stop")
	if stop.Signature != "pub fn stop()" {
		t.Errorf("stop signature = %q", stop.Signature)
	}
	if stop.Package != "pumpkin" {
		t.Errorf("stop package = %q, want pumpkin", stop.Package)
	}
	if stop.Deprecated {
		t.Error("stop must not be flagged as deprecated")
	}
}

func TestParseRustdocRejectsInvalidJSON(t *testing.T) {
	if _, err := ParseRustdoc(Source{Path: "broken.json", Module: ModulePumpkin, Content: []byte("{")}); err == nil {
		t.Fatal("expected an error for malformed rustdoc JSON")
	}
	if _, err := ParseRustdoc(Source{Path: "empty.json", Module: ModulePumpkin, Content: []byte("{}")}); err == nil {
		t.Fatal("expected an error for rustdoc JSON without an index")
	}
}

func TestParseDispatchesByFormat(t *testing.T) {
	symbols, err := Parse(Source{Path: "crate.json", Module: ModulePumpkin, Content: []byte(rustdocSample)})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(symbols) != 7 {
		t.Fatalf("got %d symbols, want 7", len(symbols))
	}
	if _, err := Parse(Source{Path: "notes.txt", Module: ModulePaper, Content: []byte("x")}); err == nil {
		t.Fatal("expected an error for an unsupported format")
	}
}
