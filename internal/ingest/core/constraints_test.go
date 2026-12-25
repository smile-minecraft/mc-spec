package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// realConstraintsDir is the curated rule library shipped with the repository.
const realConstraintsDir = "../../../data/constraints"

// writeConstraintFile writes one rule file into dir.
func writeConstraintFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// validRuleFile renders a minimal valid constraint file.
func validRuleFile(key string) string {
	return `{
  "schema_version": 1,
  "core": "folia",
  "category": "folia-threading",
  "rules": [
    {
      "constraint_key": "` + key + `",
      "title": "Example rule",
      "body": "Example body."
    }
  ]
}`
}

func TestLoadConstraintsRealLibrary(t *testing.T) {
	rules, err := LoadConstraints(realConstraintsDir, "1.21.4")
	if err != nil {
		t.Fatalf("LoadConstraints() = %v", err)
	}
	if len(rules) < 20 {
		t.Fatalf("rules = %d, want the curated library to cover the four cores", len(rules))
	}

	byKey := map[string]schema.ConstraintRule{}
	cores := map[string]int{}
	for _, rule := range rules {
		if _, dup := byKey[rule.ConstraintKey]; dup {
			t.Fatalf("duplicate constraint_key %q", rule.ConstraintKey)
		}
		byKey[rule.ConstraintKey] = rule
		cores[rule.Core]++
		if rule.MinecraftVersion != "1.21.4" {
			t.Errorf("rule %q version = %q, want 1.21.4", rule.ConstraintKey, rule.MinecraftVersion)
		}
		if rule.AuthorityTier != schema.TierPrimary {
			t.Errorf("rule %q authority tier = %q, want primary", rule.ConstraintKey, rule.AuthorityTier)
		}
		if strings.TrimSpace(rule.Title) == "" || strings.TrimSpace(rule.Body) == "" {
			t.Errorf("rule %q is missing a title or body", rule.ConstraintKey)
		}
	}

	for _, core := range []string{"folia", "paper", "vanilla", "pumpkinmc"} {
		if cores[core] == 0 {
			t.Errorf("no constraint rules for core %q", core)
		}
	}

	// Folia thread safety boundaries.
	folia := []string{
		"folia-no-bukkit-scheduler",
		"folia-scheduler-selection",
		"folia-no-cross-region-block-access",
		"folia-no-cross-region-entity-access",
		"folia-teleport-async",
		"folia-async-scheduler-no-world-state",
	}
	for _, key := range folia {
		rule, ok := byKey[key]
		if !ok {
			t.Fatalf("missing folia rule %q", key)
		}
		if rule.Category != "folia-threading" {
			t.Errorf("rule %q category = %q, want folia-threading", key, rule.Category)
		}
		if rule.Severity != SeverityError {
			t.Errorf("rule %q severity = %q, want error", key, rule.Severity)
		}
	}
	if body := byKey["folia-teleport-async"].Body; !strings.Contains(body, "teleportAsync") {
		t.Errorf("folia-teleport-async body should name teleportAsync: %q", body)
	}
	if body := byKey["folia-no-bukkit-scheduler"].Body; !strings.Contains(body, "Bukkit.getScheduler()") {
		t.Errorf("folia-no-bukkit-scheduler body should name Bukkit.getScheduler(): %q", body)
	}
	for _, scheduler := range []string{"RegionScheduler", "EntityScheduler", "GlobalRegionScheduler", "AsyncScheduler"} {
		if !strings.Contains(byKey["folia-scheduler-selection"].Body, scheduler) {
			t.Errorf("folia-scheduler-selection body should name %s", scheduler)
		}
	}

	// 1.20.5+ data components migration.
	components := []string{
		"vanilla-itemstack-nbt-to-components",
		"vanilla-custommodeldata-component",
		"vanilla-attributemodifiers-component",
		"vanilla-potioncontents-component",
	}
	for _, key := range components {
		rule, ok := byKey[key]
		if !ok {
			t.Fatalf("missing data component rule %q", key)
		}
		if rule.SinceVersion != "1.20.5" {
			t.Errorf("rule %q since_version = %q, want 1.20.5", key, rule.SinceVersion)
		}
	}

	// Paper and PumpkinMC compatibility constraints.
	if rule, ok := byKey["paper-folia-compatible-scheduler"]; !ok {
		t.Error("missing paper-folia-compatible-scheduler rule")
	} else if rule.Core != "paper" {
		t.Errorf("paper-folia-compatible-scheduler core = %q, want paper", rule.Core)
	}
	if _, ok := byKey["pumpkinmc-protocol-parity-vanilla"]; !ok {
		t.Error("missing pumpkinmc-protocol-parity-vanilla rule")
	}

	// The rules must be sorted by key so a rebuild is byte identical.
	for i := 1; i < len(rules); i++ {
		if rules[i-1].ConstraintKey > rules[i].ConstraintKey {
			t.Fatalf("rules not sorted: %q before %q", rules[i-1].ConstraintKey, rules[i].ConstraintKey)
		}
	}
}

func TestLoadConstraintsValidation(t *testing.T) {
	t.Run("duplicate key", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", validRuleFile("shared-key"))
		writeConstraintFile(t, dir, "b.json", validRuleFile("shared-key"))
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
		if !strings.Contains(err.Error(), "duplicate constraint_key") {
			t.Errorf("err = %v, want a duplicate key message", err)
		}
	})

	t.Run("unknown severity", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", `{
  "schema_version": 1,
  "core": "folia",
  "rules": [{"constraint_key": "bad-severity", "title": "T", "body": "B", "severity": "catastrophic"}]
}`)
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("missing title", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", `{
  "schema_version": 1,
  "core": "folia",
  "rules": [{"constraint_key": "no-title", "body": "B"}]
}`)
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("non kebab key", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", validRuleFile("Not_Kebab"))
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("unknown field", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", `{
  "schema_version": 1,
  "core": "folia",
  "rules": [{"constraint_key": "typo", "title": "T", "body": "B", "constraintKey": "oops"}]
}`)
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("unsupported schema version", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", `{"schema_version": 2, "core": "folia", "rules": []}`)
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("no rule files", func(t *testing.T) {
		dir := t.TempDir()
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("empty directory path", func(t *testing.T) {
		if _, err := LoadConstraints("", "1.21.4"); !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})

	t.Run("missing core", func(t *testing.T) {
		dir := t.TempDir()
		writeConstraintFile(t, dir, "a.json", `{
  "schema_version": 1,
  "rules": [{"constraint_key": "no-core", "title": "T", "body": "B"}]
}`)
		_, err := LoadConstraints(dir, "1.21.4")
		if !errors.Is(err, ErrInvalidConstraint) {
			t.Fatalf("err = %v, want ErrInvalidConstraint", err)
		}
	})
}

func TestLoadConstraintsDefaults(t *testing.T) {
	dir := t.TempDir()
	writeConstraintFile(t, dir, "a.json", `{
  "schema_version": 1,
  "core": "vanilla",
  "category": "vanilla-data-components",
  "source": "curated notes",
  "source_url": "https://example.invalid/rules",
  "rules": [{"constraint_key": "defaults-applied", "title": "T", "body": "B"}]
}`)
	rules, err := LoadConstraints(dir, "1.21.4")
	if err != nil {
		t.Fatalf("LoadConstraints() = %v", err)
	}
	if len(rules) != 1 {
		t.Fatalf("rules = %d, want 1", len(rules))
	}
	rule := rules[0]
	if rule.Category != "vanilla-data-components" {
		t.Errorf("category = %q", rule.Category)
	}
	if rule.Core != "vanilla" {
		t.Errorf("core = %q", rule.Core)
	}
	if rule.Severity != SeverityWarning {
		t.Errorf("severity = %q, want warning", rule.Severity)
	}
	if rule.ReferenceURL != "https://example.invalid/rules" {
		t.Errorf("reference url = %q", rule.ReferenceURL)
	}
	if rule.Source != "curated notes" {
		t.Errorf("source = %q", rule.Source)
	}
	if rule.MinecraftVersion != "1.21.4" {
		t.Errorf("version = %q", rule.MinecraftVersion)
	}
}
