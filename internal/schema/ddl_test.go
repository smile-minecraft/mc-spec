package schema

import (
	"strings"
	"testing"
)

func TestDDLIsDeterministic(t *testing.T) {
	t.Parallel()

	first := DDL()
	second := DDL()
	if len(first) == 0 {
		t.Fatal("DDL() must not be empty")
	}
	if len(first) != len(second) {
		t.Fatalf("DDL() length changed between calls: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("DDL()[%d] is not deterministic", i)
		}
	}
}

func TestDDLDeclaresEveryTable(t *testing.T) {
	t.Parallel()

	text := DDLText()
	for _, table := range RequiredTables() {
		want := "CREATE TABLE IF NOT EXISTS " + table + " ("
		if !strings.Contains(text, want) {
			t.Errorf("DDL is missing %q", want)
		}
	}
	if !strings.Contains(text, "CREATE TABLE IF NOT EXISTS pack_meta") {
		t.Error("DDL must declare pack_meta")
	}
	if !strings.Contains(text, "authority_tier") {
		t.Error("DDL must carry an authority_tier column")
	}
	if !strings.Contains(text, "local_only") {
		t.Error("DDL must carry a local_only column")
	}
}

func TestDDLDeclaresFTS5TablesAndTriggers(t *testing.T) {
	t.Parallel()

	text := DDLText()
	for _, spec := range ftsSpecs {
		fts := FTSTable(spec.table)
		if !strings.Contains(text, "CREATE VIRTUAL TABLE IF NOT EXISTS "+fts+" USING fts5(") {
			t.Errorf("DDL is missing the fts5 table %s", fts)
		}
		if !strings.Contains(text, "content='"+spec.table+"'") {
			t.Errorf("fts5 table %s must use %s as external content", fts, spec.table)
		}
		if !strings.Contains(text, "content_rowid='id'") {
			t.Error("fts5 tables must map rowid to the id column")
		}
		for _, suffix := range []string{"_ai", "_ad", "_au"} {
			trigger := spec.table + suffix
			if !strings.Contains(text, "CREATE TRIGGER IF NOT EXISTS "+trigger+" ") {
				t.Errorf("DDL is missing the trigger %s", trigger)
			}
		}
		// The update path must stay in one trigger body: SQLite fires separate
		// AFTER UPDATE triggers in an unspecified order, and running the insert
		// before the delete drops the docsize entry bm25 depends on.
		for _, suffix := range []string{"_au_delete", "_au_insert"} {
			if strings.Contains(text, spec.table+suffix) {
				t.Errorf("table %s must not split the update trigger (%s)", spec.table, suffix)
			}
		}
		// Triggers must use the FTS5 'delete' command: a plain DELETE on the
		// virtual table leaves the inverted index untouched inside a trigger.
		if strings.Contains(text, "DELETE FROM "+fts) {
			t.Errorf("table %s must not use a plain DELETE on its fts table", spec.table)
		}
		if !strings.Contains(text, "VALUES ('delete', old.id,") {
			t.Errorf("table %s must delete fts rows with the FTS5 delete command", spec.table)
		}
	}
}

func TestDDLDeclaresLookupIndexes(t *testing.T) {
	t.Parallel()

	text := DDLText()
	wanted := []string{
		"idx_packets_protocol",
		"idx_packets_name",
		"idx_registries_key",
		"idx_registries_numeric",
		"idx_api_symbols_owner",
		"idx_api_symbols_signature",
		"idx_wiki_sections_page",
		"idx_constraints_category",
		"idx_constraints_core",
		"idx_vanilla_src_class",
	}
	for _, name := range wanted {
		if !strings.Contains(text, "CREATE INDEX IF NOT EXISTS "+name) {
			t.Errorf("DDL is missing the index %s", name)
		}
	}
}

func TestDDLTextEndsWithSemicolon(t *testing.T) {
	t.Parallel()

	text := DDLText()
	if !strings.HasSuffix(text, ";\n") {
		t.Errorf("DDLText() must end with a statement terminator, got %q", text[len(text)-8:])
	}
	if strings.Contains(text, "\n\n\n") {
		t.Error("DDLText() must not contain triple newlines")
	}
}

func TestFTSTableNaming(t *testing.T) {
	t.Parallel()

	if got := FTSTable(TablePackets); got != "packets_fts" {
		t.Errorf("FTSTable(packets) = %q, want packets_fts", got)
	}
	if got := FTSTable(TableVanillaSource); got != "vanilla_src_fts" {
		t.Errorf("FTSTable(vanilla_src) = %q, want vanilla_src_fts", got)
	}
}

func TestRecordApplyDefaults(t *testing.T) {
	t.Parallel()

	meta := NewPackMetadata(PackWiki, "1.21.4", "1")

	p := Packet{Name: "SetContainerSlot"}
	p.ApplyDefaults(meta)
	if p.AuthorityTier != TierSecondary || p.Source != meta.Source || p.License != LicenseWikiCCBYSA {
		t.Errorf("packet defaults not applied: %+v", p)
	}
	if p.MinecraftVersion != "1.21.4" {
		t.Errorf("packet version = %q, want 1.21.4", p.MinecraftVersion)
	}

	explicit := Packet{Name: "X", AuthorityTier: TierPrimary, Source: "custom", License: "custom"}
	explicit.ApplyDefaults(meta)
	if explicit.AuthorityTier != TierPrimary || explicit.Source != "custom" || explicit.License != "custom" {
		t.Errorf("ApplyDefaults must not override explicit values: %+v", explicit)
	}

	v := VanillaSource{ClassName: "net.minecraft.world.level.Level"}
	v.ApplyDefaults(NewPackMetadata(PackVanillaSrc, "1.21.4", "local"))
	if !v.LocalOnly {
		t.Error("vanilla source must always be local-only")
	}
	if v.AuthorityTier != TierPrimary {
		t.Errorf("vanilla source tier = %s, want %s", v.AuthorityTier, TierPrimary)
	}
	if auth := v.Authority(); !auth.LocalOnly || auth.Tier != TierPrimary {
		t.Errorf("VanillaSource.Authority() = %+v", auth)
	}

	w := WikiSection{Page: "Block", Section: "Properties"}
	w.ApplyDefaults(meta)
	if auth := w.Authority(); auth.Tier != TierSecondary || auth.License != LicenseWikiCCBYSA {
		t.Errorf("WikiSection.Authority() = %+v", auth)
	}

	c := ConstraintRule{ConstraintKey: "folia-region-thread", Category: "thread-safety"}
	c.ApplyDefaults(meta)
	if c.AuthorityTier != TierSecondary {
		t.Errorf("constraint tier = %s, want %s", c.AuthorityTier, TierSecondary)
	}

	s := APISymbol{Core: "paper", Name: "getBlockAt", Signature: "getBlockAt(int,int,int)"}
	s.ApplyDefaults(meta)
	if s.AuthorityTier != TierSecondary {
		t.Errorf("api symbol tier = %s, want %s", s.AuthorityTier, TierSecondary)
	}

	r := RegistryEntry{Registry: "minecraft:item", Key: "minecraft:stone"}
	r.ApplyDefaults(NewPackMetadata(PackCore, "1.21.4", "1"))
	if r.AuthorityTier != TierPrimary {
		t.Errorf("registry tier = %s, want %s", r.AuthorityTier, TierPrimary)
	}
}
