package vanilla

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ErrInvalidMappings is returned when a mapping file carries no class entry.
var ErrInvalidMappings = errors.New("vanilla: mapping file contains no classes")

// Mapping is one official <-> obfuscated name pair. Official is the readable
// name Mojang publishes, Obfuscated is the name the shipped jar uses.
type Mapping struct {
	Official   string `json:"official"`
	Obfuscated string `json:"obfuscated"`
	Name       string `json:"name,omitempty"`
}

// ClassMapping is one class of a ProGuard mapping file together with its
// members.
type ClassMapping struct {
	Official   string    `json:"official"`
	Obfuscated string    `json:"obfuscated"`
	Fields     []Mapping `json:"fields,omitempty"`
	Methods    []Mapping `json:"methods,omitempty"`
}

// MappingSet is a parsed ProGuard mapping file with lookups in both directions.
type MappingSet struct {
	classes      []ClassMapping
	byOfficial   map[string]int
	byObfuscated map[string]int
	methods      map[string]string
	fields       map[string]string
}

// ProGuard member lines can carry a leading line range ("1:5:void tick()") and a
// trailing one ("void tick():1:5").
var (
	lineNumberPrefix = regexp.MustCompile(`^(?:\d+:\d+:)+`)
	lineNumberSuffix = regexp.MustCompile(`(?::\d+)+$`)
)

// ParseMappings decodes a ProGuard mapping file as published by Mojang in
// server_mappings.txt: "official.Name -> obf:" for classes and
// "    type name -> obf" for members.
func ParseMappings(data []byte) (*MappingSet, error) {
	set := &MappingSet{
		classes:      make([]ClassMapping, 0, 256),
		byOfficial:   make(map[string]int, 256),
		byObfuscated: make(map[string]int, 256),
		methods:      make(map[string]string, 1024),
		fields:       make(map[string]string, 1024),
	}

	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	current := -1
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		arrow := strings.LastIndex(trimmed, " -> ")
		if arrow < 0 {
			continue
		}
		left := strings.TrimSpace(trimmed[:arrow])
		right := strings.TrimSpace(trimmed[arrow+len(" -> "):])
		right = strings.TrimSuffix(right, ":")
		if left == "" || right == "" {
			continue
		}

		indented := len(line) > 0 && (line[0] == ' ' || line[0] == '\t')
		if !indented {
			set.classes = append(set.classes, ClassMapping{Official: left, Obfuscated: right})
			current = len(set.classes) - 1
			set.byOfficial[left] = current
			if _, exists := set.byObfuscated[right]; !exists {
				set.byObfuscated[right] = current
			}
			continue
		}
		if current < 0 {
			continue
		}

		member := strings.TrimSpace(lineNumberSuffix.ReplaceAllString(
			strings.TrimSpace(lineNumberPrefix.ReplaceAllString(left, "")), ""))
		if member == "" {
			continue
		}
		class := &set.classes[current]
		if open := strings.Index(member, "("); open >= 0 {
			name := trailingIdentifier(member[:open])
			if name == "" {
				continue
			}
			class.Methods = append(class.Methods, Mapping{Official: member, Obfuscated: right, Name: name})
			set.methods[class.Official+"#"+name] = right
			continue
		}
		name := trailingIdentifier(member)
		if name == "" {
			continue
		}
		class.Fields = append(class.Fields, Mapping{Official: member, Obfuscated: right, Name: name})
		set.fields[class.Official+"#"+name] = right
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("vanilla: read mappings: %w", err)
	}
	if len(set.classes) == 0 {
		return nil, ErrInvalidMappings
	}
	return set, nil
}

// Len returns the number of mapped classes.
func (s *MappingSet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.classes)
}

// Classes returns every mapped class in file order.
func (s *MappingSet) Classes() []ClassMapping {
	if s == nil {
		return nil
	}
	out := make([]ClassMapping, len(s.classes))
	copy(out, s.classes)
	return out
}

// Class looks a class up by its official name.
func (s *MappingSet) Class(official string) (*ClassMapping, bool) {
	if s == nil {
		return nil, false
	}
	index, ok := s.byOfficial[official]
	if !ok {
		return nil, false
	}
	return &s.classes[index], true
}

// ClassByObfuscated looks a class up by its obfuscated name.
func (s *MappingSet) ClassByObfuscated(obfuscated string) (*ClassMapping, bool) {
	if s == nil {
		return nil, false
	}
	index, ok := s.byObfuscated[obfuscated]
	if !ok {
		return nil, false
	}
	return &s.classes[index], true
}

// ObfuscatedClassName returns the obfuscated name of an official class, or an
// empty string when the class is not mapped.
func (s *MappingSet) ObfuscatedClassName(official string) string {
	class, ok := s.Class(official)
	if !ok {
		return ""
	}
	return class.Obfuscated
}

// OfficialClassName returns the official name of an obfuscated class, or an
// empty string when the class is not mapped.
func (s *MappingSet) OfficialClassName(obfuscated string) string {
	class, ok := s.ClassByObfuscated(obfuscated)
	if !ok {
		return ""
	}
	return class.Official
}

// ObfuscatedMethodName returns the obfuscated name of a method.
func (s *MappingSet) ObfuscatedMethodName(classOfficial, method string) string {
	if s == nil {
		return ""
	}
	return s.methods[classOfficial+"#"+method]
}

// ObfuscatedFieldName returns the obfuscated name of a field.
func (s *MappingSet) ObfuscatedFieldName(classOfficial, field string) string {
	if s == nil {
		return ""
	}
	return s.fields[classOfficial+"#"+field]
}

// trailingIdentifier returns the identifier at the end of s, ignoring trailing
// whitespace.
func trailingIdentifier(s string) string {
	trimmed := strings.TrimRightFunc(s, unicode.IsSpace)
	end := len(trimmed)
	start := end
	for start > 0 {
		r := rune(trimmed[start-1])
		if !isIdentifierRune(r) {
			break
		}
		start--
	}
	return trimmed[start:end]
}

// isIdentifierRune reports whether r can appear in a Java identifier.
func isIdentifierRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
