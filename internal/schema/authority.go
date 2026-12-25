// Package schema defines the storage schema, the domain records and the data
// authority metadata framework shared by every mc-spec knowledge pack.
//
// The package is deliberately free of any driver dependency: it only describes
// shapes and DDL, while internal/db owns the connection lifecycle.
package schema

import (
	"fmt"
	"strings"
)

// AuthorityTier ranks how much trust a piece of knowledge deserves.
//
// The hierarchy is fixed and every query result must carry it:
//
//	primary   (tier 1) generated game data ("core") and the locally decompiled
//	          vanilla source ("vanilla-src"); authoritative on its own
//	secondary (tier 2) cleaned minecraft.wiki pages ("wiki") and vendor
//	          documentation ("docs"); useful context, never authoritative over
//	          primary data
//	arbiter   (tier 3) a live differential run against a real server
//	          (mc-dev-serve + BloodCraft); settles conflicts between tiers 1 and 2
type AuthorityTier string

const (
	// TierPrimary is the first authority: core data and local vanilla-src.
	TierPrimary AuthorityTier = "primary"
	// TierSecondary is the second authority: wiki and docs.
	TierSecondary AuthorityTier = "secondary"
	// TierArbiter is the final arbiter: live dual-server diff.
	TierArbiter AuthorityTier = "arbiter"
)

// Numeric ranks used when comparing tiers.
const (
	RankPrimary   = 1
	RankSecondary = 2
	RankArbiter   = 3
)

// AllAuthorityTiers lists every supported tier in ascending authority order.
func AllAuthorityTiers() []AuthorityTier {
	return []AuthorityTier{TierPrimary, TierSecondary, TierArbiter}
}

// Valid reports whether the tier is one of the three known values.
func (t AuthorityTier) Valid() bool {
	switch t {
	case TierPrimary, TierSecondary, TierArbiter:
		return true
	default:
		return false
	}
}

// Rank returns the numeric rank of the tier, or 0 when the tier is unknown.
func (t AuthorityTier) Rank() int {
	switch t {
	case TierPrimary:
		return RankPrimary
	case TierSecondary:
		return RankSecondary
	case TierArbiter:
		return RankArbiter
	default:
		return 0
	}
}

// String implements fmt.Stringer.
func (t AuthorityTier) String() string { return string(t) }

// Label returns a human readable description of the tier.
func (t AuthorityTier) Label() string {
	switch t {
	case TierPrimary:
		return "primary (core, vanilla-src)"
	case TierSecondary:
		return "secondary (wiki, docs)"
	case TierArbiter:
		return "arbiter (live server diff)"
	default:
		return "unknown"
	}
}

// ResolveAuthority picks the winning tier when two sources disagree.
//
// The arbiter always wins because it reflects measured reality. Otherwise the
// tier with the better (numerically lower) rank wins; ties return the first
// argument.
func ResolveAuthority(a, b AuthorityTier) AuthorityTier {
	if a == TierArbiter || b == TierArbiter {
		return TierArbiter
	}
	ra, rb := a.Rank(), b.Rank()
	switch {
	case ra == 0:
		return b
	case rb == 0:
		return a
	case ra <= rb:
		return a
	default:
		return b
	}
}

// PackKind identifies one distributable (or strictly local) knowledge pack.
type PackKind string

const (
	// PackCore holds Mojang data generator output: packets, registries,
	// commands, tags and curated constraint rules.
	PackCore PackKind = "core"
	// PackWiki holds cleaned minecraft.wiki pages (CC BY-SA 3.0).
	PackWiki PackKind = "wiki"
	// PackDocs holds vendor documentation and API references.
	PackDocs PackKind = "docs"
	// PackVanillaSrc holds the strictly local decompiled vanilla index. It is
	// never committed, packaged or redistributed.
	PackVanillaSrc PackKind = "vanilla-src"
)

// AllPackKinds lists every pack kind in a stable order.
func AllPackKinds() []PackKind {
	return []PackKind{PackCore, PackWiki, PackDocs, PackVanillaSrc}
}

// Valid reports whether the pack kind is known.
func (k PackKind) Valid() bool {
	switch k {
	case PackCore, PackWiki, PackDocs, PackVanillaSrc:
		return true
	default:
		return false
	}
}

// AuthorityTier returns the authority tier that every record of the pack
// inherits.
func (k PackKind) AuthorityTier() AuthorityTier {
	switch k {
	case PackCore, PackVanillaSrc:
		return TierPrimary
	case PackWiki, PackDocs:
		return TierSecondary
	default:
		return ""
	}
}

// DefaultLicense returns the license that governs the pack content.
func (k PackKind) DefaultLicense() string {
	switch k {
	case PackWiki:
		return LicenseWikiCCBYSA
	case PackCore, PackDocs:
		return LicenseMIT
	case PackVanillaSrc:
		return LicenseLocalOnly
	default:
		return ""
	}
}

// LocalOnly reports whether the pack must stay on the user's machine and may
// never be committed, published or redistributed.
func (k PackKind) LocalOnly() bool { return k == PackVanillaSrc }

// DefaultSource describes where the pack content originates from.
func (k PackKind) DefaultSource() string {
	switch k {
	case PackCore:
		return "Mojang data generator reports"
	case PackWiki:
		return "minecraft.wiki (cleaned)"
	case PackDocs:
		return "vendor documentation and Javadoc"
	case PackVanillaSrc:
		return "local Vineflower decompilation with official Mojang mappings"
	default:
		return ""
	}
}

// DefaultSourceURL returns the canonical upstream location of the pack.
func (k PackKind) DefaultSourceURL() string {
	switch k {
	case PackWiki:
		return "https://minecraft.wiki"
	case PackVanillaSrc:
		return ""
	default:
		return ""
	}
}

// String implements fmt.Stringer.
func (k PackKind) String() string { return string(k) }

// License and limit constants shared by metadata and query layers.
const (
	// LicenseWikiCCBYSA is the license of the cleaned wiki pack content.
	LicenseWikiCCBYSA = "CC BY-SA 3.0"
	// LicenseMIT is the license applied to generated core data.
	LicenseMIT = "MIT"
	// LicenseLocalOnly marks content that must never leave the machine.
	LicenseLocalOnly = "Local-only, do not redistribute"

	// DefaultMaxReadLines is the default drill-down budget for a single
	// section or symbol body. It keeps context usage bounded.
	DefaultMaxReadLines = 120

	// DefaultMinecraftVersion is used when a record omits the version.
	DefaultMinecraftVersion = ""
)

// AuthorityMetadata describes the provenance and trust level of a record. It
// travels with every query result so that callers can never lose the tier.
type AuthorityMetadata struct {
	Tier             AuthorityTier `json:"authority_tier"`
	Source           string        `json:"source"`
	PackKind         PackKind      `json:"pack_kind,omitempty"`
	License          string        `json:"license,omitempty"`
	SourceURL        string        `json:"source_url,omitempty"`
	MinecraftVersion string        `json:"minecraft_version,omitempty"`
	LocalOnly        bool          `json:"local_only,omitempty"`
}

// Rank returns the numeric rank of the carried tier.
func (m AuthorityMetadata) Rank() int { return m.Tier.Rank() }

// Label returns a human readable description of the carried tier.
func (m AuthorityMetadata) Label() string { return m.Tier.Label() }

// String renders the metadata as a compact human readable summary.
func (m AuthorityMetadata) String() string {
	parts := []string{"tier=" + string(m.Tier)}
	if m.Source != "" {
		parts = append(parts, "source="+m.Source)
	}
	if m.License != "" {
		parts = append(parts, "license="+m.License)
	}
	if m.MinecraftVersion != "" {
		parts = append(parts, "version="+m.MinecraftVersion)
	}
	if m.LocalOnly {
		parts = append(parts, "local_only=true")
	}
	return strings.Join(parts, " ")
}

// Describe renders the metadata for logs and CLI output.
func (m AuthorityMetadata) Describe() string {
	return fmt.Sprintf("%s [%s]", m.Tier.Label(), m.String())
}
