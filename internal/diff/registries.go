package diff

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
)

// blockState mirrors one entry of registries.block_states_json.
type blockState struct {
	ID         int               `json:"id"`
	Default    bool              `json:"default"`
	Properties map[string]string `json:"properties"`
}

// blockPropertySet mirrors registries.default_properties_json for blocks: the
// allowed values of every property plus the default value of each of them.
type blockPropertySet struct {
	Properties map[string][]string `json:"properties"`
	Default    map[string]string   `json:"default"`
}

// registryRecord is one registries row reduced to the columns the diff needs.
// The JSON columns are decoded lazily so an unchanged entry costs no decoding.
type registryRecord struct {
	registry       string
	key            string
	numericID      int
	protocolID     int
	propertiesJSON string
	statesJSON     string
	properties     map[string][]string
	defaults       map[string]string
	states         []blockState
	decoded        bool
}

// decode parses both JSON columns at most once per record.
func (r *registryRecord) decode() (map[string][]string, map[string]string, []blockState) {
	if !r.decoded {
		r.properties, r.defaults = parseBlockProperties(r.propertiesJSON)
		r.states = parseBlockStates(r.statesJSON)
		r.decoded = true
	}
	return r.properties, r.defaults, r.states
}

// fullKey is the identity of a registry entry across versions.
func (r registryRecord) fullKey() string { return r.registry + "/" + r.key }

// stateSignature renders the properties of one block state in a stable order so
// two states can be compared regardless of their numeric id.
func stateSignature(state blockState) string {
	if len(state.Properties) == 0 {
		return "(no properties)"
	}
	names := make([]string, 0, len(state.Properties))
	for name := range state.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+state.Properties[name])
	}
	return strings.Join(parts, ",")
}

// propertySignature renders the allowed values of one block property.
func propertySignature(values []string) string {
	if len(values) == 0 {
		return "(none)"
	}
	sorted := make([]string, len(values))
	copy(sorted, values)
	sort.Strings(sorted)
	return strings.Join(sorted, "|")
}

// parseBlockStates decodes registries.block_states_json. A malformed or empty
// document yields no states, which leaves the property comparison in charge.
func parseBlockStates(raw string) []blockState {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return nil
	}
	var states []blockState
	if err := json.Unmarshal([]byte(trimmed), &states); err != nil {
		return nil
	}
	return states
}

// parseBlockProperties decodes registries.default_properties_json. A malformed
// or empty document yields empty maps.
func parseBlockProperties(raw string) (map[string][]string, map[string]string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return nil, nil
	}
	var set blockPropertySet
	if err := json.Unmarshal([]byte(trimmed), &set); err != nil {
		return nil, nil
	}
	return set.Properties, set.Default
}

// loadRegistries reads every registry entry of one pack, scoped to its version
// when the pack carries metadata.
func loadRegistries(ctx context.Context, d *db.DB, version string) ([]registryRecord, error) {
	where, args := versionFilter("minecraft_version", version)
	stmt := `SELECT registry, key, numeric_id, protocol_id, default_properties_json, block_states_json
FROM registries` + where + ` ORDER BY registry, key`
	rows, err := d.SQL().QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("diff: read registries: %w", err)
	}
	defer rows.Close()

	out := make([]registryRecord, 0, 256)
	for rows.Next() {
		var record registryRecord
		if err := rows.Scan(&record.registry, &record.key, &record.numericID, &record.protocolID,
			&record.propertiesJSON, &record.statesJSON); err != nil {
			return nil, fmt.Errorf("diff: scan registry entry: %w", err)
		}
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("diff: read registries: %w", err)
	}
	return out, nil
}

// diffRegistries compares the registry entries of both packs.
//
// Breaking rules: a removed entry, a moved protocol id, a removed block
// property, a block property whose allowed values changed (a type change) and
// removed block states. Added entries, added states, added properties and a
// moved numeric id are reported but not breaking.
func diffRegistries(ctx context.Context, from, to *db.DB, fromVersion, toVersion string) (*TopicReport, int, error) {
	report := newTopicReport(TopicRegistries)

	fromRows, err := loadRegistries(ctx, from, fromVersion)
	if err != nil {
		return nil, 0, err
	}
	toRows, err := loadRegistries(ctx, to, toVersion)
	if err != nil {
		return nil, 0, err
	}

	fromByKey := make(map[string]registryRecord, len(fromRows))
	for _, r := range fromRows {
		if _, exists := fromByKey[r.fullKey()]; !exists {
			fromByKey[r.fullKey()] = r
		}
	}
	toByKey := make(map[string]registryRecord, len(toRows))
	for _, r := range toRows {
		if _, exists := toByKey[r.fullKey()]; !exists {
			toByKey[r.fullKey()] = r
		}
	}

	unchanged := 0
	for i := range toRows {
		next := &toRows[i]
		previous, ok := fromByKey[next.fullKey()]
		if !ok {
			report.add(addedRegistryEntry(*next))
			continue
		}
		change, changed := compareRegistryEntries(&previous, next)
		if !changed {
			unchanged++
			continue
		}
		report.add(change)
	}
	for _, previous := range fromRows {
		if _, ok := toByKey[previous.fullKey()]; !ok {
			report.add(removedRegistryEntry(previous))
		}
	}
	return report, unchanged, nil
}

// addedRegistryEntry builds the change for a registry entry that only exists in
// the newer pack.
func addedRegistryEntry(r registryRecord) Change {
	return Change{
		Topic: TopicRegistries,
		Kind:  KindAdded,
		Key:   r.fullKey(),
		Name:  r.key,
		Details: []Detail{
			{Field: "registry", After: r.registry},
			{Field: "protocol_id", After: strconv.Itoa(r.protocolID)},
			{Field: "numeric_id", After: strconv.Itoa(r.numericID)},
		},
	}
}

// removedRegistryEntry builds the change for a registry entry that disappeared.
// Losing an entry always breaks code that resolves it by key or id.
func removedRegistryEntry(r registryRecord) Change {
	return Change{
		Topic:    TopicRegistries,
		Kind:     KindRemoved,
		Key:      r.fullKey(),
		Name:     r.key,
		Breaking: true,
		Reason:   "registry entry removed",
		Details: []Detail{
			{Field: "registry", Before: r.registry},
			{Field: "protocol_id", Before: strconv.Itoa(r.protocolID)},
			{Field: "numeric_id", Before: strconv.Itoa(r.numericID)},
		},
	}
}

// sameRegistryEntry reports whether two entries are identical without decoding
// their JSON columns.
func sameRegistryEntry(from, to *registryRecord) bool {
	return from.protocolID == to.protocolID &&
		from.numericID == to.numericID &&
		from.propertiesJSON == to.propertiesJSON &&
		from.statesJSON == to.statesJSON
}

// compareRegistryEntries reports every difference of one registry entry that
// exists in both packs.
func compareRegistryEntries(from, to *registryRecord) (Change, bool) {
	if sameRegistryEntry(from, to) {
		return Change{}, false
	}

	change := Change{
		Topic: TopicRegistries,
		Kind:  KindChanged,
		Key:   to.fullKey(),
		Name:  to.key,
	}
	var reasons []string
	detail := func(d Detail, breaking bool, reason string) {
		change.Details = append(change.Details, d)
		if breaking {
			change.Breaking = true
			reasons = append(reasons, reason)
		}
	}

	if from.protocolID != to.protocolID {
		detail(Detail{Field: "protocol_id",
			Before: strconv.Itoa(from.protocolID), After: strconv.Itoa(to.protocolID)},
			true, fmt.Sprintf("protocol id changed %d -> %d", from.protocolID, to.protocolID))
	}
	if from.numericID != to.numericID {
		detail(Detail{Field: "numeric_id",
			Before: strconv.Itoa(from.numericID), After: strconv.Itoa(to.numericID)},
			false, "")
	}

	diffBlockProperties(from, to, detail)
	diffBlockStates(from, to, detail)

	if len(change.Details) == 0 {
		return Change{}, false
	}
	change.Reason = joinReasons(reasons)
	return change, true
}

// diffBlockProperties compares the declared properties of a registry entry. A
// removed property or a property whose allowed values changed is a type change
// and therefore breaking.
func diffBlockProperties(from, to *registryRecord, detail func(Detail, bool, string)) {
	fromProperties, fromDefaults, _ := from.decode()
	toProperties, toDefaults, _ := to.decode()

	for _, name := range sortedPropertyNames(fromProperties) {
		values := fromProperties[name]
		next, ok := toProperties[name]
		if !ok {
			detail(Detail{Field: "property:" + name, Before: propertySignature(values), After: "(removed)",
				Note: "block property removed"}, true, "block property removed: "+name)
			continue
		}
		if propertySignature(values) != propertySignature(next) {
			detail(Detail{Field: "property:" + name, Before: propertySignature(values), After: propertySignature(next),
				Note: "block property values changed"}, true, "block property type changed: "+name)
		}
	}
	for _, name := range sortedPropertyNames(toProperties) {
		if _, ok := fromProperties[name]; ok {
			continue
		}
		detail(Detail{Field: "property:" + name, After: propertySignature(toProperties[name]),
			Note: "block property added"}, false, "")
	}

	// A default value that moved between two still valid values is not
	// breaking, but it does change the block that is placed by default.
	for _, name := range sortedPropertyNames(toProperties) {
		previousDefault, hadDefault := fromDefaults[name]
		nextDefault, hasDefault := toDefaults[name]
		if !hadDefault && !hasDefault {
			continue
		}
		if hadDefault && hasDefault && previousDefault == nextDefault {
			continue
		}
		detail(Detail{Field: "default:" + name, Before: previousDefault, After: nextDefault,
			Note: "block default value changed"}, false, "")
	}
}

// sortedPropertyNames returns the property names of a block in a stable order.
func sortedPropertyNames(properties map[string][]string) []string {
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// diffBlockStates compares the enumerated block states of a registry entry by
// their properties, so a renumbering alone is not reported as a state change.
func diffBlockStates(from, to *registryRecord, detail func(Detail, bool, string)) {
	_, _, fromStates := from.decode()
	_, _, toStates := to.decode()
	if len(fromStates) == 0 && len(toStates) == 0 {
		return
	}

	fromIndex := make(map[string]blockState, len(fromStates))
	for _, state := range fromStates {
		if _, exists := fromIndex[stateSignature(state)]; !exists {
			fromIndex[stateSignature(state)] = state
		}
	}
	toIndex := make(map[string]blockState, len(toStates))
	for _, state := range toStates {
		if _, exists := toIndex[stateSignature(state)]; !exists {
			toIndex[stateSignature(state)] = state
		}
	}

	removed := make([]string, 0)
	for _, state := range fromStates {
		signature := stateSignature(state)
		if _, ok := toIndex[signature]; !ok {
			removed = appendUnique(removed, signature)
		}
	}
	if len(removed) > 0 {
		sort.Strings(removed)
		detail(Detail{Field: "block_states", Before: strconv.Itoa(len(fromIndex)),
			After: strconv.Itoa(len(toIndex)),
			Note:  fmt.Sprintf("%d block state(s) removed: %s", len(removed), sampleSignatures(removed))},
			true, fmt.Sprintf("%d block state(s) removed", len(removed)))
	}

	added := make([]string, 0)
	for _, state := range toStates {
		signature := stateSignature(state)
		if _, ok := fromIndex[signature]; !ok {
			added = appendUnique(added, signature)
		}
	}
	if len(added) > 0 {
		sort.Strings(added)
		detail(Detail{Field: "block_states", After: strconv.Itoa(len(toIndex)),
			Note: fmt.Sprintf("%d block state(s) added: %s", len(added), sampleSignatures(added))},
			false, "")
	}

	fromDefault, fromHas := defaultStateSignature(fromStates)
	toDefault, toHas := defaultStateSignature(toStates)
	if fromHas && toHas && fromDefault != toDefault {
		detail(Detail{Field: "default_state", Before: fromDefault, After: toDefault,
			Note: "default block state changed"}, false, "")
	}
}

// appendUnique appends value unless it is already present.
func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

// sampleSignatures renders at most three state signatures so a report never
// grows with the size of a block state table.
func sampleSignatures(signatures []string) string {
	const maxSamples = 3
	if len(signatures) <= maxSamples {
		return strings.Join(signatures, " ; ")
	}
	return strings.Join(signatures[:maxSamples], " ; ") + fmt.Sprintf(" ; ... (+%d more)", len(signatures)-maxSamples)
}

// defaultStateSignature returns the signature of the default block state.
func defaultStateSignature(states []blockState) (string, bool) {
	for _, state := range states {
		if state.Default {
			return stateSignature(state), true
		}
	}
	return "", false
}
