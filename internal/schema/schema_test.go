package schema

import (
	"strings"
	"testing"
	"time"
)

func TestAuthorityTierRanks(t *testing.T) {
	t.Parallel()

	tiers := []struct {
		tier AuthorityTier
		rank int
	}{
		{TierPrimary, RankPrimary},
		{TierSecondary, RankSecondary},
		{TierArbiter, RankArbiter},
	}
	for _, tc := range tiers {
		if got := tc.tier.Rank(); got != tc.rank {
			t.Errorf("%s.Rank() = %d, want %d", tc.tier, got, tc.rank)
		}
		if !tc.tier.Valid() {
			t.Errorf("%s.Valid() = false, want true", tc.tier)
		}
		if tc.tier.Label() == "" || tc.tier.Label() == "unknown" {
			t.Errorf("%s.Label() = %q, want a description", tc.tier, tc.tier.Label())
		}
	}
	if AuthorityTier("tertiary").Valid() {
		t.Error("unknown tier must not validate")
	}
	if got := AuthorityTier("tertiary").Rank(); got != 0 {
		t.Errorf("unknown tier rank = %d, want 0", got)
	}
	if got := AuthorityTier("tertiary").Label(); got != "unknown" {
		t.Errorf("unknown tier label = %q, want \"unknown\"", got)
	}
}

func TestResolveAuthority(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		a, b AuthorityTier
		want AuthorityTier
	}{
		{"primary beats secondary", TierPrimary, TierSecondary, TierPrimary},
		{"secondary loses to primary", TierSecondary, TierPrimary, TierPrimary},
		{"arbiter beats primary", TierPrimary, TierArbiter, TierArbiter},
		{"arbiter beats secondary", TierArbiter, TierSecondary, TierArbiter},
		{"same tier keeps first", TierPrimary, TierPrimary, TierPrimary},
		{"unknown loses", AuthorityTier(""), TierSecondary, TierSecondary},
		{"known beats unknown", TierPrimary, AuthorityTier(""), TierPrimary},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveAuthority(tc.a, tc.b); got != tc.want {
				t.Errorf("ResolveAuthority(%s, %s) = %s, want %s", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestPackKindAuthority(t *testing.T) {
	t.Parallel()

	want := map[PackKind]AuthorityTier{
		PackCore:       TierPrimary,
		PackVanillaSrc: TierPrimary,
		PackWiki:       TierSecondary,
		PackDocs:       TierSecondary,
	}
	for kind, tier := range want {
		if !kind.Valid() {
			t.Errorf("%s must be valid", kind)
		}
		if got := kind.AuthorityTier(); got != tier {
			t.Errorf("%s.AuthorityTier() = %s, want %s", kind, got, tier)
		}
		if kind.DefaultLicense() == "" {
			t.Errorf("%s.DefaultLicense() is empty", kind)
		}
		if kind.DefaultSource() == "" {
			t.Errorf("%s.DefaultSource() is empty", kind)
		}
	}
	if !PackVanillaSrc.LocalOnly() {
		t.Error("vanilla-src must be local-only")
	}
	for _, kind := range []PackKind{PackCore, PackWiki, PackDocs} {
		if kind.LocalOnly() {
			t.Errorf("%s must not be local-only", kind)
		}
	}
	if PackWiki.DefaultLicense() != LicenseWikiCCBYSA {
		t.Errorf("wiki license = %q, want %q", PackWiki.DefaultLicense(), LicenseWikiCCBYSA)
	}
	if PackKind("unknown").Valid() {
		t.Error("unknown pack kind must not validate")
	}
}

func TestNewPackMetadataDefaults(t *testing.T) {
	t.Parallel()

	meta := NewPackMetadata(PackWiki, "1.21.4", "2024.10")
	if err := meta.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
	if meta.AuthorityTier != TierSecondary {
		t.Errorf("tier = %s, want %s", meta.AuthorityTier, TierSecondary)
	}
	if meta.License != LicenseWikiCCBYSA {
		t.Errorf("license = %q, want %q", meta.License, LicenseWikiCCBYSA)
	}
	if meta.MaxReadLines != DefaultMaxReadLines {
		t.Errorf("max read lines = %d, want %d", meta.MaxReadLines, DefaultMaxReadLines)
	}
	if DefaultMaxReadLines != 120 {
		t.Errorf("DefaultMaxReadLines = %d, want 120", DefaultMaxReadLines)
	}
	if meta.LocalOnly {
		t.Error("wiki pack must not be local-only")
	}
	if meta.GeneratedAt.IsZero() {
		t.Error("GeneratedAt must be populated")
	}

	local := NewPackMetadata(PackVanillaSrc, "1.21.4", "local")
	if !local.LocalOnly {
		t.Error("vanilla-src metadata must be local-only")
	}
	if local.AuthorityTier != TierPrimary {
		t.Errorf("vanilla-src tier = %s, want %s", local.AuthorityTier, TierPrimary)
	}

	auth := meta.Authority()
	if auth.Tier != TierSecondary || auth.PackKind != PackWiki || auth.License != LicenseWikiCCBYSA {
		t.Errorf("Authority() = %+v", auth)
	}
	if auth.Rank() != RankSecondary {
		t.Errorf("Authority().Rank() = %d, want %d", auth.Rank(), RankSecondary)
	}
	if !strings.Contains(auth.Describe(), "secondary") {
		t.Errorf("Describe() = %q, want it to mention the tier", auth.Describe())
	}
}

func TestPackMetadataValidate(t *testing.T) {
	t.Parallel()

	valid := NewPackMetadata(PackCore, "1.21.4", "1")
	cases := []struct {
		name   string
		mutate func(*PackMetadata)
		want   error
	}{
		{"bad kind", func(m *PackMetadata) { m.PackKind = "nope" }, ErrInvalidPackKind},
		{"bad tier", func(m *PackMetadata) { m.AuthorityTier = "nope" }, ErrInvalidAuthorityTier},
		{"missing version", func(m *PackMetadata) { m.MinecraftVersion = "  " }, ErrMissingField},
		{"missing pack version", func(m *PackMetadata) { m.PackVersion = "" }, ErrMissingField},
		{"missing source", func(m *PackMetadata) { m.Source = "" }, ErrMissingField},
		{"bad max read lines", func(m *PackMetadata) { m.MaxReadLines = 0 }, ErrInvalidMaxReadLines},
		{"bad checksum", func(m *PackMetadata) { m.Checksum = "abc" }, ErrInvalidChecksum},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := valid
			tc.mutate(&meta)
			err := meta.Validate()
			if err == nil {
				t.Fatalf("Validate() = nil, want %v", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want.Error()) {
				t.Errorf("Validate() = %v, want it to wrap %v", err, tc.want)
			}
		})
	}
}

func TestManifestUpsertAndValidate(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 64)
	m := NewManifest("1.21.4")
	artifact := PackArtifact{
		Kind:        PackCore,
		PackVersion: "1.21.4",
		Path:        "packs/core/1.21.4.db",
		SHA256:      digest,
		SizeBytes:   1024,
		GeneratedAt: time.Now().UTC(),
	}
	artifact.Normalize()
	if err := artifact.Validate(); err != nil {
		t.Fatalf("artifact.Validate() = %v", err)
	}
	if artifact.AuthorityTier != TierPrimary {
		t.Errorf("artifact tier = %s, want %s", artifact.AuthorityTier, TierPrimary)
	}
	if artifact.MinecraftVersion != "1.21.4" {
		t.Errorf("artifact version = %q, want 1.21.4", artifact.MinecraftVersion)
	}

	m.Upsert(artifact)
	if len(m.Packs) != 1 {
		t.Fatalf("len(Packs) = %d, want 1", len(m.Packs))
	}
	updated := artifact
	updated.SizeBytes = 2048
	m.Upsert(updated)
	if len(m.Packs) != 1 {
		t.Fatalf("Upsert must replace, len(Packs) = %d", len(m.Packs))
	}
	if m.Packs[0].SizeBytes != 2048 {
		t.Errorf("SizeBytes = %d, want 2048", m.Packs[0].SizeBytes)
	}

	found, ok := m.Find(PackCore, "1.21.4")
	if !ok || found.SHA256 != digest {
		t.Errorf("Find(PackCore, 1.21.4) = %+v, %v", found, ok)
	}
	if _, ok := m.Find(PackCore, "1.20.4"); ok {
		t.Error("Find must miss an absent version")
	}
	if _, ok := m.FindKind(PackWiki); ok {
		t.Error("FindKind must miss an absent kind")
	}
	if err := m.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}

	dup := *m
	dup.Packs = append(append([]PackArtifact{}, m.Packs...), artifact)
	if err := dup.Validate(); err == nil {
		t.Error("Validate() must reject duplicate artifacts")
	}

	bad := artifact
	bad.SHA256 = "not-a-digest"
	if err := bad.Validate(); err == nil {
		t.Error("Validate() must reject a malformed checksum")
	}
}

func TestIsValidSHA256Hex(t *testing.T) {
	t.Parallel()

	if !IsValidSHA256Hex(strings.Repeat("0", 64)) {
		t.Error("64 hex chars must be valid")
	}
	if !IsValidSHA256Hex(strings.Repeat("AB", 32)) {
		t.Error("uppercase hex must be valid")
	}
	for _, s := range []string{"", "abc", strings.Repeat("z", 64), strings.Repeat("0", 63), strings.Repeat("0", 65)} {
		if IsValidSHA256Hex(s) {
			t.Errorf("IsValidSHA256Hex(%q) = true, want false", s)
		}
	}
}
