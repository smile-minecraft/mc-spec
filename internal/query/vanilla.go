package query

import (
	"context"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/schema"
	"github.com/smile-minecraft/mc-spec/internal/vanilla"
)

// VanillaQuery configures the first stage lookup over the strictly local
// decompiled vanilla index.
type VanillaQuery struct {
	// Query is the free text search over classes and members.
	Query string
	// Class restricts the result to the members of one fully qualified class.
	Class string
	// Version narrows the lookup to one Minecraft version.
	Version string
	// Limit caps the number of summaries returned.
	Limit int
}

// VanillaResult is the answer of a vanilla search. It always carries the
// local-only warning, because the decompiled source must never leave the
// machine.
type VanillaResult struct {
	Version   string                   `json:"version"`
	Query     string                   `json:"query"`
	Class     string                   `json:"class,omitempty"`
	Limit     int                      `json:"limit"`
	Count     int                      `json:"count"`
	Hits      []vanilla.SearchHit      `json:"hits"`
	Notice    string                   `json:"notice,omitempty"`
	Warning   string                   `json:"warning"`
	Authority schema.AuthorityMetadata `json:"authority"`
}

// SearchVanilla answers a lookup over the local decompiled index with Top-K
// body free summaries. The bodies are only ever returned by
// ReadVanillaSnippet.
func (e *Engine) SearchVanilla(ctx context.Context, q VanillaQuery) (*VanillaResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := e.vanillaPath()
	if err != nil {
		return nil, err
	}
	version := e.versionOf(q.Version)
	search, err := vanilla.SearchVanilla(ctx, path, vanilla.SearchOptions{
		Version: version,
		Query:   strings.TrimSpace(q.Query),
		Limit:   clampLimit(q.Limit),
		Class:   strings.TrimSpace(q.Class),
	})
	if err != nil {
		return nil, err
	}
	result := &VanillaResult{
		Version:   search.Version,
		Query:     search.Query,
		Class:     strings.TrimSpace(q.Class),
		Limit:     search.Limit,
		Count:     len(search.Hits),
		Hits:      search.Hits,
		Warning:   search.Warning,
		Authority: search.Authority,
	}
	if result.Hits == nil {
		result.Hits = []vanilla.SearchHit{}
	}
	if result.Warning == "" {
		result.Warning = vanilla.PrivateWarning
	}
	if result.Authority.Tier == "" {
		result.Authority.Tier = schema.TierPrimary
	}
	result.Authority.LocalOnly = true
	return result, nil
}

// VanillaSnippetQuery configures the second stage drill-down over the local
// decompiled index.
type VanillaSnippetQuery struct {
	// ClassName is the fully qualified class to read.
	ClassName string
	// Member selects one member. An empty member selects the class chunk.
	Member string
	// Descriptor disambiguates overloads.
	Descriptor string
	// StartLine is the first line of the body window, one based.
	StartLine int
	// MaxLines overrides the drill-down budget, clamped to the engine ceiling.
	MaxLines int
	// Version narrows the lookup to one Minecraft version.
	Version string
}

// ReadVanillaSnippet returns one bounded window of decompiled source. The
// window never exceeds the drill-down budget of the engine, so a single read
// can never dump a whole class into the context.
func (e *Engine) ReadVanillaSnippet(ctx context.Context, q VanillaSnippetQuery) (*vanilla.Snippet, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := e.vanillaPath()
	if err != nil {
		return nil, err
	}
	className := strings.TrimSpace(q.ClassName)
	if className == "" {
		return nil, fmt.Errorf("%w: class name is required", ErrEmptyQuery)
	}
	snippet, err := vanilla.ReadVanillaSnippet(ctx, path, vanilla.SnippetOptions{
		Version:    e.versionOf(q.Version),
		ClassName:  className,
		Member:     strings.TrimSpace(q.Member),
		Descriptor: strings.TrimSpace(q.Descriptor),
		StartLine:  q.StartLine,
		MaxLines:   e.clampLines(q.MaxLines),
	})
	if err != nil {
		return nil, err
	}
	if snippet.Warning == "" {
		snippet.Warning = vanilla.PrivateWarning
	}
	snippet.Authority.LocalOnly = true
	return snippet, nil
}

// vanillaPath resolves the strictly local decompiled index.
func (e *Engine) vanillaPath() (string, error) {
	path, err := e.PackPath(schema.PackVanillaSrc)
	if err != nil {
		return "", fmt.Errorf("%w: vanilla-src index (run \"mc-spec index-vanilla --version %s\")", ErrPackUnavailable, e.version)
	}
	return path, nil
}
