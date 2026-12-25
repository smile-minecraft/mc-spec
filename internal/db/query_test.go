package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

func seedRegistries(t *testing.T, d *DB) {
	t.Helper()
	entries := []schema.RegistryEntry{
		{Registry: "minecraft:item", Key: "minecraft:stone", NumericID: 1, ProtocolID: 1, Summary: "Stone item"},
		{Registry: "minecraft:item", Key: "minecraft:diamond_pickaxe", NumericID: 820, ProtocolID: 820, Summary: "Diamond pickaxe tool"},
		{Registry: "minecraft:block", Key: "minecraft:stone", NumericID: 1, ProtocolID: 1, Summary: "Stone block", TagsJSON: `["minecraft:mineable/pickaxe"]`},
	}
	if err := d.UpsertRegistryEntries(context.Background(), entries); err != nil {
		t.Fatalf("UpsertRegistryEntries() = %v", err)
	}
}

func seedAPISymbols(t *testing.T, d *DB) {
	t.Helper()
	symbols := []schema.APISymbol{
		{
			Core:        "paper",
			CoreVersion: "1.21.4-R0.1-SNAPSHOT",
			Kind:        "method",
			Package:     "org.bukkit",
			Owner:       "World",
			Name:        "getBlockAt",
			Signature:   "getBlockAt(int x, int y, int z)",
			ReturnType:  "Block",
			DocSummary:  "Gets the block at the given coordinates.",
			DocBody:     "Gets the block at the given coordinates. The chunk must be loaded.",
		},
		{
			Core:            "paper",
			Kind:            "method",
			Package:         "org.bukkit",
			Owner:           "World",
			Name:            "getBlockAt",
			Signature:       "getBlockAt(Location location)",
			ReturnType:      "Block",
			DocSummary:      "Gets the block at the given location.",
			Deprecated:      true,
			DeprecatedSince: "1.15.2",
			Replacement:     "getBlockAt(int, int, int)",
		},
		{
			Core:       "folia",
			Kind:       "class",
			Package:    "io.papermc.paper.threadedregions",
			Owner:      "RegionScheduler",
			Name:       "RegionScheduler",
			Signature:  "io.papermc.paper.threadedregions.RegionScheduler",
			DocSummary: "Schedules work on the region owning a location.",
		},
	}
	if err := d.UpsertAPISymbols(context.Background(), symbols); err != nil {
		t.Fatalf("UpsertAPISymbols() = %v", err)
	}
}

func seedWikiSections(t *testing.T, d *DB) {
	t.Helper()
	sections := []schema.WikiSection{
		{
			Page:      "Block",
			Section:   "Block states",
			Anchor:    "Block_states",
			Ordinal:   1,
			Depth:     2,
			Content:   "Blocks are stored in the registry. A block state is a block plus a set of properties.\nProperties include facing, half and waterlogged.",
			LineCount: 2,
			Summary:   "Block states combine a block with properties such as facing and half.",
		},
		{
			Page:      "Block",
			Section:   "History",
			Anchor:    "History",
			Ordinal:   2,
			Depth:     2,
			Content:   "Blocks were introduced in early versions.",
			LineCount: 1,
			Summary:   "Version history of blocks.",
		},
		{
			Page:      "Data component",
			Section:   "Migration",
			Anchor:    "Migration",
			Ordinal:   1,
			Depth:     2,
			Content:   "Since 1.20.5 item stack NBT was replaced by data components.",
			LineCount: 1,
			Summary:   "Data components replaced item NBT in 1.20.5.",
		},
	}
	if err := d.UpsertWikiSections(context.Background(), sections); err != nil {
		t.Fatalf("UpsertWikiSections() = %v", err)
	}
}

func seedConstraints(t *testing.T, d *DB) {
	t.Helper()
	rules := []schema.ConstraintRule{
		{
			ConstraintKey: "folia-region-thread",
			Category:      "thread-safety",
			Title:         "World access must run on the owning region thread",
			Body:          "Folia requires all world mutations to happen on the region owning the chunk.",
			Core:          "folia",
			Severity:      "error",
			ReferenceURL:  "https://docs.papermc.io/folia/",
		},
		{
			ConstraintKey: "data-components-migration",
			Category:      "migration",
			Title:         "Item NBT was replaced by data components in 1.20.5",
			Body:          "ItemStack#getItemMeta no longer round trips through NBT.",
			Core:          "paper",
			SinceVersion:  "1.20.5",
			Severity:      "warning",
		},
		{
			ConstraintKey: "chunk-load-sync",
			Category:      "thread-safety",
			Title:         "Chunk loads are synchronous on the main thread",
			Body:          "Loading a chunk blocks the server thread.",
			Core:          "any",
		},
	}
	if err := d.UpsertConstraints(context.Background(), rules); err != nil {
		t.Fatalf("UpsertConstraints() = %v", err)
	}
}

func seedVanillaSource(t *testing.T, d *DB) {
	t.Helper()
	members := []schema.VanillaSource{
		{
			ClassName:  "net.minecraft.world.level.Level",
			Package:    "net.minecraft.world.level",
			Member:     "setBlock",
			MemberKind: "method",
			Signature:  "setBlock(BlockPos, BlockState, int)",
			Descriptor: "(Lnet/minecraft/core/BlockPos;Lnet/minecraft/world/level/block/state/BlockState;I)Z",
			Body:       "public boolean setBlock(BlockPos pos, BlockState state, int flags) { return this.setBlock(pos, state, flags, 512); }",
			BodyLines:  1,
			LineStart:  1200,
			LineEnd:    1202,
		},
		{
			ClassName:  "net.minecraft.world.level.Level",
			Package:    "net.minecraft.world.level",
			Member:     "getBlockState",
			MemberKind: "method",
			Signature:  "getBlockState(BlockPos)",
			Descriptor: "(Lnet/minecraft/core/BlockPos;)Lnet/minecraft/world/level/block/state/BlockState;",
			Body:       "public BlockState getBlockState(BlockPos pos) { return this.getChunkAt(pos).getBlockState(pos); }",
			BodyLines:  1,
			LineStart:  1180,
			LineEnd:    1182,
		},
	}
	if err := d.UpsertVanillaSources(context.Background(), members); err != nil {
		t.Fatalf("UpsertVanillaSources() = %v", err)
	}
}

func TestSearchPacketsBM25(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)

	hits, err := d.SearchPackets(context.Background(), "container", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("len(hits) = %d, want 2", len(hits))
	}
	if hits[0].Item.Name != "SetContainerSlot" {
		t.Errorf("top hit = %q, want SetContainerSlot", hits[0].Item.Name)
	}
	if hits[0].Score < hits[1].Score {
		t.Errorf("hits are not ordered by score: %f < %f", hits[0].Score, hits[1].Score)
	}
	for _, hit := range hits {
		if hit.Authority.Tier != schema.TierPrimary {
			t.Errorf("hit %q tier = %q, want primary", hit.Item.Name, hit.Authority.Tier)
		}
		if hit.Authority.Source == "" {
			t.Errorf("hit %q has no source metadata", hit.Item.Name)
		}
		if hit.Authority.MinecraftVersion != testVersion {
			t.Errorf("hit %q version = %q, want %q", hit.Item.Name, hit.Authority.MinecraftVersion, testVersion)
		}
		if hit.Item.PacketID == 0 {
			t.Errorf("hit %q lost its packet id", hit.Item.Name)
		}
	}

	hits, err = d.SearchPackets(context.Background(), "container slot", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) == 0 || hits[0].Item.Name != "SetContainerSlot" {
		t.Errorf("top hit for \"container slot\" = %+v", hits)
	}
}

func TestSearchIsCaseInsensitive(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)

	hits, err := d.SearchPackets(context.Background(), "CONTAINER", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("len(hits) = %d, want 2", len(hits))
	}
}

func TestSearchPrefixQuery(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)

	hits, err := d.SearchPackets(context.Background(), "keep*", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 1 || hits[0].Item.Name != "KeepAlive" {
		t.Errorf("prefix search returned %+v", hits)
	}
}

func TestSearchRegistries(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedRegistries(t, d)

	hits, err := d.SearchRegistries(context.Background(), "diamond pickaxe", 10)
	if err != nil {
		t.Fatalf("SearchRegistries() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("SearchRegistries() returned no hits")
	}
	if hits[0].Item.Key != "minecraft:diamond_pickaxe" {
		t.Errorf("top hit = %q, want minecraft:diamond_pickaxe", hits[0].Item.Key)
	}
	if hits[0].Authority.Tier != schema.TierPrimary {
		t.Errorf("tier = %q, want primary", hits[0].Authority.Tier)
	}
	if hits[0].Item.NumericID != 820 {
		t.Errorf("numeric id = %d, want 820", hits[0].Item.NumericID)
	}
}

func TestSearchAPISymbols(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackDocs)
	seedAPISymbols(t, d)

	hits, err := d.SearchAPISymbols(context.Background(), "getBlockAt coordinates", 10)
	if err != nil {
		t.Fatalf("SearchAPISymbols() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("SearchAPISymbols() returned no hits")
	}
	if hits[0].Item.Owner != "World" {
		t.Errorf("top hit owner = %q, want World", hits[0].Item.Owner)
	}
	if hits[0].Authority.Tier != schema.TierSecondary {
		t.Errorf("tier = %q, want secondary", hits[0].Authority.Tier)
	}

	deprecated, err := d.SearchAPISymbols(context.Background(), "getBlockAt location", 10)
	if err != nil {
		t.Fatalf("SearchAPISymbols() = %v", err)
	}
	if len(deprecated) == 0 || !deprecated[0].Item.Deprecated {
		t.Errorf("expected the deprecated overload first, got %+v", deprecated)
	}
}

func TestSearchWikiSections(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackWiki)
	seedWikiSections(t, d)

	hits, err := d.SearchWikiSections(context.Background(), "block states properties", 10)
	if err != nil {
		t.Fatalf("SearchWikiSections() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("SearchWikiSections() returned no hits")
	}
	if hits[0].Item.Page != "Block" || hits[0].Item.Section != "Block states" {
		t.Errorf("top hit = %s > %s, want Block > Block states", hits[0].Item.Page, hits[0].Item.Section)
	}
	if hits[0].Authority.Tier != schema.TierSecondary {
		t.Errorf("tier = %q, want secondary", hits[0].Authority.Tier)
	}
	if hits[0].Authority.License != schema.LicenseWikiCCBYSA {
		t.Errorf("license = %q, want %q", hits[0].Authority.License, schema.LicenseWikiCCBYSA)
	}
	if !strings.Contains(hits[0].Item.Content, "waterlogged") {
		t.Error("wiki hit lost its section content")
	}
}

func TestSearchConstraints(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedConstraints(t, d)

	hits, err := d.SearchConstraints(context.Background(), "region thread world", 10)
	if err != nil {
		t.Fatalf("SearchConstraints() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("SearchConstraints() returned no hits")
	}
	if hits[0].Item.ConstraintKey != "folia-region-thread" {
		t.Errorf("top hit = %q, want folia-region-thread", hits[0].Item.ConstraintKey)
	}
	if hits[0].Authority.Tier != schema.TierPrimary {
		t.Errorf("tier = %q, want primary", hits[0].Authority.Tier)
	}
}

func TestSearchVanillaSource(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackVanillaSrc)
	seedVanillaSource(t, d)

	hits, err := d.SearchVanillaSource(context.Background(), "setBlock flags", 10)
	if err != nil {
		t.Fatalf("SearchVanillaSource() = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("SearchVanillaSource() returned no hits")
	}
	if hits[0].Item.Member != "setBlock" {
		t.Errorf("top hit member = %q, want setBlock", hits[0].Item.Member)
	}
	if !hits[0].Item.LocalOnly || !hits[0].Authority.LocalOnly {
		t.Error("vanilla source hits must always be marked local-only")
	}
	if hits[0].Authority.Tier != schema.TierPrimary {
		t.Errorf("tier = %q, want primary", hits[0].Authority.Tier)
	}
}

func TestSearchRejectsEmptyQuery(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	ctx := context.Background()
	for _, query := range []string{"", "   ", "***", "()"} {
		if _, err := d.SearchPackets(ctx, query, 5); !errors.Is(err, ErrEmptyQuery) {
			t.Errorf("SearchPackets(%q) = %v, want ErrEmptyQuery", query, err)
		}
		if _, err := d.SearchWikiSections(ctx, query, 5); !errors.Is(err, ErrEmptyQuery) {
			t.Errorf("SearchWikiSections(%q) = %v, want ErrEmptyQuery", query, err)
		}
	}
}

func TestSearchEscapesFTS5Operators(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)
	ctx := context.Background()

	// A raw FTS5 operator must never reach the query parser: the search has to
	// behave as a plain term lookup instead of failing with a syntax error.
	for _, query := range []string{
		"container OR NOT",
		"NEAR(container)",
		"name:container",
		"container AND (",
		"\"container",
		"-container",
		"container ^",
	} {
		if _, err := d.SearchPackets(ctx, query, 5); err != nil {
			t.Errorf("SearchPackets(%q) = %v, want no error", query, err)
		}
	}
}

func TestSearchLimitClamping(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	packets := make([]schema.Packet, 0, 30)
	for i := 0; i < 30; i++ {
		packets = append(packets, schema.Packet{
			PacketID:  i + 1,
			Name:      fmt.Sprintf("Container%02d", i),
			Direction: "s2c",
			Summary:   "container packet",
		})
	}
	if err := d.UpsertPackets(context.Background(), packets); err != nil {
		t.Fatalf("UpsertPackets() = %v", err)
	}

	ctx := context.Background()
	hits, err := d.SearchPackets(ctx, "container", 0)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != DefaultSearchLimit {
		t.Errorf("len(hits) = %d, want the default limit %d", len(hits), DefaultSearchLimit)
	}

	hits, err = d.SearchPackets(ctx, "container", 5)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 5 {
		t.Errorf("len(hits) = %d, want 5", len(hits))
	}

	hits, err = d.SearchPackets(ctx, "container", 1000)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 30 {
		t.Errorf("len(hits) = %d, want 30", len(hits))
	}

	if got := clampLimit(-3); got != DefaultSearchLimit {
		t.Errorf("clampLimit(-3) = %d, want %d", got, DefaultSearchLimit)
	}
	if got := clampLimit(MaxSearchLimit * 4); got != MaxSearchLimit {
		t.Errorf("clampLimit(MaxSearchLimit*4) = %d, want %d", got, MaxSearchLimit)
	}
}

func TestExactPacketLookups(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)
	ctx := context.Background()

	byID, err := d.PacketByID(ctx, testVersion, "s2c", 0x0F)
	if err != nil {
		t.Fatalf("PacketByID() = %v", err)
	}
	if len(byID) != 1 || byID[0].Name != "SetContainerSlot" {
		t.Errorf("PacketByID() = %+v", byID)
	}

	byID, err = d.PacketByID(ctx, testVersion, "c2s", 0x0F)
	if err != nil {
		t.Fatalf("PacketByID() = %v", err)
	}
	if len(byID) != 0 {
		t.Errorf("PacketByID() in the wrong direction = %+v, want none", byID)
	}

	byName, err := d.PacketByName(ctx, testVersion, "setcontainerslot")
	if err != nil {
		t.Fatalf("PacketByName() = %v", err)
	}
	if len(byName) != 1 || byName[0].PacketID != 0x0F {
		t.Errorf("PacketByName() = %+v", byName)
	}
}

func TestExactRegistryLookups(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedRegistries(t, d)
	ctx := context.Background()

	entry, err := d.RegistryByKey(ctx, testVersion, "minecraft:item", "minecraft:stone")
	if err != nil {
		t.Fatalf("RegistryByKey() = %v", err)
	}
	if entry.NumericID != 1 || entry.Registry != "minecraft:item" {
		t.Errorf("RegistryByKey() = %+v", entry)
	}

	_, err = d.RegistryByKey(ctx, testVersion, "minecraft:item", "minecraft:bedrock")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("RegistryByKey() on a missing key = %v, want ErrNotFound", err)
	}
	if !IsNotFound(err) {
		t.Error("IsNotFound() = false, want true")
	}

	byID, err := d.RegistryByNumericID(ctx, testVersion, "minecraft:item", 820)
	if err != nil {
		t.Fatalf("RegistryByNumericID() = %v", err)
	}
	if len(byID) != 1 || byID[0].Key != "minecraft:diamond_pickaxe" {
		t.Errorf("RegistryByNumericID() = %+v", byID)
	}
}

func TestExactAPISymbolLookups(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackDocs)
	seedAPISymbols(t, d)
	ctx := context.Background()

	bySignature, err := d.APISymbolsBySignature(ctx, testVersion, "paper", "getBlockAt(int x, int y, int z)")
	if err != nil {
		t.Fatalf("APISymbolsBySignature() = %v", err)
	}
	if len(bySignature) != 1 || bySignature[0].Name != "getBlockAt" {
		t.Errorf("APISymbolsBySignature() = %+v", bySignature)
	}

	byName, err := d.APISymbolsByName(ctx, testVersion, "paper", "getBlockAt")
	if err != nil {
		t.Fatalf("APISymbolsByName() = %v", err)
	}
	if len(byName) != 2 {
		t.Errorf("len(APISymbolsByName) = %d, want 2 overloads", len(byName))
	}

	none, err := d.APISymbolsByName(ctx, testVersion, "pumpkin", "getBlockAt")
	if err != nil {
		t.Fatalf("APISymbolsByName() = %v", err)
	}
	if len(none) != 0 {
		t.Errorf("APISymbolsByName() for an unknown core = %+v, want none", none)
	}
}

func TestExactWikiLookups(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackWiki)
	seedWikiSections(t, d)
	ctx := context.Background()

	section, err := d.WikiSection(ctx, testVersion, "Block", "Block states")
	if err != nil {
		t.Fatalf("WikiSection() = %v", err)
	}
	if section.Anchor != "Block_states" || section.LineCount != 2 {
		t.Errorf("WikiSection() = %+v", section)
	}
	if section.License != schema.LicenseWikiCCBYSA {
		t.Errorf("license = %q, want %q", section.License, schema.LicenseWikiCCBYSA)
	}

	if _, err := d.WikiSection(ctx, testVersion, "Block", "Missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("WikiSection() on a missing section = %v, want ErrNotFound", err)
	}

	page, err := d.WikiPage(ctx, testVersion, "Block")
	if err != nil {
		t.Fatalf("WikiPage() = %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("len(WikiPage) = %d, want 2", len(page))
	}
	if page[0].Ordinal > page[1].Ordinal {
		t.Errorf("WikiPage() is not ordered by ordinal: %d then %d", page[0].Ordinal, page[1].Ordinal)
	}
}

func TestExactConstraintLookups(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedConstraints(t, d)
	ctx := context.Background()

	threadRules, err := d.ConstraintsByCategory(ctx, testVersion, "thread-safety")
	if err != nil {
		t.Fatalf("ConstraintsByCategory() = %v", err)
	}
	if len(threadRules) != 2 {
		t.Errorf("len(thread-safety rules) = %d, want 2", len(threadRules))
	}
	for _, rule := range threadRules {
		if rule.Category != "thread-safety" {
			t.Errorf("rule %q has category %q", rule.ConstraintKey, rule.Category)
		}
	}

	all, err := d.ConstraintsByCategory(ctx, testVersion, "")
	if err != nil {
		t.Fatalf("ConstraintsByCategory() = %v", err)
	}
	if len(all) != 3 {
		t.Errorf("len(all rules) = %d, want 3", len(all))
	}

	folia, err := d.ConstraintsByCore(ctx, testVersion, "folia")
	if err != nil {
		t.Fatalf("ConstraintsByCore() = %v", err)
	}
	// The folia specific rule plus the one that applies to every core.
	if len(folia) != 2 {
		t.Errorf("len(folia rules) = %d, want 2", len(folia))
	}
	for _, rule := range folia {
		if rule.Core != "folia" && rule.Core != "any" {
			t.Errorf("rule %q does not apply to folia", rule.ConstraintKey)
		}
	}
}

func TestExactVanillaLookup(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackVanillaSrc)
	seedVanillaSource(t, d)

	members, err := d.VanillaClass(context.Background(), testVersion, "net.minecraft.world.level.Level")
	if err != nil {
		t.Fatalf("VanillaClass() = %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("len(VanillaClass) = %d, want 2", len(members))
	}
	if members[0].Member != "getBlockState" || members[1].Member != "setBlock" {
		t.Errorf("VanillaClass() order = %q, %q", members[0].Member, members[1].Member)
	}
	for _, m := range members {
		if !m.LocalOnly {
			t.Errorf("member %q is not marked local-only", m.Member)
		}
	}
}

func TestEscapeFTS5Query(t *testing.T) {
	t.Parallel()

	cases := []struct {
		query string
		want  string
	}{
		{"", ""},
		{"   ", ""},
		{"container", `"container"`},
		{"container slot", `"container" "slot"`},
		{"  spaced   out  ", `"spaced" "out"`},
		{"container*", `"container"*`},
		{"container**", `"container"*`},
		{"OR", `"OR"`},
		{"name:container", `"name:container"`},
		{"a\"b", `"a""b"`},
		{`"quoted"`, `"quoted"`},
		{"()", ""},
		{"-", ""},
		{"getBlockAt(int,int,int)", `"getBlockAt(int,int,int)"`},
		{"1.21.4", `"1.21.4"`},
	}
	for _, tc := range cases {
		if got := EscapeFTS5Query(tc.query); got != tc.want {
			t.Errorf("EscapeFTS5Query(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
}

func TestFTSTriggersStayInSync(t *testing.T) {
	t.Parallel()

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)
	seedPackets(t, d)
	ctx := context.Background()

	// The new values must not contain any token of the old ones, otherwise the
	// test could not tell a stale index entry from a real match.
	if _, err := d.SQL().ExecContext(ctx, "UPDATE packets SET name = 'Renamed', summary = 'Renamed container payload' WHERE name = 'KeepAlive'"); err != nil {
		t.Fatalf("update = %v", err)
	}

	hits, err := d.SearchPackets(ctx, "keepalive", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("stale token after update: %+v", hits)
	}

	hits, err = d.SearchPackets(ctx, "renamed", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 1 {
		t.Errorf("len(hits) after update = %d, want 1", len(hits))
	}

	if _, err := d.SQL().ExecContext(ctx, "DELETE FROM packets WHERE name = 'SetContainerSlot'"); err != nil {
		t.Fatalf("delete = %v", err)
	}
	hits, err = d.SearchPackets(ctx, "batched", 10)
	if err != nil {
		t.Fatalf("SearchPackets() = %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("stale token after delete: %+v", hits)
	}
}

func TestSearchLatencyUnder10ms(t *testing.T) {
	t.Parallel()

	if raceDetectorEnabled {
		t.Skip("the race detector instruments the pure Go SQLite engine far beyond the 10ms budget")
	}

	d := newTestDB(t)
	seedPack(t, d, schema.PackCore)

	const corpus = 5000
	if err := d.UpsertPackets(context.Background(), benchmarkPackets(corpus)); err != nil {
		t.Fatalf("UpsertPackets() = %v", err)
	}

	ctx := context.Background()
	// Typical queries: one exact hit, a topic slice and a prefix query.
	queries := []string{"setcontainerslot00042", "topic42", "topic7*", "topic13"}
	for _, q := range queries {
		if _, err := d.SearchPackets(ctx, q, 10); err != nil {
			t.Fatalf("warmup SearchPackets(%q) = %v", q, err)
		}
	}

	const samples = 40
	durations := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		query := queries[i%len(queries)]
		start := time.Now()
		if _, err := d.SearchPackets(ctx, query, 10); err != nil {
			t.Fatalf("SearchPackets(%q) = %v", query, err)
		}
		durations = append(durations, time.Since(start))
	}
	median := medianDuration(durations)
	if median > 10*time.Millisecond {
		t.Errorf("median FTS5 query latency = %s, want < 10ms", median)
	}
	t.Logf("median FTS5 query latency over %d packets = %s", corpus, median)
}

// medianDuration returns the median of a non-empty slice.
func medianDuration(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]time.Duration, len(values))
	copy(sorted, values)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j] < sorted[j-1]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	return sorted[len(sorted)/2]
}
