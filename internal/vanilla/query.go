package vanilla

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/db"
	"github.com/smile-minecraft/mc-spec/internal/schema"
)

// Lookup limits.
const (
	// DefaultSearchLimit is the number of summaries returned when the caller
	// does not ask for a specific count.
	DefaultSearchLimit = 5
	// MaxSearchLimit caps the number of summaries one search may return.
	MaxSearchLimit = 20
)

// PrivateWarning is attached to every result that carries decompiled source.
const PrivateWarning = "LOCAL-ONLY decompiled Minecraft source: never commit, publish or redistribute."

// ErrSnippetNotFound is returned when a class or member is not indexed.
var ErrSnippetNotFound = errors.New("vanilla: snippet not found")

// Index is a read-only handle on one local-src knowledge pack.
type Index struct {
	db           *db.DB
	path         string
	version      string
	maxReadLines int
}

// OpenIndex opens a local-src pack for lookup.
func OpenIndex(path string) (*Index, error) {
	d, err := db.OpenReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("vanilla: open index %q: %w", path, err)
	}
	ix := &Index{db: d, path: path, maxReadLines: schema.DefaultMaxReadLines}
	if meta, err := d.PackMetadata(context.Background()); err == nil {
		ix.version = meta.MinecraftVersion
		if meta.MaxReadLines > 0 {
			ix.maxReadLines = meta.MaxReadLines
		}
	}
	return ix, nil
}

// Close releases the pack.
func (ix *Index) Close() error {
	if ix == nil || ix.db == nil {
		return nil
	}
	return ix.db.Close()
}

// Path returns the pack path.
func (ix *Index) Path() string { return ix.path }

// Version returns the Minecraft version the pack was built for.
func (ix *Index) Version() string { return ix.version }

// MaxReadLines returns the drill-down budget applied to every snippet.
func (ix *Index) MaxReadLines() int { return ix.maxReadLines }

// versionOf resolves the version to query.
func (ix *Index) versionOf(version string) string {
	if trimmed := strings.TrimSpace(version); trimmed != "" {
		return trimmed
	}
	return ix.version
}

// authority builds the authority metadata attached to every result.
func (ix *Index) authority(version string) schema.AuthorityMetadata {
	return schema.AuthorityMetadata{
		Tier:             schema.TierPrimary,
		Source:           SourceName,
		MinecraftVersion: version,
		LocalOnly:        true,
	}
}

// SearchOptions configures the first stage of the two stage lookup.
type SearchOptions struct {
	// Version narrows the search. The pack version is used when it is empty.
	Version string
	// Query is the free-form FTS5 query.
	Query string
	// Limit caps the number of summaries. DefaultSearchLimit is used when it is
	// zero and MaxSearchLimit is the hard ceiling.
	Limit int
	// Class restricts the search to one fully qualified class and returns its
	// members in source order.
	Class string
}

// SearchHit is one ranked, body free summary of a class or method. The body is
// never returned here: the caller reads it through Snippet.
type SearchHit struct {
	ClassName      string  `json:"class_name"`
	Package        string  `json:"package,omitempty"`
	Member         string  `json:"member,omitempty"`
	MemberKind     string  `json:"member_kind,omitempty"`
	Signature      string  `json:"signature,omitempty"`
	Descriptor     string  `json:"descriptor,omitempty"`
	ObfuscatedName string  `json:"obfuscated_name,omitempty"`
	SourceFile     string  `json:"source_file,omitempty"`
	LineStart      int     `json:"line_start,omitempty"`
	LineEnd        int     `json:"line_end,omitempty"`
	BodyLines      int     `json:"body_lines,omitempty"`
	Score          float64 `json:"score,omitempty"`
}

// SearchResult is the first stage result: summaries plus the authority and the
// local-only warning.
type SearchResult struct {
	Version   string                   `json:"version"`
	Query     string                   `json:"query"`
	Limit     int                      `json:"limit"`
	Hits      []SearchHit              `json:"hits"`
	Authority schema.AuthorityMetadata `json:"authority"`
	Warning   string                   `json:"warning"`
}

// Search returns the top ranked class and method summaries of a query. It never
// returns a body, which is what keeps a search cheap and keeps the drill-down
// inside the read budget.
func (ix *Index) Search(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	query := strings.TrimSpace(opts.Query)
	version := ix.versionOf(opts.Version)

	result := &SearchResult{
		Version:   version,
		Query:     query,
		Limit:     limit,
		Hits:      []SearchHit{},
		Authority: ix.authority(version),
		Warning:   PrivateWarning,
	}

	if class := strings.TrimSpace(opts.Class); class != "" {
		members, err := ix.db.VanillaClass(ctx, version, class)
		if err != nil {
			return nil, fmt.Errorf("vanilla: read class %q: %w", class, err)
		}
		for _, member := range members {
			if !matchesQuery(member, query) {
				continue
			}
			result.Hits = append(result.Hits, newSearchHit(member, 0))
			if len(result.Hits) >= limit {
				break
			}
		}
		return result, nil
	}
	if query == "" {
		return nil, errors.New("vanilla: search needs a query or a class")
	}

	hits, err := ix.db.SearchVanillaSource(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("vanilla: search %q: %w", query, err)
	}
	for _, hit := range hits {
		result.Hits = append(result.Hits, newSearchHit(hit.Item, hit.Score))
	}
	return result, nil
}

// matchesQuery reports whether a record mentions the query. An empty query
// matches everything, which turns a class lookup into a member listing.
func matchesQuery(record schema.VanillaSource, query string) bool {
	if query == "" {
		return true
	}
	needle := strings.ToLower(query)
	for _, field := range []string{record.Member, record.Signature, record.Body} {
		if strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

// newSearchHit turns a record into a body free summary.
func newSearchHit(record schema.VanillaSource, score float64) SearchHit {
	return SearchHit{
		ClassName:      record.ClassName,
		Package:        record.Package,
		Member:         record.Member,
		MemberKind:     record.MemberKind,
		Signature:      record.Signature,
		Descriptor:     record.Descriptor,
		ObfuscatedName: record.ObfuscatedName,
		SourceFile:     record.SourceFile,
		LineStart:      record.LineStart,
		LineEnd:        record.LineEnd,
		BodyLines:      record.BodyLines,
		Score:          score,
	}
}

// SnippetOptions configures the second stage of the lookup.
type SnippetOptions struct {
	// Version narrows the lookup. The pack version is used when it is empty.
	Version string
	// ClassName is the fully qualified class to read.
	ClassName string
	// Member selects one member. An empty member selects the class chunk.
	Member string
	// Descriptor disambiguates overloads.
	Descriptor string
	// StartLine is the first line of the member body to return, one based.
	StartLine int
	// MaxLines is the read budget. The pack budget
	// (schema.DefaultMaxReadLines) is used when it is zero and it is the hard
	// ceiling otherwise.
	MaxLines int
}

// Snippet is one bounded window of decompiled source.
type Snippet struct {
	ClassName      string                   `json:"class_name"`
	Package        string                   `json:"package,omitempty"`
	Member         string                   `json:"member,omitempty"`
	MemberKind     string                   `json:"member_kind,omitempty"`
	Signature      string                   `json:"signature,omitempty"`
	Descriptor     string                   `json:"descriptor,omitempty"`
	ObfuscatedName string                   `json:"obfuscated_name,omitempty"`
	SourceFile     string                   `json:"source_file,omitempty"`
	LineStart      int                      `json:"line_start"`
	LineEnd        int                      `json:"line_end"`
	FirstLine      int                      `json:"first_line"`
	LastLine       int                      `json:"last_line"`
	TotalLines     int                      `json:"total_lines"`
	MaxLines       int                      `json:"max_lines"`
	Lines          []string                 `json:"lines"`
	Body           string                   `json:"body"`
	Truncated      bool                     `json:"truncated"`
	Authority      schema.AuthorityMetadata `json:"authority"`
	Warning        string                   `json:"warning"`
}

// Snippet reads one bounded window of a class or method body. The window never
// exceeds the pack read budget, and Truncated reports whether part of the body
// was left out.
func (ix *Index) Snippet(ctx context.Context, opts SnippetOptions) (*Snippet, error) {
	className := strings.TrimSpace(opts.ClassName)
	if className == "" {
		return nil, fmt.Errorf("%w: class name is required", ErrSnippetNotFound)
	}
	version := ix.versionOf(opts.Version)
	members, err := ix.db.VanillaClass(ctx, version, className)
	if err != nil {
		return nil, fmt.Errorf("vanilla: read class %q: %w", className, err)
	}
	record, ok := pickMember(members, opts.Member, opts.Descriptor)
	if !ok {
		return nil, fmt.Errorf("%w: %s %q in %s", ErrSnippetNotFound, "member", opts.Member, className)
	}

	lines := strings.Split(record.Body, "\n")
	total := len(lines)
	if total == 0 {
		total = 1
		lines = []string{""}
	}

	start := opts.StartLine
	if start < 1 {
		start = 1
	}
	if start > total {
		start = total
	}
	maxLines := opts.MaxLines
	if maxLines <= 0 {
		maxLines = ix.maxReadLines
	}
	if maxLines > ix.maxReadLines {
		maxLines = ix.maxReadLines
	}
	end := start + maxLines - 1
	if end > total {
		end = total
	}

	window := make([]string, 0, end-start+1)
	window = append(window, lines[start-1:end]...)

	return &Snippet{
		ClassName:      record.ClassName,
		Package:        record.Package,
		Member:         record.Member,
		MemberKind:     record.MemberKind,
		Signature:      record.Signature,
		Descriptor:     record.Descriptor,
		ObfuscatedName: record.ObfuscatedName,
		SourceFile:     record.SourceFile,
		LineStart:      record.LineStart,
		LineEnd:        record.LineEnd,
		FirstLine:      record.LineStart + start - 1,
		LastLine:       record.LineStart + end - 1,
		TotalLines:     total,
		MaxLines:       maxLines,
		Lines:          window,
		Body:           strings.Join(window, "\n"),
		Truncated:      end < total || start > 1,
		Authority:      ix.authority(version),
		Warning:        PrivateWarning,
	}, nil
}

// pickMember selects the record a snippet request refers to. An empty member
// selects the class chunk, which is the record without a member name.
func pickMember(members []schema.VanillaSource, member, descriptor string) (schema.VanillaSource, bool) {
	want := strings.TrimSpace(member)
	wantDescriptor := strings.TrimSpace(descriptor)

	for _, candidate := range members {
		if wantDescriptor != "" && candidate.Descriptor != wantDescriptor {
			continue
		}
		if want == "" {
			if candidate.Member == "" {
				return candidate, true
			}
			continue
		}
		if candidate.Member == want {
			return candidate, true
		}
	}
	if want == "" && len(members) > 0 {
		return members[0], true
	}
	return schema.VanillaSource{}, false
}

// SearchVanilla opens a local-src pack, runs the first stage lookup and closes
// the pack again.
func SearchVanilla(ctx context.Context, dbPath string, opts SearchOptions) (*SearchResult, error) {
	ix, err := OpenIndex(dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ix.Close() }()
	return ix.Search(ctx, opts)
}

// ReadVanillaSnippet opens a local-src pack, reads one bounded snippet and
// closes the pack again.
func ReadVanillaSnippet(ctx context.Context, dbPath string, opts SnippetOptions) (*Snippet, error) {
	ix, err := OpenIndex(dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ix.Close() }()
	return ix.Snippet(ctx, opts)
}
