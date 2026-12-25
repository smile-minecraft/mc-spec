// Package diff compares two mc-spec knowledge packs (SQLite .db files)
// directly and reports every structural difference between them.
//
// The comparison is fully offline: both packs are opened read-only through
// internal/db and each topic is reduced to a deterministic, JSON friendly
// report of added, removed and changed records plus the subset that is
// breaking.
//
// A change is breaking when code written against the "from" pack would have to
// be rewritten: a removed packet, a moved packet id, a flipped direction or
// state, a removed required field, a changed field type, a removed registry
// entry, a moved protocol id, a removed block state, a changed block property
// type, a removed API symbol, a changed API signature or a newly deprecated
// symbol. Every rule lives next to the topic that applies it so the report can
// always explain itself through Change.Reason and Change.Details.
package diff

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
)

// Topic identifies one comparable surface of a knowledge pack.
type Topic string

const (
	// TopicPackets compares the protocol packets table.
	TopicPackets Topic = "packets"
	// TopicRegistries compares the registries table.
	TopicRegistries Topic = "registries"
	// TopicAPI compares the api_symbols table.
	TopicAPI Topic = "api"
)

// Errors returned by this package.
var (
	// ErrUnknownTopic is returned for a topic that is not supported.
	ErrUnknownTopic = errors.New("diff: unknown topic")
	// ErrMissingPath is returned when a pack path is empty.
	ErrMissingPath = errors.New("diff: missing pack path")
)

// ChangeKind classifies a single difference.
type ChangeKind string

// The three kinds of structural difference.
const (
	// KindAdded marks a record that only exists in the newer pack.
	KindAdded ChangeKind = "added"
	// KindRemoved marks a record that only exists in the older pack.
	KindRemoved ChangeKind = "removed"
	// KindChanged marks a record that exists in both packs but differs.
	KindChanged ChangeKind = "changed"
)

// canonicalTopics is the order every report uses, so two runs with the same
// input always produce byte identical JSON.
func canonicalTopics() []Topic { return []Topic{TopicPackets, TopicRegistries, TopicAPI} }

// AllTopics returns every supported topic in canonical order.
func AllTopics() []Topic {
	topics := canonicalTopics()
	out := make([]Topic, len(topics))
	copy(out, topics)
	return out
}

// Valid reports whether the topic is supported.
func (t Topic) Valid() bool {
	switch t {
	case TopicPackets, TopicRegistries, TopicAPI:
		return true
	default:
		return false
	}
}

// String implements fmt.Stringer.
func (t Topic) String() string { return string(t) }

// ParseTopics turns a comma separated topic list such as
// "packets,registries" into a validated, de-duplicated topic set. An empty
// specification selects every topic.
func ParseTopics(spec string) ([]Topic, error) {
	if strings.TrimSpace(spec) == "" {
		return AllTopics(), nil
	}
	selected := make(map[Topic]bool, len(canonicalTopics()))
	for _, raw := range strings.Split(spec, ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		topic := Topic(name)
		if !topic.Valid() {
			return nil, fmt.Errorf("%w: %q", ErrUnknownTopic, name)
		}
		selected[topic] = true
	}
	if len(selected) == 0 {
		return AllTopics(), nil
	}
	out := make([]Topic, 0, len(selected))
	for _, topic := range canonicalTopics() {
		if selected[topic] {
			out = append(out, topic)
		}
	}
	return out, nil
}

// normalizeTopics validates a caller supplied topic slice. An empty slice
// selects every topic.
func normalizeTopics(topics []Topic) ([]Topic, error) {
	if len(topics) == 0 {
		return AllTopics(), nil
	}
	selected := make(map[Topic]bool, len(topics))
	for _, topic := range topics {
		if !topic.Valid() {
			return nil, fmt.Errorf("%w: %q", ErrUnknownTopic, string(topic))
		}
		selected[topic] = true
	}
	out := make([]Topic, 0, len(selected))
	for _, topic := range canonicalTopics() {
		if selected[topic] {
			out = append(out, topic)
		}
	}
	return out, nil
}

// Detail is one concrete attribute difference of a changed record. Before and
// After are rendered as compact strings so the report stays readable in a
// terminal and stable in JSON.
type Detail struct {
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Change is one structural difference between the two packs.
type Change struct {
	Topic    Topic      `json:"topic"`
	Kind     ChangeKind `json:"kind"`
	Key      string     `json:"key"`
	Name     string     `json:"name,omitempty"`
	Breaking bool       `json:"breaking"`
	Reason   string     `json:"reason,omitempty"`
	Details  []Detail   `json:"details,omitempty"`
}

// TopicReport groups the differences of one topic.
type TopicReport struct {
	Topic    Topic    `json:"topic"`
	Added    []Change `json:"added"`
	Removed  []Change `json:"removed"`
	Changed  []Change `json:"changed"`
	Breaking []Change `json:"breaking"`
}

// newTopicReport returns an empty report with non-nil slices so the JSON form
// always carries arrays instead of null.
func newTopicReport(topic Topic) *TopicReport {
	return &TopicReport{
		Topic:    topic,
		Added:    []Change{},
		Removed:  []Change{},
		Changed:  []Change{},
		Breaking: []Change{},
	}
}

// add records a change in its kind bucket and, when breaking, in the breaking
// bucket as well.
func (r *TopicReport) add(change Change) {
	switch change.Kind {
	case KindAdded:
		r.Added = append(r.Added, change)
	case KindRemoved:
		r.Removed = append(r.Removed, change)
	case KindChanged:
		r.Changed = append(r.Changed, change)
	}
	if change.Breaking {
		r.Breaking = append(r.Breaking, change)
	}
}

// Summary aggregates the counts of every compared topic.
type Summary struct {
	Added     int `json:"added"`
	Removed   int `json:"removed"`
	Changed   int `json:"changed"`
	Breaking  int `json:"breaking"`
	Unchanged int `json:"unchanged"`
}

// DiffReport is the complete, JSON serialisable result of one comparison.
type DiffReport struct {
	FromVersion     string       `json:"from_version"`
	ToVersion       string       `json:"to_version"`
	FromPath        string       `json:"from_path,omitempty"`
	ToPath          string       `json:"to_path,omitempty"`
	Topics          []Topic      `json:"topics"`
	Summary         Summary      `json:"summary"`
	Packets         *TopicReport `json:"packets,omitempty"`
	Registries      *TopicReport `json:"registries,omitempty"`
	API             *TopicReport `json:"api,omitempty"`
	BreakingChanges []Change     `json:"breaking_changes"`
}

// HasBreakingChanges reports whether the comparison found at least one change
// that breaks code written against the older pack.
func (r *DiffReport) HasBreakingChanges() bool {
	return len(r.BreakingChanges) > 0
}

// DiffOptions configures Diff.
type DiffOptions struct {
	// FromPath is the older knowledge pack (.db).
	FromPath string
	// ToPath is the newer knowledge pack (.db).
	ToPath string
	// Topics restricts the comparison. An empty slice compares every topic.
	Topics []Topic
}

// Diff opens both packs read-only and compares them.
func Diff(ctx context.Context, opts DiffOptions) (*DiffReport, error) {
	if strings.TrimSpace(opts.FromPath) == "" {
		return nil, fmt.Errorf("%w: from", ErrMissingPath)
	}
	if strings.TrimSpace(opts.ToPath) == "" {
		return nil, fmt.Errorf("%w: to", ErrMissingPath)
	}
	topics, err := normalizeTopics(opts.Topics)
	if err != nil {
		return nil, err
	}
	from, err := db.OpenReadOnly(opts.FromPath)
	if err != nil {
		return nil, fmt.Errorf("diff: open from pack: %w", err)
	}
	defer func() { _ = from.Close() }()
	to, err := db.OpenReadOnly(opts.ToPath)
	if err != nil {
		return nil, fmt.Errorf("diff: open to pack: %w", err)
	}
	defer func() { _ = to.Close() }()

	report, err := Compare(ctx, from, to, topics)
	if err != nil {
		return nil, err
	}
	report.FromPath = opts.FromPath
	report.ToPath = opts.ToPath
	return report, nil
}

// Compare diffs two already opened packs. It never writes to either of them,
// which is what makes it safe to run against distributed packs.
func Compare(ctx context.Context, from, to *db.DB, topics []Topic) (*DiffReport, error) {
	if from == nil || to == nil {
		return nil, errors.New("diff: both packs must be opened")
	}
	selected, err := normalizeTopics(topics)
	if err != nil {
		return nil, err
	}

	fromVersion := packVersion(ctx, from)
	toVersion := packVersion(ctx, to)
	report := &DiffReport{
		FromVersion:     fromVersion,
		ToVersion:       toVersion,
		Topics:          selected,
		BreakingChanges: []Change{},
	}

	for _, topic := range selected {
		var (
			topicReport *TopicReport
			unchanged   int
		)
		switch topic {
		case TopicPackets:
			topicReport, unchanged, err = diffPackets(ctx, from, to, fromVersion, toVersion)
		case TopicRegistries:
			topicReport, unchanged, err = diffRegistries(ctx, from, to, fromVersion, toVersion)
		case TopicAPI:
			topicReport, unchanged, err = diffAPI(ctx, from, to, fromVersion, toVersion)
		default:
			err = fmt.Errorf("%w: %q", ErrUnknownTopic, string(topic))
		}
		if err != nil {
			return nil, err
		}

		switch topic {
		case TopicPackets:
			report.Packets = topicReport
		case TopicRegistries:
			report.Registries = topicReport
		case TopicAPI:
			report.API = topicReport
		}

		report.Summary.Added += len(topicReport.Added)
		report.Summary.Removed += len(topicReport.Removed)
		report.Summary.Changed += len(topicReport.Changed)
		report.Summary.Breaking += len(topicReport.Breaking)
		report.Summary.Unchanged += unchanged
		report.BreakingChanges = append(report.BreakingChanges, topicReport.Breaking...)
	}

	return report, nil
}

// packVersion reads the Minecraft version a pack was built for. An
// empty result means the pack carries no metadata row and every row is
// compared regardless of its version column.
func packVersion(ctx context.Context, d *db.DB) string {
	meta, err := d.PackMetadata(ctx)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(meta.MinecraftVersion)
}

// versionFilter builds the optional WHERE fragment that scopes a topic query to
// the version of the pack.
func versionFilter(column, version string) (string, []any) {
	if version == "" {
		return "", nil
	}
	return " WHERE " + column + " = ?", []any{version}
}

// joinReasons renders the breaking reasons of a change into one sentence.
func joinReasons(reasons []string) string {
	switch len(reasons) {
	case 0:
		return ""
	case 1:
		return reasons[0]
	default:
		return strings.Join(reasons, "; ")
	}
}
