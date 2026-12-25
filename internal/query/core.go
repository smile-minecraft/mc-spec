package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// PacketQuery configures a packet lookup.
type PacketQuery struct {
	// Query is a packet id, an exact packet name or a free text search.
	Query string
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Direction filters on clientbound / serverbound.
	Direction string
	// State filters on handshake / status / login / play / configuration.
	State string
	// Limit caps the number of summaries returned.
	Limit int
}

// PacketHit is one compact packet summary. It never carries the field schema
// body: that is what keeps a packet lookup cheap.
type PacketHit struct {
	PacketID         int                      `json:"packet_id"`
	Name             string                   `json:"name"`
	CanonicalName    string                   `json:"canonical_name,omitempty"`
	Namespace        string                   `json:"namespace,omitempty"`
	Direction        string                   `json:"direction"`
	State            string                   `json:"state,omitempty"`
	ProtocolVersion  int                      `json:"protocol_version,omitempty"`
	MinecraftVersion string                   `json:"minecraft_version,omitempty"`
	FieldCount       int                      `json:"field_count,omitempty"`
	Summary          string                   `json:"summary,omitempty"`
	Score            float64                  `json:"score,omitempty"`
	Authority        schema.AuthorityMetadata `json:"authority"`
}

// PacketResult is the answer of a packet lookup.
type PacketResult struct {
	Query     string                   `json:"query"`
	Version   string                   `json:"version"`
	Direction string                   `json:"direction,omitempty"`
	State     string                   `json:"state,omitempty"`
	Limit     int                      `json:"limit"`
	Count     int                      `json:"count"`
	Hits      []PacketHit              `json:"hits"`
	Notice    string                   `json:"notice,omitempty"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// LookupPacket is the first stage lookup over the core packet index. The query
// may be a numeric packet id, an exact name or a free text FTS5 search.
func (e *Engine) LookupPacket(ctx context.Context, q PacketQuery) (*PacketResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	handle, meta, err := e.coreDB()
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(q.Query)
	if query == "" {
		return nil, ErrEmptyQuery
	}
	version := e.versionOf(q.Version)
	limit := clampLimit(q.Limit)
	direction, dirErr := normalizeDirection(q.Direction)
	if dirErr != nil {
		return nil, dirErr
	}
	state := strings.ToLower(strings.TrimSpace(q.State))

	type candidate struct {
		packet schema.Packet
		score  float64
	}
	candidates := make([]candidate, 0, 8)

	if id, convErr := strconv.Atoi(query); convErr == nil {
		directions := []string{direction}
		if direction == "" {
			directions = []string{directionS2C, directionC2S}
		}
		for _, dir := range directions {
			rows, err := handle.PacketByID(ctx, version, dir, id)
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				candidates = append(candidates, candidate{packet: row})
			}
		}
	}
	if len(candidates) == 0 {
		rows, err := handle.PacketByName(ctx, version, query)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			candidates = append(candidates, candidate{packet: row})
		}
	}
	if len(candidates) == 0 {
		hits, err := handle.SearchPackets(ctx, query, limit*5)
		if err != nil {
			if errors.Is(err, db.ErrEmptyQuery) {
				return nil, ErrEmptyQuery
			}
			return nil, err
		}
		for _, hit := range hits {
			candidates = append(candidates, candidate{packet: hit.Item, score: hit.Score})
		}
	}

	result := &PacketResult{
		Query:     query,
		Version:   version,
		Direction: direction,
		State:     state,
		Limit:     limit,
		Hits:      []PacketHit{},
		Notice:    versionNotice(meta.MinecraftVersion, version),
		Authority: coreAuthority(meta),
	}
	for _, item := range candidates {
		if version != "" && item.packet.MinecraftVersion != "" &&
			!strings.EqualFold(item.packet.MinecraftVersion, version) {
			continue
		}
		if direction != "" && !strings.EqualFold(item.packet.Direction, direction) {
			continue
		}
		if state != "" && !strings.EqualFold(item.packet.State, state) {
			continue
		}
		result.Hits = append(result.Hits, newPacketHit(item.packet, item.score))
		if len(result.Hits) >= limit {
			break
		}
	}
	result.Count = len(result.Hits)
	return result, nil
}

// Protocol direction codes stored by the core pack.
const (
	directionS2C = "s2c"
	directionC2S = "c2s"
)

// normalizeDirection maps the user facing direction names onto the protocol
// direction codes stored in the core pack.
func normalizeDirection(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", nil
	case "s2c", "clientbound", "client":
		return directionS2C, nil
	case "c2s", "serverbound", "server":
		return directionC2S, nil
	default:
		return "", fmt.Errorf("%w: direction %q must be clientbound (s2c) or serverbound (c2s)", ErrInvalidOption, raw)
	}
}

// newPacketHit turns a packet row into a body free summary.
func newPacketHit(packet schema.Packet, score float64) PacketHit {
	return PacketHit{
		PacketID:         packet.PacketID,
		Name:             packet.Name,
		CanonicalName:    packet.CanonicalName,
		Namespace:        packet.Namespace,
		Direction:        packet.Direction,
		State:            packet.State,
		ProtocolVersion:  packet.ProtocolVersion,
		MinecraftVersion: packet.MinecraftVersion,
		FieldCount:       packet.FieldCount,
		Summary:          packet.Summary,
		Score:            score,
		Authority:        packet.Authority(),
	}
}

// RegistryQuery configures a registry lookup.
type RegistryQuery struct {
	// Query is a free text search used when no exact selector is set.
	Query string
	// Registry restricts the lookup to one registry such as "minecraft:item".
	Registry string
	// Key selects one entry by its exact key.
	Key string
	// ProtocolID selects the entries that carry this protocol id.
	ProtocolID *int
	// NumericID selects the entries that carry this numeric id.
	NumericID *int
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Limit caps the number of summaries returned.
	Limit int
}

// RegistryHit is one compact registry entry summary.
type RegistryHit struct {
	Registry          string                   `json:"registry"`
	Key               string                   `json:"key"`
	Namespace         string                   `json:"namespace,omitempty"`
	Path              string                   `json:"path,omitempty"`
	NumericID         int                      `json:"numeric_id"`
	ProtocolID        int                      `json:"protocol_id"`
	Summary           string                   `json:"summary,omitempty"`
	DefaultProperties map[string]string        `json:"default_properties,omitempty"`
	BlockStateCount   int                      `json:"block_state_count,omitempty"`
	Tags              []string                 `json:"tags,omitempty"`
	MinecraftVersion  string                   `json:"minecraft_version,omitempty"`
	Score             float64                  `json:"score,omitempty"`
	Authority         schema.AuthorityMetadata `json:"authority"`
}

// RegistryResult is the answer of a registry lookup.
type RegistryResult struct {
	Query     string                   `json:"query,omitempty"`
	Registry  string                   `json:"registry,omitempty"`
	Key       string                   `json:"key,omitempty"`
	Version   string                   `json:"version"`
	Limit     int                      `json:"limit"`
	Count     int                      `json:"count"`
	Hits      []RegistryHit            `json:"hits"`
	Notice    string                   `json:"notice,omitempty"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// registryColumns mirrors the column list of the registries table.
const registryColumns = `id, registry, key, namespace, path, numeric_id, protocol_id,
	default_properties_json, block_states_json, tags_json, summary, minecraft_version,
	source, authority_tier, source_url, license`

// LookupRegistry answers a registry lookup. An exact key, a protocol id or a
// numeric id is resolved directly; anything else runs a BM25 search.
func (e *Engine) LookupRegistry(ctx context.Context, q RegistryQuery) (*RegistryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	handle, meta, err := e.coreDB()
	if err != nil {
		return nil, err
	}
	version := e.versionOf(q.Version)
	limit := clampLimit(q.Limit)
	registry := strings.TrimSpace(q.Registry)
	key := strings.TrimSpace(q.Key)
	query := strings.TrimSpace(q.Query)

	result := &RegistryResult{
		Query:     query,
		Registry:  registry,
		Key:       key,
		Version:   version,
		Limit:     limit,
		Hits:      []RegistryHit{},
		Notice:    versionNotice(meta.MinecraftVersion, version),
		Authority: coreAuthority(meta),
	}

	type candidate struct {
		entry schema.RegistryEntry
		score float64
	}
	candidates := make([]candidate, 0, 8)

	switch {
	case key != "":
		if registry == "" {
			return nil, fmt.Errorf("%w: --registry is required together with --key", ErrInvalidOption)
		}
		entry, err := handle.RegistryByKey(ctx, version, registry, key)
		if err != nil {
			if db.IsNotFound(err) {
				return result, nil
			}
			return nil, err
		}
		candidates = append(candidates, candidate{entry: entry})
	case q.ProtocolID != nil || q.NumericID != nil:
		rows, err := registryByID(ctx, handle, version, registry, q.ProtocolID, q.NumericID, limit*5)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			candidates = append(candidates, candidate{entry: row})
		}
	case query != "":
		hits, err := handle.SearchRegistries(ctx, query, limit*5)
		if err != nil {
			if errors.Is(err, db.ErrEmptyQuery) {
				return nil, ErrEmptyQuery
			}
			return nil, err
		}
		for _, hit := range hits {
			candidates = append(candidates, candidate{entry: hit.Item, score: hit.Score})
		}
	default:
		return nil, fmt.Errorf("%w: registry lookup needs a query, a key or an id", ErrEmptyQuery)
	}

	for _, item := range candidates {
		if version != "" && item.entry.MinecraftVersion != "" &&
			!strings.EqualFold(item.entry.MinecraftVersion, version) {
			continue
		}
		if registry != "" && !strings.EqualFold(item.entry.Registry, registry) {
			continue
		}
		result.Hits = append(result.Hits, newRegistryHit(item.entry, item.score))
		if len(result.Hits) >= limit {
			break
		}
	}
	result.Count = len(result.Hits)
	return result, nil
}

// registryByID runs the id selectors that the db package does not expose as a
// named helper. Both queries stay parameterised and read-only.
func registryByID(ctx context.Context, handle *db.DB, version, registry string, protocolID, numericID *int, limit int) ([]schema.RegistryEntry, error) {
	column := "protocol_id"
	value := 0
	if numericID != nil {
		column = "numeric_id"
		value = *numericID
	} else if protocolID != nil {
		value = *protocolID
	} else {
		return nil, fmt.Errorf("%w: registry lookup needs a protocol or numeric id", ErrInvalidOption)
	}
	stmt := "SELECT " + registryColumns + " FROM registries WHERE minecraft_version = ? AND " +
		column + " = ? AND (? = '' OR registry = ?) ORDER BY registry, key LIMIT ?"
	rows, err := handle.SQL().QueryContext(ctx, stmt, version, value, registry, registry, limit)
	if err != nil {
		return nil, fmt.Errorf("query: registry by %s: %w", column, err)
	}
	defer func() { _ = rows.Close() }()
	return collectRegistryRows(rows)
}

// collectRegistryRows drains a registries result set.
func collectRegistryRows(rows *sql.Rows) ([]schema.RegistryEntry, error) {
	entries := make([]schema.RegistryEntry, 0, 4)
	for rows.Next() {
		var (
			entry schema.RegistryEntry
			tier  string
		)
		if err := rows.Scan(&entry.ID, &entry.Registry, &entry.Key, &entry.Namespace, &entry.Path,
			&entry.NumericID, &entry.ProtocolID, &entry.DefaultPropertiesJSON, &entry.BlockStatesJSON,
			&entry.TagsJSON, &entry.Summary, &entry.MinecraftVersion, &entry.Source, &tier,
			&entry.SourceURL, &entry.License); err != nil {
			return nil, fmt.Errorf("query: scan registry entry: %w", err)
		}
		entry.AuthorityTier = schema.AuthorityTier(tier)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query: read registry entries: %w", err)
	}
	return entries, nil
}

// newRegistryHit turns a registry row into a compact summary.
func newRegistryHit(entry schema.RegistryEntry, score float64) RegistryHit {
	hit := RegistryHit{
		Registry:         entry.Registry,
		Key:              entry.Key,
		Namespace:        entry.Namespace,
		Path:             entry.Path,
		NumericID:        entry.NumericID,
		ProtocolID:       entry.ProtocolID,
		Summary:          entry.Summary,
		MinecraftVersion: entry.MinecraftVersion,
		Score:            score,
		Authority:        entry.Authority(),
	}
	if props := decodeStringMap(entry.DefaultPropertiesJSON); len(props) > 0 {
		hit.DefaultProperties = props
	}
	if tags := decodeStringList(entry.TagsJSON); len(tags) > 0 {
		hit.Tags = tags
	}
	hit.BlockStateCount = decodeListLen(entry.BlockStatesJSON)
	return hit
}

// decodeStringMap parses a JSON object of strings, ignoring any other shape.
func decodeStringMap(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	return out
}

// decodeStringList parses a JSON array of strings, ignoring any other shape.
func decodeStringList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	return out
}

// decodeListLen counts the members of a JSON array, ignoring any other shape.
func decodeListLen(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return 0
	}
	var out []json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return 0
	}
	return len(out)
}

// ConstraintQuery configures a constraint lookup.
type ConstraintQuery struct {
	// Query is a free text search over the curated rule library.
	Query string
	// Platform restricts the rules to one server core such as folia, paper,
	// vanilla or pumpkinmc.
	Platform string
	// Severity restricts the rules to error / warning / info.
	Severity string
	// Category restricts the rules to one category.
	Category string
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Limit caps the number of rules returned.
	Limit int
}

// ConstraintHit is one curated constraint rule.
type ConstraintHit struct {
	ConstraintKey string                   `json:"constraint_key"`
	Category      string                   `json:"category"`
	Title         string                   `json:"title"`
	Body          string                   `json:"body,omitempty"`
	Core          string                   `json:"core,omitempty"`
	AppliesTo     string                   `json:"applies_to,omitempty"`
	SinceVersion  string                   `json:"since_version,omitempty"`
	UntilVersion  string                   `json:"until_version,omitempty"`
	Severity      string                   `json:"severity,omitempty"`
	ReferenceURL  string                   `json:"reference_url,omitempty"`
	Truncated     bool                     `json:"truncated,omitempty"`
	Score         float64                  `json:"score,omitempty"`
	Authority     schema.AuthorityMetadata `json:"authority"`
}

// ConstraintResult is the answer of a constraint lookup.
type ConstraintResult struct {
	Query     string                   `json:"query,omitempty"`
	Platform  string                   `json:"platform,omitempty"`
	Severity  string                   `json:"severity,omitempty"`
	Category  string                   `json:"category,omitempty"`
	Version   string                   `json:"version"`
	Limit     int                      `json:"limit"`
	Count     int                      `json:"count"`
	Hits      []ConstraintHit          `json:"hits"`
	Notice    string                   `json:"notice,omitempty"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// CheckConstraints answers a lookup over the curated core constraint rules. The
// rule bodies are capped by the drill-down budget of the engine.
func (e *Engine) CheckConstraints(ctx context.Context, q ConstraintQuery) (*ConstraintResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	handle, meta, err := e.coreDB()
	if err != nil {
		return nil, err
	}
	version := e.versionOf(q.Version)
	limit := clampLimit(q.Limit)
	query := strings.TrimSpace(q.Query)
	platform := strings.ToLower(strings.TrimSpace(q.Platform))
	severity := strings.ToLower(strings.TrimSpace(q.Severity))
	category := strings.TrimSpace(q.Category)

	result := &ConstraintResult{
		Query:     query,
		Platform:  platform,
		Severity:  severity,
		Category:  category,
		Version:   version,
		Limit:     limit,
		Hits:      []ConstraintHit{},
		Notice:    versionNotice(meta.MinecraftVersion, version),
		Authority: coreAuthority(meta),
	}

	type candidate struct {
		rule  schema.ConstraintRule
		score float64
	}
	candidates := make([]candidate, 0, 16)
	switch {
	case query != "":
		hits, err := handle.SearchConstraints(ctx, query, limit*5)
		if err != nil {
			if errors.Is(err, db.ErrEmptyQuery) {
				return nil, ErrEmptyQuery
			}
			return nil, err
		}
		for _, hit := range hits {
			candidates = append(candidates, candidate{rule: hit.Item, score: hit.Score})
		}
	case platform != "":
		rows, err := handle.ConstraintsByCore(ctx, version, platform)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			candidates = append(candidates, candidate{rule: row})
		}
	default:
		rows, err := handle.ConstraintsByCategory(ctx, version, category)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			candidates = append(candidates, candidate{rule: row})
		}
	}

	budget := e.clampLines(0)
	for _, item := range candidates {
		if version != "" && item.rule.MinecraftVersion != "" &&
			!strings.EqualFold(item.rule.MinecraftVersion, version) {
			continue
		}
		if !matchesPlatform(item.rule, platform) {
			continue
		}
		if severity != "" && !strings.EqualFold(item.rule.Severity, severity) {
			continue
		}
		if category != "" && !strings.EqualFold(item.rule.Category, category) {
			continue
		}
		body, truncated, _ := capLines(item.rule.Body, budget)
		result.Hits = append(result.Hits, ConstraintHit{
			ConstraintKey: item.rule.ConstraintKey,
			Category:      item.rule.Category,
			Title:         item.rule.Title,
			Body:          body,
			Core:          item.rule.Core,
			AppliesTo:     item.rule.AppliesTo,
			SinceVersion:  item.rule.SinceVersion,
			UntilVersion:  item.rule.UntilVersion,
			Severity:      item.rule.Severity,
			ReferenceURL:  item.rule.ReferenceURL,
			Truncated:     truncated,
			Score:         item.score,
			Authority:     item.rule.Authority(),
		})
		if len(result.Hits) >= limit {
			break
		}
	}
	result.Count = len(result.Hits)
	return result, nil
}

// matchesPlatform reports whether a constraint rule applies to platform. A rule
// that names no core and no target applies to every platform, which mirrors
// the semantics of db.ConstraintsByCore.
func matchesPlatform(rule schema.ConstraintRule, platform string) bool {
	if platform == "" {
		return true
	}
	core := strings.ToLower(strings.TrimSpace(rule.Core))
	applies := strings.ToLower(strings.TrimSpace(rule.AppliesTo))
	if core == platform || applies == platform {
		return true
	}
	coreAny := core == "" || core == "any"
	appliesAny := applies == "" || applies == "any"
	return coreAny && appliesAny
}

// capLines truncates text to maxLines lines and reports whether it was cut.
func capLines(text string, maxLines int) (string, bool, int) {
	if text == "" {
		return "", false, 0
	}
	lines := strings.Split(text, "\n")
	total := len(lines)
	if maxLines > 0 && total > maxLines {
		return strings.Join(lines[:maxLines], "\n"), true, total
	}
	return text, false, total
}
