package diff

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
)

// apiRecord is one api_symbols row reduced to the columns the diff needs. The
// parameter list is decoded lazily so an unchanged symbol costs no decoding.
type apiRecord struct {
	core            string
	kind            string
	packageName     string
	owner           string
	name            string
	signature       string
	returnType      string
	parametersJSON  string
	parameters      string
	deprecated      bool
	deprecatedSince string
	replacement     string
	decoded         bool
}

// decodeParameters renders parameters_json as a compact, order preserving
// string at most once per record.
func (s *apiRecord) decodeParameters() string {
	if !s.decoded {
		s.parameters = normalizeParameters(s.parametersJSON)
		s.decoded = true
	}
	return s.parameters
}

// qualifiedName renders the fully qualified symbol name for reports.
func (s apiRecord) qualifiedName() string {
	switch {
	case s.owner != "" && s.name != "":
		return s.owner + "." + s.name
	case s.name != "":
		return s.name
	default:
		return s.owner
	}
}

// fullKey identifies one overload of a symbol across versions.
func (s apiRecord) fullKey() string {
	return s.core + "/" + s.owner + "/" + s.name + "#" + s.signature
}

// nameKey identifies a symbol regardless of its signature, which lets a
// signature change be reported as one breaking change instead of as an
// unrelated removal plus addition.
func (s apiRecord) nameKey() string {
	return s.core + "/" + s.owner + "/" + s.name
}

// loadAPISymbols reads every API symbol of one pack, scoped to its version when
// the pack carries metadata.
func loadAPISymbols(ctx context.Context, d *db.DB, version string) ([]apiRecord, error) {
	where, args := versionFilter("minecraft_version", version)
	stmt := `SELECT core, kind, package, owner, name, signature, return_type,
       parameters_json, deprecated, deprecated_since, replacement
FROM api_symbols` + where + ` ORDER BY core, owner, name, signature`
	rows, err := d.SQL().QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("diff: read api symbols: %w", err)
	}
	defer rows.Close()

	out := make([]apiRecord, 0, 256)
	for rows.Next() {
		var (
			record     apiRecord
			deprecated int
		)
		if err := rows.Scan(&record.core, &record.kind, &record.packageName, &record.owner,
			&record.name, &record.signature, &record.returnType, &record.parametersJSON,
			&deprecated, &record.deprecatedSince, &record.replacement); err != nil {
			return nil, fmt.Errorf("diff: scan api symbol: %w", err)
		}
		record.deprecated = deprecated != 0
		out = append(out, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("diff: read api symbols: %w", err)
	}
	return out, nil
}

// normalizeParameters renders parameters_json as a compact, order preserving
// string so two signatures can be compared without decoding JSON twice.
func normalizeParameters(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return ""
	}
	var decoded []any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		return trimmed
	}
	parts := make([]string, 0, len(decoded))
	for _, item := range decoded {
		switch value := item.(type) {
		case string:
			parts = append(parts, value)
		default:
			encoded, err := json.Marshal(value)
			if err != nil {
				parts = append(parts, fmt.Sprint(value))
				continue
			}
			parts = append(parts, string(encoded))
		}
	}
	return strings.Join(parts, ", ")
}

// diffAPI compares the API symbols of both packs.
//
// Breaking rules: a removed symbol, a changed signature, a changed return type,
// a changed symbol kind, changed parameters and a symbol that became
// deprecated. Un-deprecation, documentation-only changes and replacement
// advice for an already deprecated symbol are reported but not breaking. The
// core version of a pack is version wide metadata and is therefore not part of
// the structural diff.
func diffAPI(ctx context.Context, from, to *db.DB, fromVersion, toVersion string) (*TopicReport, int, error) {
	report := newTopicReport(TopicAPI)

	fromRows, err := loadAPISymbols(ctx, from, fromVersion)
	if err != nil {
		return nil, 0, err
	}
	toRows, err := loadAPISymbols(ctx, to, toVersion)
	if err != nil {
		return nil, 0, err
	}

	usedFrom := make([]bool, len(fromRows))
	usedTo := make([]bool, len(toRows))
	pairs := make([][2]int, 0, len(toRows))

	// Pass 1: identical symbol including its signature.
	fromByFull := make(map[string]int, len(fromRows))
	for i, s := range fromRows {
		if _, exists := fromByFull[s.fullKey()]; !exists {
			fromByFull[s.fullKey()] = i
		}
	}
	for ti, t := range toRows {
		if fi, ok := fromByFull[t.fullKey()]; ok && !usedFrom[fi] {
			usedFrom[fi] = true
			usedTo[ti] = true
			pairs = append(pairs, [2]int{fi, ti})
		}
	}

	// Pass 2: the same symbol with a different signature. Only an unambiguous
	// pairing is accepted, otherwise overloads would be guessed.
	fromByName := make(map[string][]int, len(fromRows))
	for i, s := range fromRows {
		if !usedFrom[i] {
			fromByName[s.nameKey()] = append(fromByName[s.nameKey()], i)
		}
	}
	for ti, t := range toRows {
		if usedTo[ti] {
			continue
		}
		candidates := fromByName[t.nameKey()]
		if len(candidates) != 1 {
			continue
		}
		fi := candidates[0]
		fromByName[t.nameKey()] = nil
		usedFrom[fi] = true
		usedTo[ti] = true
		pairs = append(pairs, [2]int{fi, ti})
	}

	unchanged := 0
	for _, pair := range pairs {
		change, changed := compareAPISymbols(&fromRows[pair[0]], &toRows[pair[1]])
		if !changed {
			unchanged++
			continue
		}
		report.add(change)
	}
	for ti, t := range toRows {
		if !usedTo[ti] {
			report.add(addedAPISymbol(t))
		}
	}
	for fi, f := range fromRows {
		if !usedFrom[fi] {
			report.add(removedAPISymbol(f))
		}
	}
	return report, unchanged, nil
}

// addedAPISymbol builds the change for a symbol that only exists in the newer
// pack.
func addedAPISymbol(s apiRecord) Change {
	return Change{
		Topic: TopicAPI,
		Kind:  KindAdded,
		Key:   s.fullKey(),
		Name:  s.qualifiedName(),
		Details: []Detail{
			{Field: "core", After: s.core},
			{Field: "kind", After: s.kind},
			{Field: "signature", After: s.signature},
		},
	}
}

// removedAPISymbol builds the change for a symbol that disappeared. Removing a
// public symbol always breaks its callers.
func removedAPISymbol(s apiRecord) Change {
	details := []Detail{
		{Field: "core", Before: s.core},
		{Field: "kind", Before: s.kind},
		{Field: "signature", Before: s.signature},
	}
	if s.deprecated {
		details = append(details, Detail{Field: "deprecated", Before: "true",
			Note: deprecationNote(s.deprecatedSince, s.replacement)})
	}
	return Change{
		Topic:    TopicAPI,
		Kind:     KindRemoved,
		Key:      s.fullKey(),
		Name:     s.qualifiedName(),
		Breaking: true,
		Reason:   "public symbol removed",
		Details:  details,
	}
}

// deprecationNote renders the migration advice attached to a deprecated symbol.
func deprecationNote(since, replacement string) string {
	parts := make([]string, 0, 2)
	if since != "" {
		parts = append(parts, "since "+since)
	}
	if replacement != "" {
		parts = append(parts, "use "+replacement)
	}
	return strings.Join(parts, ", ")
}

// sameAPISymbol reports whether two symbols are identical without decoding
// their parameter list.
func sameAPISymbol(from, to *apiRecord) bool {
	return from.kind == to.kind &&
		from.packageName == to.packageName &&
		from.signature == to.signature &&
		from.returnType == to.returnType &&
		from.parametersJSON == to.parametersJSON &&
		from.deprecated == to.deprecated &&
		from.deprecatedSince == to.deprecatedSince &&
		from.replacement == to.replacement
}

// compareAPISymbols reports every difference of one symbol that exists in both
// packs.
func compareAPISymbols(from, to *apiRecord) (Change, bool) {
	if sameAPISymbol(from, to) {
		return Change{}, false
	}

	change := Change{
		Topic: TopicAPI,
		Kind:  KindChanged,
		Key:   to.fullKey(),
		Name:  to.qualifiedName(),
	}
	var reasons []string
	detail := func(d Detail, breaking bool, reason string) {
		change.Details = append(change.Details, d)
		if breaking {
			change.Breaking = true
			reasons = append(reasons, reason)
		}
	}

	if from.signature != to.signature {
		detail(Detail{Field: "signature", Before: from.signature, After: to.signature},
			true, "signature changed")
	}
	if from.kind != to.kind {
		detail(Detail{Field: "kind", Before: from.kind, After: to.kind},
			true, "symbol kind changed "+from.kind+" -> "+to.kind)
	}
	if from.returnType != to.returnType {
		detail(Detail{Field: "return_type", Before: from.returnType, After: to.returnType},
			true, "return type changed "+from.returnType+" -> "+to.returnType)
	}
	if fromParameters, toParameters := from.decodeParameters(), to.decodeParameters(); fromParameters != toParameters {
		detail(Detail{Field: "parameters", Before: fromParameters, After: toParameters},
			true, "parameters changed")
	}
	if from.packageName != to.packageName {
		detail(Detail{Field: "package", Before: from.packageName, After: to.packageName}, false, "")
	}

	switch {
	case !from.deprecated && to.deprecated:
		detail(Detail{Field: "deprecated", Before: "false", After: "true",
			Note: deprecationNote(to.deprecatedSince, to.replacement)},
			true, "newly deprecated"+deprecationSuffix(to.deprecatedSince, to.replacement))
	case from.deprecated && !to.deprecated:
		detail(Detail{Field: "deprecated", Before: "true", After: "false",
			Note: "symbol is no longer deprecated"}, false, "")
	default:
		if from.deprecatedSince != to.deprecatedSince {
			detail(Detail{Field: "deprecated_since", Before: from.deprecatedSince, After: to.deprecatedSince},
				false, "")
		}
		if from.replacement != to.replacement {
			detail(Detail{Field: "replacement", Before: from.replacement, After: to.replacement}, false, "")
		}
	}

	if len(change.Details) == 0 {
		return Change{}, false
	}
	change.Reason = joinReasons(reasons)
	return change, true
}

// deprecationSuffix renders the migration advice of a newly deprecated symbol.
func deprecationSuffix(since, replacement string) string {
	note := deprecationNote(since, replacement)
	if note == "" {
		return ""
	}
	return " (" + note + ")"
}
