// Package core ingests the Mojang Data Generator reports, the optional packet
// field schemas and the curated core constraint rule library, and builds the
// deterministic "core" knowledge pack.
//
// The package never stores decompiled vanilla source: every record it writes
// comes from a data generator report, a hand written schema or a curated rule.
package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Names of the reports a Mojang Data Generator run writes into reports/.
const (
	ReportsRegistriesFile = "registries.json"
	ReportsPacketsFile    = "packets.json"
	ReportsBlocksFile     = "blocks.json"
	ReportsCommandsFile   = "commands.json"
	ReportsTagsDir        = "tags"
)

// Protocol directions as stored in the packets table.
const (
	// DirectionClientToServer is the serverbound direction ("c2s").
	DirectionClientToServer = "c2s"
	// DirectionServerToClient is the clientbound direction ("s2c").
	DirectionServerToClient = "s2c"
)

// Synthetic registry names used for rows that do not come from
// registries.json.
const (
	// RegistryBlocks is the block registry reported by the data generator.
	RegistryBlocks = "minecraft:block"
	// RegistryItems is the item registry reported by the data generator.
	RegistryItems = "minecraft:item"
	// RegistryCommands holds one row per root command of commands.json.
	RegistryCommands = "minecraft:command"
	// RegistryTagPrefix prefixes one synthetic registry per tag kind, for
	// example "minecraft:tag:block" for reports/tags/block/*.json.
	RegistryTagPrefix = "minecraft:tag:"
)

// defaultNamespace is used for resource locations without a namespace.
const defaultNamespace = "minecraft"

// Errors returned while reading core inputs.
var (
	// ErrMissingReport is returned when a required report file is absent.
	ErrMissingReport = errors.New("core: missing report file")
	// ErrInvalidReport is returned when a report cannot be parsed.
	ErrInvalidReport = errors.New("core: invalid report")
	// ErrInvalidConstraint is returned when a curated rule is malformed.
	ErrInvalidConstraint = errors.New("core: invalid constraint rule")
	// ErrInvalidPacketSchema is returned when a packet schema is malformed.
	ErrInvalidPacketSchema = errors.New("core: invalid packet schema")
)

// registryReport is one registry object of registries.json.
type registryReport struct {
	Default    string                         `json:"default"`
	ProtocolID int                            `json:"protocol_id"`
	Entries    map[string]registryEntryReport `json:"entries"`
}

// registryEntryReport is one entry of a registry object.
type registryEntryReport struct {
	ProtocolID int    `json:"protocol_id"`
	Default    string `json:"default"`
}

// BlockReport is one block of blocks.json: its property definitions and the
// enumerated block states with their numeric ids.
type BlockReport struct {
	Properties []BlockProperty `json:"properties"`
	States     []BlockState    `json:"states"`
}

// BlockProperty is a block state property definition.
type BlockProperty struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// BlockState is one enumerated block state.
type BlockState struct {
	ID         int               `json:"id"`
	Default    bool              `json:"default"`
	Properties map[string]string `json:"properties"`
}

// blockStateRecord is the normalised form stored in registries.block_states_json.
// Every field is always emitted so two builds of the same report produce byte
// identical JSON.
type blockStateRecord struct {
	ID         int               `json:"id"`
	Default    bool              `json:"default"`
	Properties map[string]string `json:"properties"`
}

// blockPropertyRecord is the normalised form stored in
// registries.default_properties_json for blocks.
type blockPropertyRecord struct {
	Properties map[string][]string `json:"properties"`
	Default    map[string]string   `json:"default"`
}

// commandNode is one Brigadier node of commands.json.
type commandNode struct {
	Type       string                 `json:"type"`
	Children   map[string]commandNode `json:"children"`
	Executable bool                   `json:"executable"`
	Parser     string                 `json:"parser"`
	Properties json.RawMessage        `json:"properties"`
	Redirect   json.RawMessage        `json:"redirect"`
}

// commandRecord is the normalised form stored in
// registries.default_properties_json for command rows.
type commandRecord struct {
	Executable bool              `json:"executable"`
	Parsers    map[string]string `json:"parsers"`
	Usages     []string          `json:"usages"`
}

// packetReport is the per packet metadata of packets.json.
type packetReport struct {
	ProtocolID int `json:"protocol_id"`
}

// packetRow is one flattened packet of packets.json.
type packetRow struct {
	State      string
	Direction  string
	Name       string
	ProtocolID int
}

// normalizeDirection maps the direction keys used by the data generator and by
// the protocol documentation onto the two stored values.
func normalizeDirection(key string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "clientbound", "s2c", "server_to_client":
		return DirectionServerToClient, true
	case "serverbound", "c2s", "client_to_server":
		return DirectionClientToServer, true
	default:
		return "", false
	}
}

// normalizeState lowercases a protocol state name.
func normalizeState(state string) string {
	return strings.ToLower(strings.TrimSpace(state))
}

// splitResourceLocation splits "namespace:path" into its two halves, applying
// the minecraft namespace when the identifier carries none.
func splitResourceLocation(id string) (namespace, path string) {
	ns, p, ok := strings.Cut(strings.TrimSpace(id), ":")
	if !ok {
		return defaultNamespace, strings.TrimSpace(id)
	}
	if ns == "" {
		ns = defaultNamespace
	}
	return ns, p
}

// canonicalName renders namespace:path.
func canonicalName(id string) string {
	ns, p := splitResourceLocation(id)
	return ns + ":" + p
}

// sortedKeys returns the keys of m in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// readJSONFile decodes path into v, wrapping every failure with kind.
func readJSONFile(path string, kind error, v any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrMissingReport, path)
	}
	if err != nil {
		return fmt.Errorf("core: read %q: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%w: %s: %v", kind, path, err)
	}
	return nil
}

// parseRegistries reads registries.json.
func parseRegistries(path string) (map[string]registryReport, error) {
	reports := map[string]registryReport{}
	if err := readJSONFile(path, ErrInvalidReport, &reports); err != nil {
		return nil, err
	}
	if len(reports) == 0 {
		return nil, fmt.Errorf("%w: %s has no registries", ErrInvalidReport, path)
	}
	return reports, nil
}

// parseBlocks reads blocks.json.
func parseBlocks(path string) (map[string]BlockReport, error) {
	blocks := map[string]BlockReport{}
	if err := readJSONFile(path, ErrInvalidReport, &blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

// parsePackets reads packets.json. The report is nested as
// state -> direction -> packet name -> metadata, where the direction keys are
// "clientbound" and "serverbound".
func parsePackets(path string) ([]packetRow, error) {
	var states map[string]json.RawMessage
	if err := readJSONFile(path, ErrInvalidReport, &states); err != nil {
		return nil, err
	}
	if len(states) == 0 {
		return nil, fmt.Errorf("%w: %s has no protocol states", ErrInvalidReport, path)
	}

	rows := make([]packetRow, 0, 256)
	for _, state := range sortedKeys(states) {
		var directions map[string]json.RawMessage
		if err := json.Unmarshal(states[state], &directions); err != nil {
			return nil, fmt.Errorf("%w: %s: state %q: %v", ErrInvalidReport, path, state, err)
		}
		normState := normalizeState(state)
		if normState == "" {
			return nil, fmt.Errorf("%w: %s: empty protocol state name", ErrInvalidReport, path)
		}
		for _, dirKey := range sortedKeys(directions) {
			direction, ok := normalizeDirection(dirKey)
			if !ok {
				return nil, fmt.Errorf("%w: %s: state %q: unknown direction %q", ErrInvalidReport, path, state, dirKey)
			}
			var entries map[string]packetReport
			if err := json.Unmarshal(directions[dirKey], &entries); err != nil {
				return nil, fmt.Errorf("%w: %s: %s/%s: %v", ErrInvalidReport, path, state, dirKey, err)
			}
			for _, name := range sortedKeys(entries) {
				rows = append(rows, packetRow{
					State:      normState,
					Direction:  direction,
					Name:       name,
					ProtocolID: entries[name].ProtocolID,
				})
			}
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: %s has no packets", ErrInvalidReport, path)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.State != b.State {
			return a.State < b.State
		}
		if a.Direction != b.Direction {
			return a.Direction < b.Direction
		}
		if a.ProtocolID != b.ProtocolID {
			return a.ProtocolID < b.ProtocolID
		}
		return a.Name < b.Name
	})
	return rows, nil
}

// parseCommands reads commands.json and returns one normalised record per root
// command literal.
func parseCommands(path string) (map[string]commandRecord, error) {
	var root commandNode
	if err := readJSONFile(path, ErrInvalidReport, &root); err != nil {
		return nil, err
	}
	commands := make(map[string]commandRecord, len(root.Children))
	for _, name := range sortedKeys(root.Children) {
		node := root.Children[name]
		usages := commandUsages(name, node)
		parsers := map[string]string{}
		collectCommandParsers(node, parsers)
		commands[name] = commandRecord{
			Executable: node.Executable,
			Parsers:    parsers,
			Usages:     usages,
		}
	}
	return commands, nil
}

// command usage limits keep a pathological tree from exploding the pack.
const (
	maxCommandUsageLines = 8
	maxCommandUsageDepth = 8
)

// commandUsages renders the usage lines of one root command, depth first in
// ascending child order so the output is deterministic.
func commandUsages(root string, node commandNode) []string {
	usages := make([]string, 0, maxCommandUsageLines)
	var walk func(tokens []string, n commandNode, depth int)
	walk = func(tokens []string, n commandNode, depth int) {
		if len(usages) >= maxCommandUsageLines {
			return
		}
		if depth > maxCommandUsageDepth {
			return
		}
		if n.Executable || len(n.Children) == 0 {
			if len(usages) < maxCommandUsageLines {
				usages = append(usages, strings.Join(tokens, " "))
			}
		}
		for _, child := range sortedKeys(n.Children) {
			next := n.Children[child]
			token := child
			if strings.EqualFold(next.Type, "argument") {
				token = "<" + child + ">"
			}
			walk(append(append([]string{}, tokens...), token), next, depth+1)
		}
	}
	walk([]string{root}, node, 0)
	if len(usages) == 0 {
		usages = append(usages, root)
	}
	return usages
}

// collectCommandParsers records the parser id of every argument node.
func collectCommandParsers(node commandNode, out map[string]string) {
	for _, name := range sortedKeys(node.Children) {
		child := node.Children[name]
		if strings.EqualFold(child.Type, "argument") && child.Parser != "" {
			out[name] = child.Parser
		}
		collectCommandParsers(child, out)
	}
}

// tagFile is one tag definition found under reports/tags/.
type tagFile struct {
	Kind   string
	ID     string
	Values []string
	Path   string
}

// tagEntry is one element of a tag "values" array. Mojang allows either a bare
// string or an object carrying an explicit required flag.
type tagEntry struct {
	ID       string
	Required bool
}

// parseTagValues decodes the "values" array of a tag file.
func parseTagValues(raw []json.RawMessage) ([]tagEntry, error) {
	entries := make([]tagEntry, 0, len(raw))
	for _, item := range raw {
		var id string
		if err := json.Unmarshal(item, &id); err == nil {
			if strings.TrimSpace(id) == "" {
				return nil, fmt.Errorf("empty tag value")
			}
			entries = append(entries, tagEntry{ID: id, Required: true})
			continue
		}
		var obj struct {
			ID       string `json:"id"`
			Required *bool  `json:"required"`
		}
		if err := json.Unmarshal(item, &obj); err != nil {
			return nil, err
		}
		if strings.TrimSpace(obj.ID) == "" {
			return nil, fmt.Errorf("tag value object without id")
		}
		required := true
		if obj.Required != nil {
			required = *obj.Required
		}
		entries = append(entries, tagEntry{ID: obj.ID, Required: required})
	}
	return entries, nil
}

// parseTags walks reports/tags/<kind>/... and returns every tag file found.
// A file at reports/tags/block/minecraft/stone.json describes the tag
// minecraft:stone of kind "block"; a file at reports/tags/block/stone.json is
// treated as minecraft:stone as well.
func parseTags(dir string) ([]tagFile, error) {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("core: stat %q: %w", dir, err)
	}

	tags := make([]tagFile, 0, 64)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		segments := strings.Split(filepath.ToSlash(rel), "/")
		if len(segments) < 2 {
			return fmt.Errorf("%w: %s: tag files must live in a kind directory", ErrInvalidReport, path)
		}
		kind := segments[0]
		nameSegments := segments[1:]
		namespace := defaultNamespace
		if len(nameSegments) > 1 {
			namespace = nameSegments[0]
			nameSegments = nameSegments[1:]
		}
		name := strings.TrimSuffix(strings.Join(nameSegments, "/"), ".json")

		var payload struct {
			Replace bool              `json:"replace"`
			Values  []json.RawMessage `json:"values"`
		}
		if err := readJSONFile(path, ErrInvalidReport, &payload); err != nil {
			return err
		}
		entries, err := parseTagValues(payload.Values)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrInvalidReport, path, err)
		}
		values := make([]string, 0, len(entries))
		for _, e := range entries {
			values = append(values, e.ID)
		}
		sort.Strings(values)
		tags = append(tags, tagFile{
			Kind:   kind,
			ID:     namespace + ":" + name,
			Values: values,
			Path:   filepath.ToSlash(rel),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Kind != tags[j].Kind {
			return tags[i].Kind < tags[j].Kind
		}
		return tags[i].ID < tags[j].ID
	})
	return tags, nil
}

// normalizedBlockStates renders the block states of one block in a stable
// order.
func normalizedBlockStates(block BlockReport) (string, error) {
	records := make([]blockStateRecord, 0, len(block.States))
	for _, state := range block.States {
		props := state.Properties
		if props == nil {
			props = map[string]string{}
		}
		records = append(records, blockStateRecord{ID: state.ID, Default: state.Default, Properties: props})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	data, err := json.Marshal(records)
	if err != nil {
		return "", fmt.Errorf("core: encode block states: %w", err)
	}
	return string(data), nil
}

// normalizedBlockProperties renders the property definitions and the default
// property values of one block.
func normalizedBlockProperties(block BlockReport) (string, error) {
	record := blockPropertyRecord{
		Properties: make(map[string][]string, len(block.Properties)),
		Default:    map[string]string{},
	}
	for _, prop := range block.Properties {
		values := append([]string{}, prop.Values...)
		sort.Strings(values)
		record.Properties[prop.Name] = values
	}
	for _, state := range block.States {
		if !state.Default {
			continue
		}
		for k, v := range state.Properties {
			record.Default[k] = v
		}
		break
	}
	if len(record.Default) == 0 && len(block.States) > 0 {
		for k, v := range block.States[0].Properties {
			record.Default[k] = v
		}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("core: encode block properties: %w", err)
	}
	return string(data), nil
}

// blockSummary renders the short human readable summary of a block row.
func blockSummary(key string, block BlockReport) string {
	states := len(block.States)
	props := make([]string, 0, len(block.Properties))
	for _, prop := range block.Properties {
		props = append(props, prop.Name)
	}
	sort.Strings(props)
	switch {
	case states == 0 && len(props) == 0:
		return key + " block with no enumerated states"
	case len(props) == 0:
		return fmt.Sprintf("%s block with %d block state(s)", key, states)
	default:
		return fmt.Sprintf("%s block with %d block state(s) and properties %s", key, states, strings.Join(props, ", "))
	}
}

// commandSummary renders the summary of a command row from its usage lines.
func commandSummary(name string, record commandRecord) string {
	return fmt.Sprintf("command /%s: %s", name, strings.Join(record.Usages, " | "))
}

// tagSummary renders the summary of a tag row.
func tagSummary(id, kind string, values []string) string {
	return fmt.Sprintf("tag %s of kind %s with %d value(s)", id, kind, len(values))
}

// normalizePacketName returns the canonical resource location of a packet name
// as it appears in packets.json.
func normalizePacketName(name string) (namespace, path, canonical string) {
	namespace, path = splitResourceLocation(name)
	return namespace, path, namespace + ":" + path
}

// directionLabel renders a direction for human readable summaries.
func directionLabel(direction string) string {
	switch direction {
	case DirectionClientToServer:
		return "serverbound"
	case DirectionServerToClient:
		return "clientbound"
	default:
		return direction
	}
}
