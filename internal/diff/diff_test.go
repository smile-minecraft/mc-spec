package diff

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Versions compared by every fixture.
const (
	fromVersion = "1.20.4"
	toVersion   = "1.21.4"
)

// buildPack writes a real SQLite knowledge pack with the given rows and closes
// it again, so the diff can open it read-only exactly like a shipped pack.
func buildPack(t *testing.T, kind schema.PackKind, version string, seed func(*db.DB)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), kind.String()+"-"+version+".db")
	d, err := db.OpenReadWrite(path)
	if err != nil {
		t.Fatalf("OpenReadWrite(%s) = %v", path, err)
	}
	meta := schema.NewPackMetadata(kind, version, "test-pack")
	meta.Generator = "mc-spec-test"
	if err := d.SetPackMetadata(context.Background(), meta); err != nil {
		t.Fatalf("SetPackMetadata() = %v", err)
	}
	if seed != nil {
		seed(d)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	return path
}

// seedPackets writes the packet fixtures of one version.
func seedPackets(t *testing.T, d *db.DB, packets []schema.Packet) {
	t.Helper()
	if err := d.UpsertPackets(context.Background(), packets); err != nil {
		t.Fatalf("UpsertPackets() = %v", err)
	}
}

// seedRegistries writes the registry fixtures of one version.
func seedRegistries(t *testing.T, d *db.DB, entries []schema.RegistryEntry) {
	t.Helper()
	if err := d.UpsertRegistryEntries(context.Background(), entries); err != nil {
		t.Fatalf("UpsertRegistryEntries() = %v", err)
	}
}

// seedAPISymbols writes the API fixtures of one version.
func seedAPISymbols(t *testing.T, d *db.DB, symbols []schema.APISymbol) {
	t.Helper()
	if err := d.UpsertAPISymbols(context.Background(), symbols); err != nil {
		t.Fatalf("UpsertAPISymbols() = %v", err)
	}
}

// fromPackets is the older packet set.
func fromPackets() []schema.Packet {
	return []schema.Packet{
		{
			PacketID: 0x50, Name: "SetHealth", CanonicalName: "SetHealth", Direction: "s2c", State: "play",
			ProtocolVersion: 765, FieldCount: 2,
			FieldsJSON: `[{"name":"health","type":"float"},{"name":"food","type":"varint","optional":true}]`,
		},
		{
			PacketID: 0x23, Name: "KeepAlive", CanonicalName: "KeepAlive", Direction: "s2c", State: "play",
			ProtocolVersion: 765, FieldCount: 1,
			FieldsJSON: `[{"name":"id","type":"long"}]`,
		},
		{
			PacketID: 0x01, Name: "LegacyPing", CanonicalName: "LegacyPing", Direction: "s2c", State: "play",
			ProtocolVersion: 765, FieldCount: 0, FieldsJSON: "[]",
		},
		{
			PacketID: 0x60, Name: "ContainerSlot", CanonicalName: "ContainerSlot", Direction: "s2c", State: "play",
			ProtocolVersion: 765, FieldCount: 2,
			FieldsJSON: `[{"name":"windowId","type":"varint"},{"name":"slot","type":"short","optional":true}]`,
		},
		{
			PacketID: 0x70, Name: "MovedPacket", CanonicalName: "MovedPacket", Direction: "s2c", State: "play",
			ProtocolVersion: 765, FieldCount: 1,
			FieldsJSON: `[{"name":"x","type":"int"}]`,
		},
	}
}

// toPackets is the newer packet set: one unchanged, one moved id, one removed,
// one with a changed field layout, one moved to another state and one added.
func toPackets() []schema.Packet {
	return []schema.Packet{
		{
			PacketID: 0x50, Name: "SetHealth", CanonicalName: "SetHealth", Direction: "s2c", State: "play",
			ProtocolVersion: 769, FieldCount: 2,
			FieldsJSON: `[{"name":"health","type":"float"},{"name":"food","type":"varint","optional":true}]`,
		},
		{
			PacketID: 0x24, Name: "KeepAlive", CanonicalName: "KeepAlive", Direction: "s2c", State: "play",
			ProtocolVersion: 769, FieldCount: 1,
			FieldsJSON: `[{"name":"id","type":"long"}]`,
		},
		{
			PacketID: 0x60, Name: "ContainerSlot", CanonicalName: "ContainerSlot", Direction: "s2c", State: "play",
			ProtocolVersion: 769, FieldCount: 2,
			FieldsJSON: `[{"name":"windowId","type":"varlong"},{"name":"extra","type":"bool"}]`,
		},
		{
			PacketID: 0x70, Name: "MovedPacket", CanonicalName: "MovedPacket", Direction: "s2c", State: "configuration",
			ProtocolVersion: 769, FieldCount: 1,
			FieldsJSON: `[{"name":"x","type":"int"}]`,
		},
		{
			PacketID: 0x80, Name: "BrandNew", CanonicalName: "BrandNew", Direction: "s2c", State: "play",
			ProtocolVersion: 769, FieldCount: 0, FieldsJSON: "[]",
		},
	}
}

// TestDiffPackets covers added, removed, changed and breaking packet rules.
func TestDiffPackets(t *testing.T) {
	from := buildPack(t, schema.PackCore, fromVersion, func(d *db.DB) {
		seedPackets(t, d, fromPackets())
	})
	to := buildPack(t, schema.PackCore, toVersion, func(d *db.DB) {
		seedPackets(t, d, toPackets())
	})

	report, err := Diff(context.Background(), DiffOptions{FromPath: from, ToPath: to, Topics: []Topic{TopicPackets}})
	if err != nil {
		t.Fatalf("Diff() = %v", err)
	}
	if report.FromVersion != fromVersion || report.ToVersion != toVersion {
		t.Fatalf("versions = %q -> %q, want %q -> %q", report.FromVersion, report.ToVersion, fromVersion, toVersion)
	}
	if report.Registries != nil || report.API != nil {
		t.Fatalf("topic filter leaked: registries=%v api=%v", report.Registries != nil, report.API != nil)
	}

	packets := report.Packets
	if packets == nil {
		t.Fatal("packets report is nil")
	}
	if got := len(packets.Added); got != 1 {
		t.Fatalf("added = %d, want 1: %v", got, changeKeys(packets.Added))
	}
	if got := len(packets.Removed); got != 1 {
		t.Fatalf("removed = %d, want 1: %v", got, changeKeys(packets.Removed))
	}
	if got := len(packets.Changed); got != 3 {
		t.Fatalf("changed = %d, want 3: %v", got, changeKeys(packets.Changed))
	}
	if got := len(packets.Breaking); got != 4 {
		t.Fatalf("breaking = %d, want 4: %v", got, changeKeys(packets.Breaking))
	}
	if report.Summary.Unchanged != 1 {
		t.Fatalf("unchanged = %d, want 1", report.Summary.Unchanged)
	}

	// Removed packet.
	removed, ok := findChange(packets.Removed, "play/s2c/LegacyPing")
	if !ok {
		t.Fatalf("LegacyPing removal missing: %v", changeKeys(packets.Removed))
	}
	if !removed.Breaking || !strings.Contains(removed.Reason, "packet removed") {
		t.Fatalf("removed packet not breaking: %+v", removed)
	}

	// Added packet is never breaking.
	added, ok := findChange(packets.Added, "play/s2c/BrandNew")
	if !ok {
		t.Fatalf("BrandNew addition missing: %v", changeKeys(packets.Added))
	}
	if added.Breaking {
		t.Fatalf("added packet must not be breaking: %+v", added)
	}

	// Packet id change.
	keepAlive, ok := findChange(packets.Changed, "play/s2c/KeepAlive")
	if !ok {
		t.Fatalf("KeepAlive change missing: %v", changeKeys(packets.Changed))
	}
	if !keepAlive.Breaking {
		t.Fatalf("KeepAlive id change must be breaking: %+v", keepAlive)
	}
	if !hasDetail(keepAlive, "packet_id", "0x23 (35)", "0x24 (36)") {
		t.Fatalf("KeepAlive details = %+v", keepAlive.Details)
	}

	// Field type change, optional field removal and a new required field.
	slot, ok := findChange(packets.Changed, "play/s2c/ContainerSlot")
	if !ok {
		t.Fatalf("ContainerSlot change missing: %v", changeKeys(packets.Changed))
	}
	if !slot.Breaking {
		t.Fatalf("ContainerSlot must be breaking: %+v", slot)
	}
	if !hasDetail(slot, "field:windowId", "varint", "varlong") {
		t.Fatalf("windowId type change missing: %+v", slot.Details)
	}
	if !hasDetail(slot, "field:slot", "short", "(removed)") {
		t.Fatalf("slot removal missing: %+v", slot.Details)
	}
	if !hasDetail(slot, "field:extra", "", "bool") {
		t.Fatalf("extra addition missing: %+v", slot.Details)
	}
	if !strings.Contains(slot.Reason, "field type changed: windowId") {
		t.Fatalf("slot reason = %q", slot.Reason)
	}
	if !strings.Contains(slot.Reason, "required field added: extra") {
		t.Fatalf("slot reason = %q", slot.Reason)
	}

	// State change.
	moved, ok := findChange(packets.Changed, "configuration/s2c/MovedPacket")
	if !ok {
		t.Fatalf("MovedPacket change missing: %v", changeKeys(packets.Changed))
	}
	if !moved.Breaking {
		t.Fatalf("state change must be breaking: %+v", moved)
	}
	if !hasDetail(moved, "state", "play", "configuration") {
		t.Fatalf("state detail missing: %+v", moved.Details)
	}
	if !strings.Contains(moved.Reason, "state changed") {
		t.Fatalf("moved reason = %q", moved.Reason)
	}

	// The top level breaking list mirrors the topic bucket.
	if len(report.BreakingChanges) != 4 || !report.HasBreakingChanges() {
		t.Fatalf("breaking changes = %d", len(report.BreakingChanges))
	}
}

// fromRegistries is the older registry set.
func fromRegistries() []schema.RegistryEntry {
	return []schema.RegistryEntry{
		{
			Registry: "minecraft:block", Key: "minecraft:stone", NumericID: 1, ProtocolID: 1,
			DefaultPropertiesJSON: "{}",
			BlockStatesJSON:       `[{"id":0,"default":true,"properties":{}}]`,
		},
		{
			Registry: "minecraft:block", Key: "minecraft:oak_log", NumericID: 15, ProtocolID: 15,
			DefaultPropertiesJSON: `{"properties":{"axis":["x","y","z"]},"default":{"axis":"y"}}`,
			BlockStatesJSON: `[{"id":0,"default":false,"properties":{"axis":"x"}},
				{"id":1,"default":true,"properties":{"axis":"y"}},
				{"id":2,"default":false,"properties":{"axis":"z"}}]`,
		},
		{
			Registry: "minecraft:block", Key: "minecraft:legacy_block", NumericID: 200, ProtocolID: 200,
			DefaultPropertiesJSON: "{}", BlockStatesJSON: "[]",
		},
	}
}

// toRegistries is the newer registry set: one unchanged, one with a changed
// property type, a dropped block state and a moved numeric id, one removed and
// one added.
func toRegistries() []schema.RegistryEntry {
	return []schema.RegistryEntry{
		{
			Registry: "minecraft:block", Key: "minecraft:stone", NumericID: 1, ProtocolID: 1,
			DefaultPropertiesJSON: "{}",
			BlockStatesJSON:       `[{"id":0,"default":true,"properties":{}}]`,
		},
		{
			Registry: "minecraft:block", Key: "minecraft:oak_log", NumericID: 16, ProtocolID: 15,
			DefaultPropertiesJSON: `{"properties":{"axis":["x","y"]},"default":{"axis":"y"}}`,
			BlockStatesJSON: `[{"id":0,"default":false,"properties":{"axis":"x"}},
				{"id":1,"default":true,"properties":{"axis":"y"}}]`,
		},
		{
			Registry: "minecraft:block", Key: "minecraft:copper_block", NumericID: 300, ProtocolID: 300,
			DefaultPropertiesJSON: "{}", BlockStatesJSON: "[]",
		},
	}
}

// TestDiffRegistries covers added, removed, changed and breaking registry rules.
func TestDiffRegistries(t *testing.T) {
	from := buildPack(t, schema.PackCore, fromVersion, func(d *db.DB) {
		seedRegistries(t, d, fromRegistries())
	})
	to := buildPack(t, schema.PackCore, toVersion, func(d *db.DB) {
		seedRegistries(t, d, toRegistries())
	})

	report, err := Diff(context.Background(), DiffOptions{FromPath: from, ToPath: to, Topics: []Topic{TopicRegistries}})
	if err != nil {
		t.Fatalf("Diff() = %v", err)
	}
	registries := report.Registries
	if registries == nil {
		t.Fatal("registries report is nil")
	}
	if got := len(registries.Added); got != 1 {
		t.Fatalf("added = %d, want 1: %v", got, changeKeys(registries.Added))
	}
	if got := len(registries.Removed); got != 1 {
		t.Fatalf("removed = %d, want 1: %v", got, changeKeys(registries.Removed))
	}
	if got := len(registries.Changed); got != 1 {
		t.Fatalf("changed = %d, want 1: %v", got, changeKeys(registries.Changed))
	}
	if got := len(registries.Breaking); got != 2 {
		t.Fatalf("breaking = %d, want 2: %v", got, changeKeys(registries.Breaking))
	}
	if report.Summary.Unchanged != 1 {
		t.Fatalf("unchanged = %d, want 1", report.Summary.Unchanged)
	}

	removed, ok := findChange(registries.Removed, "minecraft:block/minecraft:legacy_block")
	if !ok {
		t.Fatalf("legacy_block removal missing: %v", changeKeys(registries.Removed))
	}
	if !removed.Breaking || removed.Reason != "registry entry removed" {
		t.Fatalf("removed registry entry = %+v", removed)
	}

	added, ok := findChange(registries.Added, "minecraft:block/minecraft:copper_block")
	if !ok {
		t.Fatalf("copper_block addition missing: %v", changeKeys(registries.Added))
	}
	if added.Breaking {
		t.Fatalf("added registry entry must not be breaking: %+v", added)
	}

	log, ok := findChange(registries.Changed, "minecraft:block/minecraft:oak_log")
	if !ok {
		t.Fatalf("oak_log change missing: %v", changeKeys(registries.Changed))
	}
	if !log.Breaking {
		t.Fatalf("oak_log must be breaking: %+v", log)
	}
	if !hasDetail(log, "property:axis", "x|y|z", "x|y") {
		t.Fatalf("property type change missing: %+v", log.Details)
	}
	if !hasDetail(log, "numeric_id", "15", "16") {
		t.Fatalf("numeric id change missing: %+v", log.Details)
	}
	if !strings.Contains(log.Reason, "block property type changed: axis") {
		t.Fatalf("log reason = %q", log.Reason)
	}
	if !strings.Contains(log.Reason, "block state(s) removed") {
		t.Fatalf("log reason = %q", log.Reason)
	}
	named := false
	for _, detail := range log.Details {
		if detail.Field == "block_states" && strings.Contains(detail.Note, "axis=z") {
			named = true
		}
	}
	if !named {
		t.Fatalf("removed state not named: %+v", log.Details)
	}
}

// fromAPISymbols is the older API surface.
func fromAPISymbols() []schema.APISymbol {
	return []schema.APISymbol{
		{
			Core: "paper", CoreVersion: "1.20.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "sendMessage", Signature: "sendMessage(String)",
			ReturnType: "void", ParametersJSON: `["String"]`,
		},
		{
			Core: "paper", CoreVersion: "1.20.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "kickPlayer", Signature: "kickPlayer(String)",
			ReturnType: "void", ParametersJSON: `["String"]`,
		},
		{
			Core: "paper", CoreVersion: "1.20.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "getHealth", Signature: "getHealth()",
			ReturnType: "double", ParametersJSON: "[]",
		},
		{
			Core: "paper", CoreVersion: "1.20.4-R0.1", Kind: "method", Package: "org.bukkit",
			Owner: "org.bukkit.Bukkit", Name: "getServer", Signature: "getServer()",
			ReturnType: "Server", ParametersJSON: "[]",
		},
	}
}

// toAPISymbols is the newer API surface: one unchanged, one with a new
// signature, one newly deprecated with a replacement, one removed and one added.
func toAPISymbols() []schema.APISymbol {
	return []schema.APISymbol{
		{
			Core: "paper", CoreVersion: "1.21.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "sendMessage", Signature: "sendMessage(Component)",
			ReturnType: "void", ParametersJSON: `["Component"]`,
		},
		{
			Core: "paper", CoreVersion: "1.21.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "kickPlayer", Signature: "kickPlayer(String)",
			ReturnType: "void", ParametersJSON: `["String"]`,
			Deprecated: true, DeprecatedSince: "1.21", Replacement: "Player.kick(Component)",
		},
		{
			Core: "paper", CoreVersion: "1.21.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "getHealth", Signature: "getHealth()",
			ReturnType: "double", ParametersJSON: "[]",
		},
		{
			Core: "paper", CoreVersion: "1.21.4-R0.1", Kind: "method", Package: "org.bukkit.entity",
			Owner: "org.bukkit.entity.Player", Name: "sendActionBar", Signature: "sendActionBar(String)",
			ReturnType: "void", ParametersJSON: `["String"]`,
		},
	}
}

// TestDiffAPI covers added, removed, changed, deprecated and breaking API rules.
func TestDiffAPI(t *testing.T) {
	from := buildPack(t, schema.PackDocs, fromVersion, func(d *db.DB) {
		seedAPISymbols(t, d, fromAPISymbols())
	})
	to := buildPack(t, schema.PackDocs, toVersion, func(d *db.DB) {
		seedAPISymbols(t, d, toAPISymbols())
	})

	report, err := Diff(context.Background(), DiffOptions{FromPath: from, ToPath: to, Topics: []Topic{TopicAPI}})
	if err != nil {
		t.Fatalf("Diff() = %v", err)
	}
	api := report.API
	if api == nil {
		t.Fatal("api report is nil")
	}
	if got := len(api.Added); got != 1 {
		t.Fatalf("added = %d, want 1: %v", got, changeKeys(api.Added))
	}
	if got := len(api.Removed); got != 1 {
		t.Fatalf("removed = %d, want 1: %v", got, changeKeys(api.Removed))
	}
	if got := len(api.Changed); got != 2 {
		t.Fatalf("changed = %d, want 2: %v", got, changeKeys(api.Changed))
	}
	if got := len(api.Breaking); got != 3 {
		t.Fatalf("breaking = %d, want 3: %v", got, changeKeys(api.Breaking))
	}
	if report.Summary.Unchanged != 1 {
		t.Fatalf("unchanged = %d, want 1", report.Summary.Unchanged)
	}

	removed, ok := findChange(api.Removed, "paper/org.bukkit.Bukkit/getServer#getServer()")
	if !ok {
		t.Fatalf("getServer removal missing: %v", changeKeys(api.Removed))
	}
	if !removed.Breaking || removed.Reason != "public symbol removed" {
		t.Fatalf("removed symbol = %+v", removed)
	}

	added, ok := findChange(api.Added, "paper/org.bukkit.entity.Player/sendActionBar#sendActionBar(String)")
	if !ok {
		t.Fatalf("sendActionBar addition missing: %v", changeKeys(api.Added))
	}
	if added.Breaking {
		t.Fatalf("added symbol must not be breaking: %+v", added)
	}

	sendMessage, ok := findChange(api.Changed, "paper/org.bukkit.entity.Player/sendMessage#sendMessage(Component)")
	if !ok {
		t.Fatalf("sendMessage change missing: %v", changeKeys(api.Changed))
	}
	if !sendMessage.Breaking {
		t.Fatalf("signature change must be breaking: %+v", sendMessage)
	}
	if !hasDetail(sendMessage, "signature", "sendMessage(String)", "sendMessage(Component)") {
		t.Fatalf("signature detail missing: %+v", sendMessage.Details)
	}
	if !strings.Contains(sendMessage.Reason, "signature changed") {
		t.Fatalf("sendMessage reason = %q", sendMessage.Reason)
	}

	kick, ok := findChange(api.Changed, "paper/org.bukkit.entity.Player/kickPlayer#kickPlayer(String)")
	if !ok {
		t.Fatalf("kickPlayer change missing: %v", changeKeys(api.Changed))
	}
	if !kick.Breaking {
		t.Fatalf("new deprecation must be breaking: %+v", kick)
	}
	if !strings.Contains(kick.Reason, "newly deprecated") {
		t.Fatalf("kick reason = %q", kick.Reason)
	}
	if !strings.Contains(kick.Reason, "Player.kick(Component)") {
		t.Fatalf("replacement advice missing from reason: %q", kick.Reason)
	}
	if !hasDetail(kick, "deprecated", "false", "true") {
		t.Fatalf("deprecation detail missing: %+v", kick.Details)
	}
}

// TestDiffAllTopicsAndJSON compares every topic at once and checks that the
// report survives a JSON round trip with its breaking list intact.
func TestDiffAllTopicsAndJSON(t *testing.T) {
	from := buildPack(t, schema.PackCore, fromVersion, func(d *db.DB) {
		seedPackets(t, d, fromPackets())
		seedRegistries(t, d, fromRegistries())
		seedAPISymbols(t, d, fromAPISymbols())
	})
	to := buildPack(t, schema.PackCore, toVersion, func(d *db.DB) {
		seedPackets(t, d, toPackets())
		seedRegistries(t, d, toRegistries())
		seedAPISymbols(t, d, toAPISymbols())
	})

	report, err := Diff(context.Background(), DiffOptions{FromPath: from, ToPath: to})
	if err != nil {
		t.Fatalf("Diff() = %v", err)
	}
	if len(report.Topics) != 3 {
		t.Fatalf("topics = %v, want all three", report.Topics)
	}
	if report.Packets == nil || report.Registries == nil || report.API == nil {
		t.Fatalf("missing topic report: %+v", report)
	}
	wantBreaking := 4 + 2 + 3
	if report.Summary.Breaking != wantBreaking {
		t.Fatalf("breaking = %d, want %d", report.Summary.Breaking, wantBreaking)
	}
	if len(report.BreakingChanges) != wantBreaking {
		t.Fatalf("breaking list = %d, want %d", len(report.BreakingChanges), wantBreaking)
	}

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	var decoded DiffReport
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if decoded.Summary != report.Summary {
		t.Fatalf("summary round trip = %+v, want %+v", decoded.Summary, report.Summary)
	}
	if len(decoded.BreakingChanges) != wantBreaking {
		t.Fatalf("breaking list round trip = %d", len(decoded.BreakingChanges))
	}
	for _, want := range []string{`"from_version":"1.20.4"`, `"to_version":"1.21.4"`, `"breaking_changes"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("JSON missing %s: %s", want, encoded)
		}
	}
}

// TestDiffIdenticalPacks reports no changes at all.
func TestDiffIdenticalPacks(t *testing.T) {
	seed := func(d *db.DB) {
		seedPackets(t, d, fromPackets())
		seedRegistries(t, d, fromRegistries())
		seedAPISymbols(t, d, fromAPISymbols())
	}
	from := buildPack(t, schema.PackCore, fromVersion, seed)
	to := buildPack(t, schema.PackCore, fromVersion, seed)

	report, err := Diff(context.Background(), DiffOptions{FromPath: from, ToPath: to})
	if err != nil {
		t.Fatalf("Diff() = %v", err)
	}
	if report.HasBreakingChanges() {
		t.Fatalf("identical packs reported breaking changes: %+v", report.BreakingChanges)
	}
	if report.Summary.Added != 0 || report.Summary.Removed != 0 || report.Summary.Changed != 0 {
		t.Fatalf("summary = %+v, want no changes", report.Summary)
	}
	if report.Summary.Unchanged != 5+3+4 {
		t.Fatalf("unchanged = %d, want %d", report.Summary.Unchanged, 5+3+4)
	}
}

// TestDiffErrors covers the input validation of the entry points.
func TestDiffErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := Diff(ctx, DiffOptions{ToPath: "b.db"}); !errors.Is(err, ErrMissingPath) {
		t.Fatalf("missing from = %v", err)
	}
	if _, err := Diff(ctx, DiffOptions{FromPath: "a.db"}); !errors.Is(err, ErrMissingPath) {
		t.Fatalf("missing to = %v", err)
	}
	if _, err := Diff(ctx, DiffOptions{FromPath: "a.db", ToPath: "b.db", Topics: []Topic{"packets", "nope"}}); !errors.Is(err, ErrUnknownTopic) {
		t.Fatalf("unknown topic = %v", err)
	}
	if _, err := Compare(ctx, nil, nil, nil); err == nil {
		t.Fatal("Compare(nil, nil) = nil error")
	}
}

// TestParseTopics covers the comma separated topic specification.
func TestParseTopics(t *testing.T) {
	all := AllTopics()
	if len(all) != 3 {
		t.Fatalf("AllTopics() = %v", all)
	}

	topics, err := ParseTopics("")
	if err != nil {
		t.Fatalf("ParseTopics(\"\") = %v", err)
	}
	if len(topics) != 3 {
		t.Fatalf("ParseTopics(\"\") = %v, want every topic", topics)
	}

	topics, err = ParseTopics("registries, packets,registries")
	if err != nil {
		t.Fatalf("ParseTopics() = %v", err)
	}
	if len(topics) != 2 || topics[0] != TopicPackets || topics[1] != TopicRegistries {
		t.Fatalf("ParseTopics() = %v, want [packets registries]", topics)
	}

	if _, err := ParseTopics("packets,unknown"); !errors.Is(err, ErrUnknownTopic) {
		t.Fatalf("ParseTopics(unknown) = %v", err)
	}
}

// findChange looks a change up by its key.
func findChange(changes []Change, key string) (Change, bool) {
	for _, change := range changes {
		if change.Key == key {
			return change, true
		}
	}
	return Change{}, false
}

// hasDetail reports whether a change carries a detail with the exact values.
func hasDetail(change Change, field, before, after string) bool {
	for _, detail := range change.Details {
		if detail.Field == field && detail.Before == before && detail.After == after {
			return true
		}
	}
	return false
}

// changeKeys lists the keys of a change slice for readable failures.
func changeKeys(changes []Change) []string {
	keys := make([]string, 0, len(changes))
	for _, change := range changes {
		keys = append(keys, change.Key)
	}
	return keys
}
