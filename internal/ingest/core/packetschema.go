package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PacketFieldSchema describes one field of a packet payload.
type PacketFieldSchema struct {
	Name     string              `json:"name"`
	Type     string              `json:"type"`
	Optional bool                `json:"optional,omitempty"`
	Notes    string              `json:"notes,omitempty"`
	Fields   []PacketFieldSchema `json:"fields,omitempty"`
}

// PacketSchema describes the exact field layout of one protocol packet.
type PacketSchema struct {
	State     string              `json:"state,omitempty"`
	Direction string              `json:"direction,omitempty"`
	Summary   string              `json:"summary,omitempty"`
	Fields    []PacketFieldSchema `json:"fields"`
}

// PacketSchemaFile is the on disk envelope of one packet schema document.
//
// Packets are keyed by "<state>/<direction>/<name>" (for example
// "play/s2c/give_item"). A key without a state or direction prefix is treated
// as a packet name that applies to every state and direction it appears in.
type PacketSchemaFile struct {
	SchemaVersion    int                     `json:"schema_version"`
	MinecraftVersion string                  `json:"minecraft_version,omitempty"`
	Source           string                  `json:"source,omitempty"`
	SourceURL        string                  `json:"source_url,omitempty"`
	License          string                  `json:"license,omitempty"`
	Packets          map[string]PacketSchema `json:"packets"`
}

// packetSchemaKey identifies one packet layout.
type packetSchemaKey struct {
	State     string
	Direction string
	Name      string
}

// PacketSchemaSet is the flattened lookup of every loaded packet schema.
type PacketSchemaSet struct {
	byKey  map[packetSchemaKey]PacketSchema
	byName map[string]PacketSchema
}

// LoadPacketSchemas reads the optional packet schema documents. Every path may
// be a single *.json file or a directory whose *.json files are loaded in
// ascending name order. An empty path list yields an empty schema set.
func LoadPacketSchemas(paths ...string) (*PacketSchemaSet, error) {
	files := make([]string, 0, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("core: stat packet schema %q: %w", path, err)
		}
		if !info.IsDir() {
			files = append(files, path)
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, fmt.Errorf("core: read packet schema directory %q: %w", path, err)
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			names = append(names, entry.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			files = append(files, filepath.Join(path, name))
		}
	}
	set := &PacketSchemaSet{
		byKey:  map[packetSchemaKey]PacketSchema{},
		byName: map[string]PacketSchema{},
	}
	if len(files) == 0 {
		return set, nil
	}
	sort.Strings(files)
	for _, file := range files {
		if err := set.load(file); err != nil {
			return nil, err
		}
	}
	return set, nil
}

// load parses and registers one packet schema document.
func (s *PacketSchemaSet) load(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("core: read packet schema %q: %w", path, err)
	}
	var file PacketSchemaFile
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrInvalidPacketSchema, path, err)
	}
	if file.SchemaVersion != 1 {
		return fmt.Errorf("%w: %s: unsupported schema_version %d", ErrInvalidPacketSchema, path, file.SchemaVersion)
	}
	if len(file.Packets) == 0 {
		return fmt.Errorf("%w: %s: no packets", ErrInvalidPacketSchema, path)
	}

	for _, key := range sortedKeys(file.Packets) {
		spec := file.Packets[key]
		if err := validatePacketFields(path, key, spec.Fields); err != nil {
			return err
		}
		state, direction, name, err := parsePacketSchemaKey(path, key, spec)
		if err != nil {
			return err
		}
		if state == "" || direction == "" {
			if _, dup := s.byName[name]; dup {
				return fmt.Errorf("%w: %s: duplicate packet schema for %q", ErrInvalidPacketSchema, path, name)
			}
			s.byName[name] = spec
			continue
		}
		full := packetSchemaKey{State: state, Direction: direction, Name: name}
		if _, dup := s.byKey[full]; dup {
			return fmt.Errorf("%w: %s: duplicate packet schema for %s/%s/%s",
				ErrInvalidPacketSchema, path, state, direction, name)
		}
		s.byKey[full] = spec
	}
	return nil
}

// parsePacketSchemaKey splits a "<state>/<direction>/<name>" key and applies
// the explicit state and direction fields of the schema when present.
func parsePacketSchemaKey(path, key string, spec PacketSchema) (state, direction, name string, err error) {
	parts := strings.Split(key, "/")
	name = key
	if len(parts) == 3 {
		state = normalizeState(parts[0])
		dir, ok := normalizeDirection(parts[1])
		if !ok {
			return "", "", "", fmt.Errorf("%w: %s: key %q has unknown direction %q",
				ErrInvalidPacketSchema, path, key, parts[1])
		}
		direction = dir
		name = parts[2]
	} else if len(parts) > 3 {
		return "", "", "", fmt.Errorf("%w: %s: key %q has too many segments", ErrInvalidPacketSchema, path, key)
	}
	if strings.TrimSpace(spec.State) != "" {
		state = normalizeState(spec.State)
	}
	if strings.TrimSpace(spec.Direction) != "" {
		dir, ok := normalizeDirection(spec.Direction)
		if !ok {
			return "", "", "", fmt.Errorf("%w: %s: packet %q has unknown direction %q",
				ErrInvalidPacketSchema, path, key, spec.Direction)
		}
		direction = dir
	}
	if strings.TrimSpace(name) == "" {
		return "", "", "", fmt.Errorf("%w: %s: empty packet name", ErrInvalidPacketSchema, path)
	}
	return state, direction, canonicalName(name), nil
}

// validatePacketFields checks that every field carries a name and a type and
// that names are unique inside one level.
func validatePacketFields(path, packet string, fields []PacketFieldSchema) error {
	if len(fields) == 0 {
		return fmt.Errorf("%w: %s: packet %q has no fields", ErrInvalidPacketSchema, path, packet)
	}
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		name := strings.TrimSpace(field.Name)
		if name == "" {
			return fmt.Errorf("%w: %s: packet %q has a field without a name", ErrInvalidPacketSchema, path, packet)
		}
		if strings.TrimSpace(field.Type) == "" {
			return fmt.Errorf("%w: %s: packet %q field %q has no type", ErrInvalidPacketSchema, path, packet, name)
		}
		if _, dup := seen[name]; dup {
			return fmt.Errorf("%w: %s: packet %q has duplicate field %q", ErrInvalidPacketSchema, path, packet, name)
		}
		seen[name] = struct{}{}
		if len(field.Fields) > 0 {
			if err := validatePacketFields(path, packet+"."+name, field.Fields); err != nil {
				return err
			}
		}
	}
	return nil
}

// Lookup resolves the schema of one packet. A state and direction specific
// entry wins over a name only entry.
func (s *PacketSchemaSet) Lookup(state, direction, canonical string) (PacketSchema, bool) {
	if s == nil {
		return PacketSchema{}, false
	}
	if spec, ok := s.byKey[packetSchemaKey{State: state, Direction: direction, Name: canonical}]; ok {
		return spec, true
	}
	spec, ok := s.byName[canonical]
	return spec, ok
}
