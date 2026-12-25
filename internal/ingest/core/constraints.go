package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// ConstraintSeverity values accepted by the curated rule library.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// constraintKeyPattern accepts the lower case kebab case keys used by the
// curated rule library.
var constraintKeyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ConstraintFile is the on disk envelope of one data/constraints/*.json file.
type ConstraintFile struct {
	SchemaVersion int               `json:"schema_version"`
	Core          string            `json:"core"`
	Category      string            `json:"category"`
	Description   string            `json:"description"`
	Source        string            `json:"source"`
	SourceURL     string            `json:"source_url"`
	Rules         []ConstraintEntry `json:"rules"`
}

// ConstraintEntry is one curated rule inside a ConstraintFile.
type ConstraintEntry struct {
	ConstraintKey    string `json:"constraint_key"`
	Category         string `json:"category"`
	Title            string `json:"title"`
	Body             string `json:"body"`
	Core             string `json:"core"`
	AppliesTo        string `json:"applies_to"`
	SinceVersion     string `json:"since_version"`
	UntilVersion     string `json:"until_version"`
	Severity         string `json:"severity"`
	ReferenceURL     string `json:"reference_url"`
	MinecraftVersion string `json:"minecraft_version"`
}

// LoadConstraints reads every *.json file of dir in ascending file name order
// and turns it into validated constraint rows for minecraftVersion.
//
// The rules are validated fail-closed: an unknown severity, a duplicate key or
// a missing title aborts the whole build instead of shipping a half curated
// rule library.
func LoadConstraints(dir, minecraftVersion string) ([]schema.ConstraintRule, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("%w: empty constraint directory", ErrInvalidConstraint)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("core: stat constraint directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %q is not a directory", ErrInvalidConstraint, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("core: read constraint directory %q: %w", dir, err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: %q contains no *.json rule files", ErrInvalidConstraint, dir)
	}

	rules := make([]schema.ConstraintRule, 0, 64)
	seen := make(map[string]string, 64)
	for _, name := range names {
		path := filepath.Join(dir, name)
		file, err := parseConstraintFile(path)
		if err != nil {
			return nil, err
		}
		for _, rule := range file.rules(minecraftVersion) {
			if prev, dup := seen[rule.ConstraintKey]; dup {
				return nil, fmt.Errorf("%w: %s: duplicate constraint_key %q (already defined in %s)",
					ErrInvalidConstraint, name, rule.ConstraintKey, prev)
			}
			seen[rule.ConstraintKey] = name
			rules = append(rules, rule)
		}
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrNoConstraints, dir)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ConstraintKey < rules[j].ConstraintKey })
	return rules, nil
}

// parseConstraintFile reads and validates one constraint file.
func parseConstraintFile(path string) (ConstraintFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ConstraintFile{}, fmt.Errorf("core: read %q: %w", path, err)
	}
	var file ConstraintFile
	// Unknown fields are rejected so a typo in a hand maintained rule file
	// fails the build instead of silently dropping the rule content.
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return ConstraintFile{}, fmt.Errorf("%w: %s: %v", ErrInvalidConstraint, path, err)
	}
	if file.SchemaVersion != 1 {
		return ConstraintFile{}, fmt.Errorf("%w: %s: unsupported schema_version %d", ErrInvalidConstraint, path, file.SchemaVersion)
	}
	if strings.TrimSpace(file.Core) == "" {
		return ConstraintFile{}, fmt.Errorf("%w: %s: missing core", ErrInvalidConstraint, path)
	}
	if len(file.Rules) == 0 {
		return ConstraintFile{}, fmt.Errorf("%w: %s: no rules", ErrInvalidConstraint, path)
	}
	for i := range file.Rules {
		rule := &file.Rules[i]
		if err := rule.validate(path); err != nil {
			return ConstraintFile{}, err
		}
		if rule.Category == "" {
			rule.Category = firstNonEmpty(file.Category, file.Core)
		}
		if rule.Core == "" {
			rule.Core = file.Core
		}
		if rule.Severity == "" {
			rule.Severity = SeverityWarning
		}
		if rule.ReferenceURL == "" {
			rule.ReferenceURL = file.SourceURL
		}
	}
	return file, nil
}

// validate checks the mandatory fields of one rule.
func (e *ConstraintEntry) validate(path string) error {
	e.ConstraintKey = strings.TrimSpace(e.ConstraintKey)
	if !constraintKeyPattern.MatchString(e.ConstraintKey) {
		return fmt.Errorf("%w: %s: constraint_key %q must be lower case kebab case",
			ErrInvalidConstraint, path, e.ConstraintKey)
	}
	if strings.TrimSpace(e.Title) == "" {
		return fmt.Errorf("%w: %s: rule %q has no title", ErrInvalidConstraint, path, e.ConstraintKey)
	}
	if strings.TrimSpace(e.Body) == "" {
		return fmt.Errorf("%w: %s: rule %q has no body", ErrInvalidConstraint, path, e.ConstraintKey)
	}
	switch e.Severity {
	case "", SeverityError, SeverityWarning, SeverityInfo:
	default:
		return fmt.Errorf("%w: %s: rule %q has unknown severity %q",
			ErrInvalidConstraint, path, e.ConstraintKey, e.Severity)
	}
	return nil
}

// rules converts the validated file into constraint rows for one version.
func (f ConstraintFile) rules(minecraftVersion string) []schema.ConstraintRule {
	out := make([]schema.ConstraintRule, 0, len(f.Rules))
	for _, entry := range f.Rules {
		version := entry.MinecraftVersion
		if strings.TrimSpace(version) == "" {
			version = minecraftVersion
		}
		out = append(out, schema.ConstraintRule{
			ConstraintKey:    entry.ConstraintKey,
			Category:         entry.Category,
			Title:            entry.Title,
			Body:             entry.Body,
			Core:             entry.Core,
			AppliesTo:        entry.AppliesTo,
			SinceVersion:     entry.SinceVersion,
			UntilVersion:     entry.UntilVersion,
			Severity:         entry.Severity,
			ReferenceURL:     entry.ReferenceURL,
			MinecraftVersion: version,
			Source:           firstNonEmpty(f.Source, "curated core constraints"),
			AuthorityTier:    schema.TierPrimary,
		})
	}
	return out
}

// firstNonEmpty returns the first non-blank value.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ErrNoConstraints is returned when a constraint directory yields no rules.
var ErrNoConstraints = errors.New("core: no constraint rules loaded")
