package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// writeSchemaFile writes one packet schema document into dir.
func writeSchemaFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func TestLoadPacketSchemasFixture(t *testing.T) {
	set, err := LoadPacketSchemas(fixturePath(t, "packet-schema.json"))
	if err != nil {
		t.Fatalf("LoadPacketSchemas() = %v", err)
	}
	spec, ok := set.Lookup("play", DirectionServerToClient, "minecraft:give_item")
	if !ok {
		t.Fatal("missing schema for play/s2c/minecraft:give_item")
	}
	if len(spec.Fields) != 4 {
		t.Fatalf("fields = %d, want 4", len(spec.Fields))
	}
	if spec.Fields[3].Name != "item" || len(spec.Fields[3].Fields) != 2 {
		t.Errorf("nested item fields not parsed: %+v", spec.Fields[3])
	}
	if countFields(spec.Fields) != 6 {
		t.Errorf("countFields() = %d, want 6", countFields(spec.Fields))
	}

	// A name only key resolves for any state and direction.
	nameOnly, ok := set.Lookup("status", DirectionServerToClient, "minecraft:pong_response")
	if !ok {
		t.Fatal("name only schema for minecraft:pong_response not found")
	}
	if nameOnly.Summary == "" {
		t.Error("name only schema lost its summary")
	}

	// A state and direction specific key must not leak into another direction.
	if _, ok := set.Lookup("play", DirectionClientToServer, "minecraft:give_item"); ok {
		t.Error("play/s2c schema must not match play/c2s")
	}
}

func TestLoadPacketSchemasDirectory(t *testing.T) {
	dir := t.TempDir()
	writeSchemaFile(t, dir, "b.json", `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:set_health": {"fields": [{"name": "health", "type": "float"}]}}
}`)
	writeSchemaFile(t, dir, "a.json", `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:keep_alive": {"fields": [{"name": "id", "type": "long"}]}}
}`)
	// Non JSON files are ignored.
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore me"), 0o644); err != nil {
		t.Fatalf("write notes: %v", err)
	}

	set, err := LoadPacketSchemas(dir)
	if err != nil {
		t.Fatalf("LoadPacketSchemas() = %v", err)
	}
	if _, ok := set.Lookup("play", DirectionServerToClient, "minecraft:keep_alive"); !ok {
		t.Error("missing minecraft:keep_alive schema")
	}
	if _, ok := set.Lookup("play", DirectionServerToClient, "minecraft:set_health"); !ok {
		t.Error("missing minecraft:set_health schema")
	}
}

func TestLoadPacketSchemasEmptyPaths(t *testing.T) {
	set, err := LoadPacketSchemas()
	if err != nil {
		t.Fatalf("LoadPacketSchemas() = %v", err)
	}
	if _, ok := set.Lookup("play", DirectionServerToClient, "minecraft:give_item"); ok {
		t.Error("empty schema set should not resolve any packet")
	}
	var nilSet *PacketSchemaSet
	if _, ok := nilSet.Lookup("play", DirectionServerToClient, "minecraft:give_item"); ok {
		t.Error("nil schema set should not resolve any packet")
	}
}

func TestLoadPacketSchemasValidation(t *testing.T) {
	cases := map[string]string{
		"duplicate field": `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": [
    {"name": "id", "type": "varint"}, {"name": "id", "type": "long"}]}}
}`,
		"missing type": `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": [{"name": "id"}]}}
}`,
		"missing name": `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": [{"type": "varint"}]}}
}`,
		"no fields": `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": []}}
}`,
		"unknown direction": `{
  "schema_version": 1,
  "packets": {"play/sideways/minecraft:x": {"fields": [{"name": "id", "type": "varint"}]}}
}`,
		"too many key segments": `{
  "schema_version": 1,
  "packets": {"play/s2c/extra/minecraft:x": {"fields": [{"name": "id", "type": "varint"}]}}
}`,
		"unsupported version": `{
  "schema_version": 3,
  "packets": {"play/s2c/minecraft:x": {"fields": [{"name": "id", "type": "varint"}]}}
}`,
		"no packets": `{"schema_version": 1, "packets": {}}`,
		"unknown field": `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fieldz": [{"name": "id", "type": "varint"}]}}
}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeSchemaFile(t, dir, "schema.json", content)
			if _, err := LoadPacketSchemas(path); !errors.Is(err, ErrInvalidPacketSchema) {
				t.Fatalf("err = %v, want ErrInvalidPacketSchema", err)
			}
		})
	}
}

func TestLoadPacketSchemasRejectsDuplicatePacket(t *testing.T) {
	dir := t.TempDir()
	writeSchemaFile(t, dir, "a.json", `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": [{"name": "id", "type": "varint"}]}}
}`)
	writeSchemaFile(t, dir, "b.json", `{
  "schema_version": 1,
  "packets": {"play/s2c/minecraft:x": {"fields": [{"name": "id", "type": "long"}]}}
}`)
	if _, err := LoadPacketSchemas(dir); !errors.Is(err, ErrInvalidPacketSchema) {
		t.Fatalf("err = %v, want ErrInvalidPacketSchema", err)
	}
}

func TestLoadPacketSchemasMissingPath(t *testing.T) {
	_, err := LoadPacketSchemas(filepath.Join(t.TempDir(), "absent.json"))
	if err == nil {
		t.Fatal("expected an error for a missing schema path")
	}
}

func TestPacketSchemaExplicitStateAndDirection(t *testing.T) {
	dir := t.TempDir()
	path := writeSchemaFile(t, dir, "schema.json", `{
  "schema_version": 1,
  "packets": {"minecraft:open_screen": {
    "state": "play",
    "direction": "clientbound",
    "fields": [{"name": "window_id", "type": "varint"}]
  }}
}`)
	set, err := LoadPacketSchemas(path)
	if err != nil {
		t.Fatalf("LoadPacketSchemas() = %v", err)
	}
	if _, ok := set.Lookup("play", DirectionServerToClient, "minecraft:open_screen"); !ok {
		t.Error("explicit state and direction were not applied")
	}
}

func TestPacketSchemaFieldsRoundTrip(t *testing.T) {
	spec := PacketSchema{Fields: []PacketFieldSchema{{Name: "id", Type: "varint"}}}
	encoded, err := json.Marshal(spec.Fields)
	if err != nil {
		t.Fatalf("marshal fields: %v", err)
	}
	if string(encoded) != `[{"name":"id","type":"varint"}]` {
		t.Errorf("encoded fields = %s", encoded)
	}
}
