package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Provenance constants shared by every row of the core pack.
const (
	// SourceDataGenerator names the Mojang Data Generator as the origin of the
	// generated rows.
	SourceDataGenerator = "Mojang data generator reports"
	// ProtocolReferenceURL points at the public protocol documentation used to
	// cross check packet ids and directions.
	ProtocolReferenceURL = "https://minecraft.wiki/w/Java_Edition_protocol"
)

// Counts summarises how many records a build produced. It is reported by the
// builder CLI and asserted by the end to end tests.
type Counts struct {
	Packets           int `json:"packets"`
	Registries        int `json:"registries"`
	RegistryKinds     int `json:"registry_kinds"`
	Constraints       int `json:"constraints"`
	Commands          int `json:"commands"`
	Tags              int `json:"tags"`
	BlockStates       int `json:"block_states"`
	PacketsWithSchema int `json:"packets_with_schema"`
}

// Dataset is the parsed, deterministic view of every core input.
type Dataset struct {
	MinecraftVersion string
	Packets          []schema.Packet
	Registries       []schema.RegistryEntry
	Constraints      []schema.ConstraintRule
	Counts           Counts
}

// Load parses the reports, the optional packet schemas and the constraint
// library described by opts. It performs no I/O outside those inputs.
func Load(ctx context.Context, opts Options) (Dataset, error) {
	if err := opts.normalize(); err != nil {
		return Dataset{}, err
	}
	if err := ctx.Err(); err != nil {
		return Dataset{}, err
	}
	reportsDir := opts.ReportsDir
	if err := requireDir(reportsDir, "reports"); err != nil {
		return Dataset{}, err
	}

	registries, err := parseRegistries(filepath.Join(reportsDir, ReportsRegistriesFile))
	if err != nil {
		return Dataset{}, err
	}
	packets, err := parsePackets(filepath.Join(reportsDir, ReportsPacketsFile))
	if err != nil {
		return Dataset{}, err
	}
	blocks, err := parseBlocks(filepath.Join(reportsDir, ReportsBlocksFile))
	if err != nil {
		return Dataset{}, err
	}
	commands, err := parseCommands(filepath.Join(reportsDir, ReportsCommandsFile))
	if err != nil {
		return Dataset{}, err
	}
	tags, err := parseTags(filepath.Join(reportsDir, ReportsTagsDir))
	if err != nil {
		return Dataset{}, err
	}
	schemas, err := LoadPacketSchemas(opts.PacketSchemas...)
	if err != nil {
		return Dataset{}, err
	}
	constraints, err := LoadConstraints(opts.ConstraintsDir, opts.MinecraftVersion)
	if err != nil {
		return Dataset{}, err
	}

	ds := Dataset{MinecraftVersion: opts.MinecraftVersion}
	ds.Packets = buildPackets(opts.MinecraftVersion, packets, schemas, &ds.Counts)
	registryRows, err := buildRegistries(opts.MinecraftVersion, registries, blocks, commands, tags, &ds.Counts)
	if err != nil {
		return Dataset{}, err
	}
	ds.Registries = registryRows
	ds.Constraints = constraints
	ds.Counts.Constraints = len(constraints)
	return ds, nil
}

// requireDir reports a clear error when a required input directory is absent.
func requireDir(path, label string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("core: %s directory is required", label)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("core: %s directory %q: %w", label, path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("core: %s path %q is not a directory", label, path)
	}
	return nil
}

// buildPackets turns the flattened packets.json rows into packet records,
// enriching them with the optional field schemas.
func buildPackets(version string, rows []packetRow, schemas *PacketSchemaSet, counts *Counts) []schema.Packet {
	packets := make([]schema.Packet, 0, len(rows))
	for _, row := range rows {
		namespace, _, canonical := normalizePacketName(row.Name)
		summary := fmt.Sprintf("%s %s packet %s (protocol id %d)",
			row.State, directionLabel(row.Direction), canonical, row.ProtocolID)
		fieldsJSON := "[]"
		fieldCount := 0
		if spec, ok := schemas.Lookup(row.State, row.Direction, canonical); ok {
			if encoded, err := json.Marshal(spec.Fields); err == nil {
				fieldsJSON = string(encoded)
				fieldCount = countFields(spec.Fields)
			}
			if strings.TrimSpace(spec.Summary) != "" {
				summary = spec.Summary
			}
			counts.PacketsWithSchema++
		}
		packets = append(packets, schema.Packet{
			PacketID:         row.ProtocolID,
			Name:             row.Name,
			CanonicalName:    canonical,
			Namespace:        namespace,
			Direction:        row.Direction,
			State:            row.State,
			MinecraftVersion: version,
			FieldCount:       fieldCount,
			FieldsJSON:       fieldsJSON,
			Summary:          summary,
			Source:           SourceDataGenerator,
			AuthorityTier:    schema.TierPrimary,
			SourceURL:        ProtocolReferenceURL,
			License:          schema.LicenseMIT,
		})
	}
	counts.Packets = len(packets)
	return packets
}

// countFields counts the fields of a schema, including nested fields.
func countFields(fields []PacketFieldSchema) int {
	total := len(fields)
	for _, field := range fields {
		if len(field.Fields) > 0 {
			total += countFields(field.Fields)
		}
	}
	return total
}

// buildRegistries turns registries.json, blocks.json, commands.json and the tag
// files into registry records. The output is sorted by registry and key so two
// builds of the same reports write identical rows.
func buildRegistries(
	version string,
	registries map[string]registryReport,
	blocks map[string]BlockReport,
	commands map[string]commandRecord,
	tags []tagFile,
	counts *Counts,
) ([]schema.RegistryEntry, error) {
	type registryKey struct{ registry, key string }
	rows := map[registryKey]schema.RegistryEntry{}
	blockStates := map[string]int{}
	tagMembership := map[registryKey][]string{}

	// Registries reported by the data generator.
	for _, registry := range sortedKeys(registries) {
		report := registries[registry]
		for _, key := range sortedKeys(report.Entries) {
			entry := report.Entries[key]
			namespace, path := splitResourceLocation(key)
			rows[registryKey{registry, key}] = schema.RegistryEntry{
				Registry:              registry,
				Key:                   key,
				Namespace:             namespace,
				Path:                  path,
				NumericID:             -1,
				ProtocolID:            entry.ProtocolID,
				DefaultPropertiesJSON: "{}",
				BlockStatesJSON:       "[]",
				TagsJSON:              "[]",
				MinecraftVersion:      version,
				Source:                SourceDataGenerator,
				AuthorityTier:         schema.TierPrimary,
				License:               schema.LicenseMIT,
			}
		}
	}
	counts.RegistryKinds = len(registries)

	// Block state documents. A block that is missing from registries.json is
	// still recorded because blocks.json is authoritative for block states.
	for _, key := range sortedKeys(blocks) {
		block := blocks[key]
		statesJSON, err := normalizedBlockStates(block)
		if err != nil {
			return nil, err
		}
		propsJSON, err := normalizedBlockProperties(block)
		if err != nil {
			return nil, err
		}
		rk := registryKey{RegistryBlocks, key}
		entry, ok := rows[rk]
		if !ok {
			namespace, path := splitResourceLocation(key)
			entry = schema.RegistryEntry{
				Registry:              RegistryBlocks,
				Key:                   key,
				Namespace:             namespace,
				Path:                  path,
				NumericID:             -1,
				ProtocolID:            -1,
				DefaultPropertiesJSON: "{}",
				BlockStatesJSON:       "[]",
				TagsJSON:              "[]",
				MinecraftVersion:      version,
				Source:                SourceDataGenerator,
				AuthorityTier:         schema.TierPrimary,
				License:               schema.LicenseMIT,
			}
		}
		entry.BlockStatesJSON = statesJSON
		entry.DefaultPropertiesJSON = propsJSON
		entry.Summary = blockSummary(key, block)
		rows[rk] = entry
		blockStates[key] = len(block.States)
	}

	// Tag membership: every tag value that names an existing registry entry is
	// attached to that entry, and the tag itself becomes a registry row.
	for _, tag := range tags {
		tagRegistry := tagRegistryName(tag.Kind)
		registry := RegistryTagPrefix + tag.Kind
		namespace, path := splitResourceLocation(tag.ID)
		valuesJSON, err := json.Marshal(tag.Values)
		if err != nil {
			valuesJSON = []byte("[]")
		}
		rows[registryKey{registry, tag.ID}] = schema.RegistryEntry{
			Registry:              registry,
			Key:                   tag.ID,
			Namespace:             namespace,
			Path:                  path,
			NumericID:             -1,
			ProtocolID:            -1,
			DefaultPropertiesJSON: "{}",
			BlockStatesJSON:       "[]",
			TagsJSON:              string(valuesJSON),
			Summary:               tagSummary(tag.ID, tag.Kind, tag.Values),
			MinecraftVersion:      version,
			Source:                SourceDataGenerator,
			AuthorityTier:         schema.TierPrimary,
			License:               schema.LicenseMIT,
		}
		for _, value := range tag.Values {
			if strings.HasPrefix(value, "#") {
				// Nested tag references are recorded on the tag row only.
				continue
			}
			rk := registryKey{tagRegistry, canonicalName(value)}
			if _, ok := rows[rk]; !ok {
				continue
			}
			tagMembership[rk] = append(tagMembership[rk], tag.ID)
		}
	}

	for rk, ids := range tagMembership {
		entry, ok := rows[rk]
		if !ok {
			continue
		}
		entry.TagsJSON = encodeSortedStrings(ids)
		rows[rk] = entry
	}

	// Commands reported by the data generator.
	for _, name := range sortedKeys(commands) {
		record := commands[name]
		properties, err := json.Marshal(record)
		if err != nil {
			properties = []byte("{}")
		}
		rows[registryKey{RegistryCommands, name}] = schema.RegistryEntry{
			Registry:              RegistryCommands,
			Key:                   name,
			Namespace:             defaultNamespace,
			Path:                  name,
			NumericID:             -1,
			ProtocolID:            -1,
			DefaultPropertiesJSON: string(properties),
			BlockStatesJSON:       "[]",
			TagsJSON:              "[]",
			Summary:               commandSummary(name, record),
			MinecraftVersion:      version,
			Source:                SourceDataGenerator,
			AuthorityTier:         schema.TierPrimary,
			License:               schema.LicenseMIT,
		}
	}

	out := make([]schema.RegistryEntry, 0, len(rows))
	for _, entry := range rows {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Registry != out[j].Registry {
			return out[i].Registry < out[j].Registry
		}
		return out[i].Key < out[j].Key
	})

	counts.Registries = len(out)
	counts.Commands = len(commands)
	counts.Tags = len(tags)
	totalStates := 0
	for _, n := range blockStates {
		totalStates += n
	}
	counts.BlockStates = totalStates
	return out, nil
}

// tagRegistryName maps a tag kind directory to the registry it tags.
func tagRegistryName(kind string) string {
	if strings.Contains(kind, ":") {
		return kind
	}
	return defaultNamespace + ":" + kind
}

// encodeSortedStrings renders a de-duplicated, sorted JSON string array.
func encodeSortedStrings(values []string) string {
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, v := range values {
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		unique = append(unique, v)
	}
	sort.Strings(unique)
	data, err := json.Marshal(unique)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// ErrEmptyDataset is returned when a build would produce a pack without a
// single packet or registry row.
var ErrEmptyDataset = errors.New("core: dataset is empty")

// Validate reports whether the dataset is complete enough to be written.
func (d Dataset) Validate() error {
	if strings.TrimSpace(d.MinecraftVersion) == "" {
		return fmt.Errorf("%w: minecraft_version", schema.ErrMissingField)
	}
	if len(d.Packets) == 0 {
		return fmt.Errorf("%w: no packets", ErrEmptyDataset)
	}
	if len(d.Registries) == 0 {
		return fmt.Errorf("%w: no registries", ErrEmptyDataset)
	}
	if len(d.Constraints) == 0 {
		return fmt.Errorf("%w: no constraint rules", ErrEmptyDataset)
	}
	return nil
}
