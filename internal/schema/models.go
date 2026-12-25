package schema

// Packet describes one protocol packet of a single Minecraft version.
// Rows are unique per (minecraft_version, state, direction, packet_id).
type Packet struct {
	ID               int64         `json:"id,omitempty"`
	PacketID         int           `json:"packet_id"`
	Name             string        `json:"name"`
	CanonicalName    string        `json:"canonical_name,omitempty"`
	Namespace        string        `json:"namespace,omitempty"`
	Direction        string        `json:"direction"`
	State            string        `json:"state,omitempty"`
	ProtocolVersion  int           `json:"protocol_version,omitempty"`
	MinecraftVersion string        `json:"minecraft_version"`
	FieldCount       int           `json:"field_count,omitempty"`
	FieldsJSON       string        `json:"fields_json,omitempty"`
	Summary          string        `json:"summary,omitempty"`
	Source           string        `json:"source,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier,omitempty"`
	SourceURL        string        `json:"source_url,omitempty"`
	License          string        `json:"license,omitempty"`
}

// Authority returns the authority metadata of the packet.
func (p Packet) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             p.AuthorityTier,
		Source:           p.Source,
		License:          p.License,
		SourceURL:        p.SourceURL,
		MinecraftVersion: p.MinecraftVersion,
	}
}

// RegistryEntry describes one entry of a registry (for example
// minecraft:item / minecraft:stone) including its numeric ids, default
// properties and block states.
type RegistryEntry struct {
	ID                    int64         `json:"id,omitempty"`
	Registry              string        `json:"registry"`
	Key                   string        `json:"key"`
	Namespace             string        `json:"namespace,omitempty"`
	Path                  string        `json:"path,omitempty"`
	NumericID             int           `json:"numeric_id"`
	ProtocolID            int           `json:"protocol_id"`
	DefaultPropertiesJSON string        `json:"default_properties_json,omitempty"`
	BlockStatesJSON       string        `json:"block_states_json,omitempty"`
	TagsJSON              string        `json:"tags_json,omitempty"`
	Summary               string        `json:"summary,omitempty"`
	MinecraftVersion      string        `json:"minecraft_version"`
	Source                string        `json:"source,omitempty"`
	AuthorityTier         AuthorityTier `json:"authority_tier,omitempty"`
	SourceURL             string        `json:"source_url,omitempty"`
	License               string        `json:"license,omitempty"`
}

// Authority returns the authority metadata of the registry entry.
func (r RegistryEntry) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             r.AuthorityTier,
		Source:           r.Source,
		License:          r.License,
		SourceURL:        r.SourceURL,
		MinecraftVersion: r.MinecraftVersion,
	}
}

// APISymbol describes one symbol of a server API surface (Paper, Folia,
// Adventure, MiniMessage, PumpkinMC). Deprecation information is preserved
// because it drives migration advice.
type APISymbol struct {
	ID               int64         `json:"id,omitempty"`
	Core             string        `json:"core"`
	CoreVersion      string        `json:"core_version,omitempty"`
	Kind             string        `json:"kind"`
	Package          string        `json:"package,omitempty"`
	Owner            string        `json:"owner,omitempty"`
	Name             string        `json:"name"`
	Signature        string        `json:"signature"`
	ReturnType       string        `json:"return_type,omitempty"`
	ParametersJSON   string        `json:"parameters_json,omitempty"`
	DocSummary       string        `json:"doc_summary,omitempty"`
	DocBody          string        `json:"doc_body,omitempty"`
	Deprecated       bool          `json:"deprecated,omitempty"`
	DeprecatedSince  string        `json:"deprecated_since,omitempty"`
	Replacement      string        `json:"replacement,omitempty"`
	MinecraftVersion string        `json:"minecraft_version"`
	Source           string        `json:"source,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier,omitempty"`
	SourceURL        string        `json:"source_url,omitempty"`
	License          string        `json:"license,omitempty"`
}

// Authority returns the authority metadata of the API symbol.
func (s APISymbol) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             s.AuthorityTier,
		Source:           s.Source,
		License:          s.License,
		SourceURL:        s.SourceURL,
		MinecraftVersion: s.MinecraftVersion,
	}
}

// WikiSection is one cleaned wiki chunk at Page > Section granularity. The
// source page, license and anchor are preserved for attribution.
type WikiSection struct {
	ID               int64         `json:"id,omitempty"`
	Page             string        `json:"page"`
	Section          string        `json:"section"`
	Anchor           string        `json:"anchor,omitempty"`
	Ordinal          int           `json:"ordinal,omitempty"`
	Depth            int           `json:"depth,omitempty"`
	Content          string        `json:"content,omitempty"`
	LineCount        int           `json:"line_count,omitempty"`
	Summary          string        `json:"summary,omitempty"`
	SourceURL        string        `json:"source_url,omitempty"`
	License          string        `json:"license,omitempty"`
	MinecraftVersion string        `json:"minecraft_version"`
	Source           string        `json:"source,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier,omitempty"`
}

// Authority returns the authority metadata of the wiki section. Wiki content is
// CC BY-SA 3.0 and must always carry its attribution.
func (w WikiSection) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             w.AuthorityTier,
		Source:           w.Source,
		License:          w.License,
		SourceURL:        w.SourceURL,
		MinecraftVersion: w.MinecraftVersion,
	}
}

// ConstraintRule is a curated rule such as a Folia thread boundary or a
// 1.20.5+ data component migration step.
type ConstraintRule struct {
	ID               int64         `json:"id,omitempty"`
	ConstraintKey    string        `json:"constraint_key"`
	Category         string        `json:"category"`
	Title            string        `json:"title"`
	Body             string        `json:"body,omitempty"`
	Core             string        `json:"core,omitempty"`
	AppliesTo        string        `json:"applies_to,omitempty"`
	SinceVersion     string        `json:"since_version,omitempty"`
	UntilVersion     string        `json:"until_version,omitempty"`
	Severity         string        `json:"severity,omitempty"`
	ReferenceURL     string        `json:"reference_url,omitempty"`
	MinecraftVersion string        `json:"minecraft_version"`
	Source           string        `json:"source,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier,omitempty"`
}

// Authority returns the authority metadata of the constraint rule.
func (c ConstraintRule) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             c.AuthorityTier,
		Source:           c.Source,
		SourceURL:        c.ReferenceURL,
		MinecraftVersion: c.MinecraftVersion,
	}
}

// VanillaSource is one member of the locally decompiled vanilla source index.
// Rows are strictly local: the local_only flag is always set and the content
// must never be committed, published or redistributed.
type VanillaSource struct {
	ID               int64         `json:"id,omitempty"`
	ClassName        string        `json:"class_name"`
	Package          string        `json:"package,omitempty"`
	Member           string        `json:"member,omitempty"`
	MemberKind       string        `json:"member_kind,omitempty"`
	Signature        string        `json:"signature,omitempty"`
	Descriptor       string        `json:"descriptor,omitempty"`
	Body             string        `json:"body,omitempty"`
	BodyLines        int           `json:"body_lines,omitempty"`
	ObfuscatedName   string        `json:"obfuscated_name,omitempty"`
	SourceFile       string        `json:"source_file,omitempty"`
	LineStart        int           `json:"line_start,omitempty"`
	LineEnd          int           `json:"line_end,omitempty"`
	MinecraftVersion string        `json:"minecraft_version"`
	Source           string        `json:"source,omitempty"`
	AuthorityTier    AuthorityTier `json:"authority_tier,omitempty"`
	LocalOnly        bool          `json:"local_only"`
}

// Authority returns the authority metadata of the vanilla source record. It is
// always marked local-only.
func (v VanillaSource) Authority() AuthorityMetadata {
	return AuthorityMetadata{
		Tier:             v.AuthorityTier,
		Source:           v.Source,
		MinecraftVersion: v.MinecraftVersion,
		LocalOnly:        true,
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
// It is used by writers so that every row carries a tier even when the caller
// forgot to set one.
func (p *Packet) ApplyDefaults(m PackMetadata) {
	if p.AuthorityTier == "" {
		p.AuthorityTier = m.AuthorityTier
	}
	if p.Source == "" {
		p.Source = m.Source
	}
	if p.License == "" {
		p.License = m.License
	}
	if p.SourceURL == "" {
		p.SourceURL = m.SourceURL
	}
	if p.MinecraftVersion == "" {
		p.MinecraftVersion = m.MinecraftVersion
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
func (r *RegistryEntry) ApplyDefaults(m PackMetadata) {
	if r.AuthorityTier == "" {
		r.AuthorityTier = m.AuthorityTier
	}
	if r.Source == "" {
		r.Source = m.Source
	}
	if r.License == "" {
		r.License = m.License
	}
	if r.SourceURL == "" {
		r.SourceURL = m.SourceURL
	}
	if r.MinecraftVersion == "" {
		r.MinecraftVersion = m.MinecraftVersion
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
func (s *APISymbol) ApplyDefaults(m PackMetadata) {
	if s.AuthorityTier == "" {
		s.AuthorityTier = m.AuthorityTier
	}
	if s.Source == "" {
		s.Source = m.Source
	}
	if s.License == "" {
		s.License = m.License
	}
	if s.SourceURL == "" {
		s.SourceURL = m.SourceURL
	}
	if s.MinecraftVersion == "" {
		s.MinecraftVersion = m.MinecraftVersion
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
func (w *WikiSection) ApplyDefaults(m PackMetadata) {
	if w.AuthorityTier == "" {
		w.AuthorityTier = m.AuthorityTier
	}
	if w.Source == "" {
		w.Source = m.Source
	}
	if w.License == "" {
		w.License = m.License
	}
	if w.SourceURL == "" {
		w.SourceURL = m.SourceURL
	}
	if w.MinecraftVersion == "" {
		w.MinecraftVersion = m.MinecraftVersion
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
func (c *ConstraintRule) ApplyDefaults(m PackMetadata) {
	if c.AuthorityTier == "" {
		c.AuthorityTier = m.AuthorityTier
	}
	if c.Source == "" {
		c.Source = m.Source
	}
	if c.MinecraftVersion == "" {
		c.MinecraftVersion = m.MinecraftVersion
	}
}

// ApplyDefaults fills the provenance fields of a record from its pack metadata.
// The record is always forced to local-only.
func (v *VanillaSource) ApplyDefaults(m PackMetadata) {
	if v.AuthorityTier == "" {
		v.AuthorityTier = m.AuthorityTier
	}
	if v.Source == "" {
		v.Source = m.Source
	}
	if v.MinecraftVersion == "" {
		v.MinecraftVersion = m.MinecraftVersion
	}
	v.LocalOnly = true
}
