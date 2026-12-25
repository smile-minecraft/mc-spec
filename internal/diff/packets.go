package diff

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
)

// packetField mirrors one entry of packets.fields_json. The layout is the same
// one the core pack writer stores, so nested payload fields survive the diff.
type packetField struct {
	Name     string        `json:"name"`
	Type     string        `json:"type"`
	Optional bool          `json:"optional,omitempty"`
	Notes    string        `json:"notes,omitempty"`
	Fields   []packetField `json:"fields,omitempty"`
}

// typeSignature renders the complete type of a field including its nested
// fields, so two layouts can be compared with a single string comparison.
func (f packetField) typeSignature() string {
	if len(f.Fields) == 0 {
		return f.Type
	}
	parts := make([]string, 0, len(f.Fields))
	for _, child := range f.Fields {
		parts = append(parts, child.Name+":"+child.typeSignature())
	}
	return f.Type + "{" + strings.Join(parts, ",") + "}"
}

// packetRecord is one packets row reduced to the columns the diff needs. The
// field layout is decoded lazily so an unchanged packet costs no JSON decoding
// at all.
type packetRecord struct {
	packetID        int
	name            string
	canonical       string
	direction       string
	state           string
	protocolVersion int
	fieldCount      int
	fieldsJSON      string
	fields          []packetField
	decoded         bool
}

// decodeFields parses fields_json at most once per record.
func (p *packetRecord) decodeFields() []packetField {
	if !p.decoded {
		p.fields = parsePacketFields(p.fieldsJSON)
		p.decoded = true
	}
	return p.fields
}

// displayName returns the canonical name when the pack stored one.
func (p packetRecord) displayName() string {
	if p.canonical != "" {
		return p.canonical
	}
	return p.name
}

// fullKey is the identity of a packet inside one version.
func (p packetRecord) fullKey() string {
	return p.state + "/" + p.direction + "/" + p.displayName()
}

// nameKey is the cross version identity: the packet name alone. It lets a
// packet that changed state or direction be reported as a breaking change
// instead of as an unrelated removal plus addition.
func (p packetRecord) nameKey() string { return p.displayName() }

// formatPacketID renders a packet id in both the hex form used by the protocol
// and its decimal value.
func formatPacketID(id int) string {
	return fmt.Sprintf("0x%02X (%d)", id, id)
}

// parsePacketFields decodes packets.fields_json. A malformed or empty document
// yields no fields, which makes the caller fall back to the field count.
func parsePacketFields(raw string) []packetField {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return nil
	}
	var fields []packetField
	if err := json.Unmarshal([]byte(trimmed), &fields); err != nil {
		return nil
	}
	return fields
}

// loadPackets reads every packet of one pack, scoped to its version when the
// pack carries metadata.
func loadPackets(ctx context.Context, d *db.DB, version string) ([]packetRecord, error) {
	where, args := versionFilter("minecraft_version", version)
	stmt := `SELECT packet_id, name, canonical_name, direction, state, protocol_version, field_count, fields_json
FROM packets` + where + ` ORDER BY state, direction, packet_id`
	rows, err := d.SQL().QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("diff: read packets: %w", err)
	}
	defer rows.Close()

	out := make([]packetRecord, 0, 128)
	for rows.Next() {
		var record packetRecord
		if err := rows.Scan(&record.packetID, &record.name, &record.canonical, &record.direction,
			&record.state, &record.protocolVersion, &record.fieldCount, &record.fieldsJSON); err != nil {
			return nil, fmt.Errorf("diff: scan packet: %w", err)
		}
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("diff: read packets: %w", err)
	}
	return out, nil
}

// diffPackets compares the packets of both packs.
//
// Breaking rules: a removed packet, a moved packet id, a flipped state or
// direction, a removed required field, a required field that appeared out of
// nowhere, a changed field type and an optional field that became required.
// Added optional fields, relaxed fields and a shrinking field count without a
// field layout are reported but not breaking. The protocol version of a packet
// is version wide metadata and is therefore not part of the structural diff.
func diffPackets(ctx context.Context, from, to *db.DB, fromVersion, toVersion string) (*TopicReport, int, error) {
	report := newTopicReport(TopicPackets)

	fromRows, err := loadPackets(ctx, from, fromVersion)
	if err != nil {
		return nil, 0, err
	}
	toRows, err := loadPackets(ctx, to, toVersion)
	if err != nil {
		return nil, 0, err
	}

	usedFrom := make([]bool, len(fromRows))
	usedTo := make([]bool, len(toRows))
	pairs := make([][2]int, 0, len(toRows))

	// Pass 1: identical identity (state, direction, name).
	fromByFull := make(map[string]int, len(fromRows))
	for i, p := range fromRows {
		if _, exists := fromByFull[p.fullKey()]; !exists {
			fromByFull[p.fullKey()] = i
		}
	}
	for ti, t := range toRows {
		if fi, ok := fromByFull[t.fullKey()]; ok && !usedFrom[fi] {
			usedFrom[fi] = true
			usedTo[ti] = true
			pairs = append(pairs, [2]int{fi, ti})
		}
	}

	// Pass 2: the same name in another state or direction.
	fromByName := make(map[string][]int, len(fromRows))
	for i, p := range fromRows {
		if !usedFrom[i] {
			fromByName[p.nameKey()] = append(fromByName[p.nameKey()], i)
		}
	}
	for ti, t := range toRows {
		if usedTo[ti] {
			continue
		}
		candidates := fromByName[t.nameKey()]
		if len(candidates) == 0 {
			continue
		}
		fi := candidates[0]
		fromByName[t.nameKey()] = candidates[1:]
		usedFrom[fi] = true
		usedTo[ti] = true
		pairs = append(pairs, [2]int{fi, ti})
	}

	unchanged := 0
	for _, pair := range pairs {
		change, changed := comparePackets(&fromRows[pair[0]], &toRows[pair[1]])
		if !changed {
			unchanged++
			continue
		}
		report.add(change)
	}
	for ti, t := range toRows {
		if !usedTo[ti] {
			report.add(addedPacket(t))
		}
	}
	for fi, f := range fromRows {
		if !usedFrom[fi] {
			report.add(removedPacket(f))
		}
	}
	return report, unchanged, nil
}

// addedPacket builds the change for a packet that only exists in the newer
// pack. A brand new packet never breaks existing code.
func addedPacket(p packetRecord) Change {
	return Change{
		Topic: TopicPackets,
		Kind:  KindAdded,
		Key:   p.fullKey(),
		Name:  p.displayName(),
		Details: []Detail{
			{Field: "packet_id", After: formatPacketID(p.packetID)},
			{Field: "state", After: p.state},
			{Field: "direction", After: p.direction},
			{Field: "field_count", After: strconv.Itoa(p.fieldCount)},
		},
	}
}

// removedPacket builds the change for a packet that disappeared. Losing a
// packet always breaks every implementation of the protocol.
func removedPacket(p packetRecord) Change {
	return Change{
		Topic:    TopicPackets,
		Kind:     KindRemoved,
		Key:      p.fullKey(),
		Name:     p.displayName(),
		Breaking: true,
		Reason:   "packet removed",
		Details: []Detail{
			{Field: "packet_id", Before: formatPacketID(p.packetID)},
			{Field: "state", Before: p.state},
			{Field: "direction", Before: p.direction},
			{Field: "field_count", Before: strconv.Itoa(p.fieldCount)},
		},
	}
}

// samePacketLayout reports whether two records are structurally identical
// without decoding their field layout.
func samePacketLayout(from, to *packetRecord) bool {
	return from.state == to.state &&
		from.direction == to.direction &&
		from.packetID == to.packetID &&
		from.fieldCount == to.fieldCount &&
		from.fieldsJSON == to.fieldsJSON
}

// comparePackets reports every difference of one packet that exists in both
// packs. The second result is false when the two records are identical.
func comparePackets(from, to *packetRecord) (Change, bool) {
	if samePacketLayout(from, to) {
		return Change{}, false
	}

	change := Change{
		Topic: TopicPackets,
		Kind:  KindChanged,
		Key:   to.fullKey(),
		Name:  to.displayName(),
	}
	var reasons []string
	detail := func(d Detail, breaking bool, reason string) {
		change.Details = append(change.Details, d)
		if breaking {
			change.Breaking = true
			reasons = append(reasons, reason)
		}
	}

	if from.state != to.state {
		detail(Detail{Field: "state", Before: from.state, After: to.state, Note: "packet state changed"},
			true, "state changed "+from.state+" -> "+to.state)
	}
	if from.direction != to.direction {
		detail(Detail{Field: "direction", Before: from.direction, After: to.direction, Note: "packet direction changed"},
			true, "direction changed "+from.direction+" -> "+to.direction)
	}
	if from.packetID != to.packetID {
		detail(Detail{Field: "packet_id", Before: formatPacketID(from.packetID), After: formatPacketID(to.packetID)},
			true, "packet id changed "+formatPacketID(from.packetID)+" -> "+formatPacketID(to.packetID))
	}

	diffPacketFields(from, to, detail)

	if len(change.Details) == 0 {
		return Change{}, false
	}
	change.Reason = joinReasons(reasons)
	return change, true
}

// indexFields maps the fields of a packet by name, keeping the first entry of
// a duplicated name so the result stays deterministic.
func indexFields(fields []packetField) map[string]packetField {
	index := make(map[string]packetField, len(fields))
	for _, f := range fields {
		if _, exists := index[f.Name]; !exists {
			index[f.Name] = f
		}
	}
	return index
}

// diffPacketFields compares the payload layout of two packets. When neither
// pack carries a field layout the field count is compared instead.
func diffPacketFields(from, to *packetRecord, detail func(Detail, bool, string)) {
	fromFields := from.decodeFields()
	toFields := to.decodeFields()

	if len(fromFields) == 0 && len(toFields) == 0 {
		if from.fieldCount == to.fieldCount {
			return
		}
		breaking := to.fieldCount < from.fieldCount
		reason := ""
		if breaking {
			reason = fmt.Sprintf("field count dropped %d -> %d", from.fieldCount, to.fieldCount)
		}
		detail(Detail{Field: "field_count",
			Before: strconv.Itoa(from.fieldCount), After: strconv.Itoa(to.fieldCount),
			Note: "field layout not available"}, breaking, reason)
		return
	}

	toIndex := indexFields(toFields)
	fromIndex := indexFields(fromFields)

	for _, f := range fromFields {
		next, ok := toIndex[f.Name]
		if !ok {
			if f.Optional {
				detail(Detail{Field: "field:" + f.Name, Before: f.typeSignature(), After: "(removed)",
					Note: "optional field removed"}, false, "")
				continue
			}
			detail(Detail{Field: "field:" + f.Name, Before: f.typeSignature(), After: "(removed)",
				Note: "required field removed"}, true, "required field removed: "+f.Name)
			continue
		}
		if f.typeSignature() != next.typeSignature() {
			detail(Detail{Field: "field:" + f.Name, Before: f.typeSignature(), After: next.typeSignature(),
				Note: "field type changed"}, true, "field type changed: "+f.Name)
			continue
		}
		if f.Optional == next.Optional {
			continue
		}
		if next.Optional {
			detail(Detail{Field: "field:" + f.Name, Before: "required", After: "optional",
				Note: "field became optional"}, false, "")
			continue
		}
		detail(Detail{Field: "field:" + f.Name, Before: "optional", After: "required",
			Note: "field became required"}, true, "field became required: "+f.Name)
	}

	for _, f := range toFields {
		if _, ok := fromIndex[f.Name]; ok {
			continue
		}
		if f.Optional {
			detail(Detail{Field: "field:" + f.Name, After: f.typeSignature(), Note: "optional field added"}, false, "")
			continue
		}
		detail(Detail{Field: "field:" + f.Name, After: f.typeSignature(), Note: "required field added"},
			true, "required field added: "+f.Name)
	}
}
