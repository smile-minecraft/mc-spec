package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixturePath returns the path of a file below testdata/.
func fixturePath(t *testing.T, parts ...string) string {
	t.Helper()
	return filepath.Join(append([]string{"testdata"}, parts...)...)
}

func TestParseRegistriesFixture(t *testing.T) {
	reports, err := parseRegistries(fixturePath(t, "reports", ReportsRegistriesFile))
	if err != nil {
		t.Fatalf("parseRegistries() = %v", err)
	}
	if len(reports) != 3 {
		t.Fatalf("registries = %d, want 3", len(reports))
	}
	blocks, ok := reports[RegistryBlocks]
	if !ok {
		t.Fatalf("missing %s registry", RegistryBlocks)
	}
	if blocks.Default != "minecraft:air" {
		t.Errorf("default = %q, want minecraft:air", blocks.Default)
	}
	if got := blocks.Entries["minecraft:stone"].ProtocolID; got != 1 {
		t.Errorf("stone protocol id = %d, want 1", got)
	}
}

func TestParseRegistriesMissingFile(t *testing.T) {
	_, err := parseRegistries(fixturePath(t, "does-not-exist.json"))
	if !errors.Is(err, ErrMissingReport) {
		t.Fatalf("err = %v, want ErrMissingReport", err)
	}
}

func TestParsePacketsFixture(t *testing.T) {
	rows, err := parsePackets(fixturePath(t, "reports", ReportsPacketsFile))
	if err != nil {
		t.Fatalf("parsePackets() = %v", err)
	}
	if len(rows) != 9 {
		t.Fatalf("packets = %d, want 9", len(rows))
	}
	// The rows must be sorted by state, direction, id and name.
	for i := 1; i < len(rows); i++ {
		prev, cur := rows[i-1], rows[i]
		if prev.State > cur.State {
			t.Fatalf("rows not sorted by state: %v then %v", prev, cur)
		}
		if prev.State == cur.State && prev.Direction > cur.Direction {
			t.Fatalf("rows not sorted by direction: %v then %v", prev, cur)
		}
		if prev.State == cur.State && prev.Direction == cur.Direction && prev.ProtocolID > cur.ProtocolID {
			t.Fatalf("rows not sorted by protocol id: %v then %v", prev, cur)
		}
	}

	found := map[string]packetRow{}
	for _, row := range rows {
		found[row.State+"/"+row.Direction+"/"+row.Name] = row
	}
	chat, ok := found["play/c2s/chat"]
	if !ok {
		t.Fatal("missing play/c2s/chat packet")
	}
	if chat.ProtocolID != 7 {
		t.Errorf("chat protocol id = %d, want 7", chat.ProtocolID)
	}
	if _, ok := found["play/s2c/minecraft:give_item"]; !ok {
		t.Error("missing play/s2c/minecraft:give_item packet")
	}
	if _, ok := found["handshake/c2s/minecraft:intention"]; !ok {
		t.Error("missing handshake/c2s/minecraft:intention packet")
	}
}

func TestParsePacketsRejectsUnknownDirection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ReportsPacketsFile)
	data := `{"play": {"sideways": {"minecraft:chat": {"protocol_id": 1}}}}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	_, err := parsePackets(path)
	if !errors.Is(err, ErrInvalidReport) {
		t.Fatalf("err = %v, want ErrInvalidReport", err)
	}
	if !strings.Contains(err.Error(), "sideways") {
		t.Errorf("err = %v, want the offending direction in the message", err)
	}
}

func TestParseBlocksFixture(t *testing.T) {
	blocks, err := parseBlocks(fixturePath(t, "reports", ReportsBlocksFile))
	if err != nil {
		t.Fatalf("parseBlocks() = %v", err)
	}
	log, ok := blocks["minecraft:oak_log"]
	if !ok {
		t.Fatal("missing minecraft:oak_log")
	}

	states, err := normalizedBlockStates(log)
	if err != nil {
		t.Fatalf("normalizedBlockStates() = %v", err)
	}
	var decoded []blockStateRecord
	if err := json.Unmarshal([]byte(states), &decoded); err != nil {
		t.Fatalf("decode states: %v", err)
	}
	if len(decoded) != 3 {
		t.Fatalf("states = %d, want 3", len(decoded))
	}
	if decoded[0].ID != 117 || decoded[1].ID != 118 || decoded[2].ID != 119 {
		t.Errorf("states not sorted by id: %+v", decoded)
	}
	if !decoded[1].Default {
		t.Errorf("state 118 should be the default state: %+v", decoded[1])
	}
	if decoded[0].Properties["axis"] != "x" {
		t.Errorf("state 117 axis = %q, want x", decoded[0].Properties["axis"])
	}

	props, err := normalizedBlockProperties(log)
	if err != nil {
		t.Fatalf("normalizedBlockProperties() = %v", err)
	}
	var record blockPropertyRecord
	if err := json.Unmarshal([]byte(props), &record); err != nil {
		t.Fatalf("decode properties: %v", err)
	}
	if got := strings.Join(record.Properties["axis"], ","); got != "x,y,z" {
		t.Errorf("axis values = %q, want x,y,z", got)
	}
	if record.Default["axis"] != "y" {
		t.Errorf("default axis = %q, want y", record.Default["axis"])
	}
}

func TestNormalizedBlockPropertiesWithoutStates(t *testing.T) {
	props, err := normalizedBlockProperties(BlockReport{})
	if err != nil {
		t.Fatalf("normalizedBlockProperties() = %v", err)
	}
	if props != `{"properties":{},"default":{}}` {
		t.Errorf("props = %q", props)
	}
}

func TestParseCommandsFixture(t *testing.T) {
	commands, err := parseCommands(fixturePath(t, "reports", ReportsCommandsFile))
	if err != nil {
		t.Fatalf("parseCommands() = %v", err)
	}
	give, ok := commands["give"]
	if !ok {
		t.Fatal("missing give command")
	}
	want := []string{"give <targets> <item>", "give <targets> <item> <count>"}
	if strings.Join(give.Usages, "|") != strings.Join(want, "|") {
		t.Errorf("usages = %v, want %v", give.Usages, want)
	}
	if give.Parsers["targets"] != "minecraft:entity" {
		t.Errorf("targets parser = %q", give.Parsers["targets"])
	}
	if give.Executable {
		t.Error("give should not be executable at the root")
	}

	list, ok := commands["list"]
	if !ok {
		t.Fatal("missing list command")
	}
	if !list.Executable {
		t.Error("list should be executable")
	}
	if strings.Join(list.Usages, "|") != "list" {
		t.Errorf("list usages = %v, want [list]", list.Usages)
	}
}

func TestParseTagsFixture(t *testing.T) {
	tags, err := parseTags(fixturePath(t, "reports", ReportsTagsDir))
	if err != nil {
		t.Fatalf("parseTags() = %v", err)
	}
	if len(tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(tags))
	}
	byID := map[string]tagFile{}
	for _, tag := range tags {
		byID[tag.Kind+"/"+tag.ID] = tag
	}
	logs, ok := byID["block/minecraft:logs"]
	if !ok {
		t.Fatalf("missing block tag minecraft:logs, got %v", byID)
	}
	if got := strings.Join(logs.Values, ","); got != "#minecraft:base_stone_overworld,minecraft:oak_log" {
		t.Errorf("logs values = %q", got)
	}
	if _, ok := byID["item/minecraft:planks"]; !ok {
		t.Error("missing item tag minecraft:planks")
	}
}

func TestParseTagsMissingDirectoryIsEmpty(t *testing.T) {
	tags, err := parseTags(fixturePath(t, "reports", "no-tags-here"))
	if err != nil {
		t.Fatalf("parseTags() = %v", err)
	}
	if len(tags) != 0 {
		t.Fatalf("tags = %d, want 0", len(tags))
	}
}

func TestParseTagValuesRejectsEmptyEntry(t *testing.T) {
	_, err := parseTagValues([]json.RawMessage{json.RawMessage(`""`)})
	if err == nil {
		t.Fatal("expected an error for an empty tag value")
	}
	_, err = parseTagValues([]json.RawMessage{json.RawMessage(`{"required": true}`)})
	if err == nil {
		t.Fatal("expected an error for a tag value object without an id")
	}
}

func TestNormalizeHelpers(t *testing.T) {
	if dir, ok := normalizeDirection("clientbound"); !ok || dir != DirectionServerToClient {
		t.Errorf("normalizeDirection(clientbound) = %q, %v", dir, ok)
	}
	if dir, ok := normalizeDirection("SERVERBOUND"); !ok || dir != DirectionClientToServer {
		t.Errorf("normalizeDirection(SERVERBOUND) = %q, %v", dir, ok)
	}
	if _, ok := normalizeDirection("nope"); ok {
		t.Error("normalizeDirection(nope) should fail")
	}
	if ns, path, canonical := normalizePacketName("chat"); ns != defaultNamespace || path != "chat" || canonical != "minecraft:chat" {
		t.Errorf("normalizePacketName(chat) = %q, %q, %q", ns, path, canonical)
	}
	if ns, path, canonical := normalizePacketName("minecraft:give_item"); ns != "minecraft" || path != "give_item" || canonical != "minecraft:give_item" {
		t.Errorf("normalizePacketName(minecraft:give_item) = %q, %q, %q", ns, path, canonical)
	}
	if got := tagRegistryName("block"); got != "minecraft:block" {
		t.Errorf("tagRegistryName(block) = %q", got)
	}
	if got := tagRegistryName("custom:kind"); got != "custom:kind" {
		t.Errorf("tagRegistryName(custom:kind) = %q", got)
	}
}
