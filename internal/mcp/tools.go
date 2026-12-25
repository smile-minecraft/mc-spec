package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	packsync "github.com/smile-minecraft/mc-spec/internal/sync"
)

// tool is one MCP tool: its published descriptor plus the handler that runs it.
type tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Call        func(ctx context.Context, s *Server, args json.RawMessage) (any, error)
}

// registry returns every tool the server publishes. The blocking
// "index-vanilla" pipeline is intentionally absent: it downloads and decompiles
// a large external artifact and stays a local CLI command.
func (s *Server) registry() []tool {
	return []tool{
		{
			Name:        "spec_sync",
			Description: "Download and verify mc-spec knowledge packs (core, wiki, docs) from GitHub Releases into the local cache. Skips packs whose local copy already matches its SHA-256 unless force is set.",
			InputSchema: objectSchema(map[string]any{
				"version":  stringProp("Minecraft version to sync, for example 1.21."),
				"packs":    arrayProp("Pack kinds to sync. Defaults to core, wiki and docs.", []string{"core", "wiki", "docs"}),
				"force":    boolProp("Re-download even when the local copy already matches its digest."),
				"base_url": stringProp("Override the release download base URL."),
				"tag":      stringProp("Override the release tag. Defaults to v<version>."),
			}, "version"),
			Call: callSync,
		},
		{
			Name:        "spec_lookup_packet",
			Description: "Stage one packet lookup: returns Top-K compact packet summaries (never field bodies) ranked by BM25. Accepts a numeric packet id, an exact name or a free text query.",
			InputSchema: objectSchema(map[string]any{
				"query":     stringProp("Packet id, exact name or free text query."),
				"version":   stringProp("Minecraft version to target. Defaults to the synced version."),
				"direction": enumProp("Protocol direction filter.", "clientbound", "serverbound"),
				"state":     enumProp("Protocol state filter.", "handshake", "status", "login", "configuration", "play"),
				"limit":     intProp("Maximum number of summaries. Defaults to 10, capped at 100."),
			}, "query"),
			Call: callLookupPacket,
		},
		{
			Name:        "spec_lookup_registry",
			Description: "Stage one registry lookup: returns Top-K registry entry summaries by registry type, exact key, protocol id, numeric id or BM25 keyword search.",
			InputSchema: objectSchema(map[string]any{
				"query":       stringProp("Free text keyword search over registry keys and summaries."),
				"registry":    stringProp("Registry type, for example minecraft:item."),
				"key":         stringProp("Exact registry key, for example minecraft:stone. Requires registry."),
				"protocol_id": intProp("Match entries that carry this protocol id."),
				"numeric_id":  intProp("Match entries that carry this numeric id."),
				"version":     stringProp("Minecraft version to target."),
				"limit":       intProp("Maximum number of summaries. Defaults to 10, capped at 100."),
			}),
			Call: callLookupRegistry,
		},
		{
			Name:        "spec_lookup_api",
			Description: "Stage one API lookup: returns Top-K vendor documentation digests (signature, module, deprecation, replacement) without documentation bodies.",
			InputSchema: objectSchema(map[string]any{
				"query":      stringProp("Free text search over the API symbols."),
				"module":     stringProp("Restrict to one module: paper, folia, adventure, minimessage or pumpkin."),
				"deprecated": boolProp("Restrict to deprecated (true) or current (false) symbols."),
				"version":    stringProp("Minecraft version to target."),
				"limit":      intProp("Maximum number of digests. Defaults to 10, capped at 100."),
			}, "query"),
			Call: callLookupAPI,
		},
		{
			Name:        "spec_read_symbol",
			Description: "Stage two API drill-down: returns the documentation of one symbol by id, signature or name, capped at 120 lines per read.",
			InputSchema: objectSchema(map[string]any{
				"ref":       stringProp("Numeric symbol id, signature or simple name."),
				"module":    stringProp("Disambiguate a reference that matches several modules."),
				"max_lines": intProp("Line budget for this read. Clamped to 120."),
				"offset":    intProp("Start the body at this line to page through a long document."),
			}, "ref"),
			Call: callReadSymbol,
		},
		{
			Name:        "spec_search_wiki",
			Description: "Stage one wiki search: returns Top-K section summaries with the source page, section title and the CC BY-SA 3.0 attribution.",
			InputSchema: objectSchema(map[string]any{
				"query":   stringProp("Free text search over the cleaned wiki sections."),
				"version": stringProp("Minecraft version to target."),
				"limit":   intProp("Maximum number of summaries. Defaults to 10, capped at 100."),
			}, "query"),
			Call: callSearchWiki,
		},
		{
			Name:        "spec_read_wiki_section",
			Description: "Stage two wiki drill-down: returns one cleaned Page > Section chunk, capped at 120 lines, always with its source page, section title and CC BY-SA 3.0 attribution.",
			InputSchema: objectSchema(map[string]any{
				"page":      stringProp("Wiki page title, for example Java Edition protocol."),
				"section":   stringProp("Section title inside the page."),
				"max_lines": intProp("Line budget for this read. Clamped to 120."),
			}, "page"),
			Call: callReadWikiSection,
		},
		{
			Name:        "spec_check_constraints",
			Description: "Query the curated core constraint rules (Folia threading, Paper API, data component migrations) by platform, severity, category or keyword.",
			InputSchema: objectSchema(map[string]any{
				"query":    stringProp("Free text search over the curated rules."),
				"platform": stringProp("Server core the rules must apply to, for example folia, paper, vanilla or pumpkinmc."),
				"severity": enumProp("Restrict to one severity.", "error", "warning", "info"),
				"category": stringProp("Restrict to one rule category."),
				"version":  stringProp("Minecraft version to target."),
				"limit":    intProp("Maximum number of rules. Defaults to 10, capped at 100."),
			}),
			Call: callCheckConstraints,
		},
		{
			Name:        "spec_diff_version",
			Description: "Compare two core packs of the local cache and report added, removed, changed and breaking differences for packets, registries and API symbols.",
			InputSchema: objectSchema(map[string]any{
				"from":   stringProp("Older Minecraft version."),
				"to":     stringProp("Newer Minecraft version. Defaults to the synced version."),
				"topics": stringProp("Comma separated topics: packets, registries, api. Defaults to every topic."),
			}, "from"),
			Call: callDiffVersion,
		},
		{
			Name:        "spec_search_vanilla",
			Description: "Search the strictly local decompiled vanilla index for class and method summaries. Pass read=true (or method) to drill into one bounded snippet of at most 120 lines. Results are local-only.",
			InputSchema: objectSchema(map[string]any{
				"query":      stringProp("Free text search over the indexed classes and members."),
				"class":      stringProp("Fully qualified class name to search inside or to read from."),
				"method":     stringProp("Member name to read. Implies read=true."),
				"descriptor": stringProp("JVM descriptor that disambiguates overloads."),
				"read":       boolProp("Read a bounded snippet of class instead of searching."),
				"start_line": intProp("First line of the snippet window, one based."),
				"max_lines":  intProp("Line budget for this read. Clamped to 120."),
				"version":    stringProp("Minecraft version to target."),
				"limit":      intProp("Maximum number of summaries. Defaults to 10, capped at 100."),
			}),
			Call: callSearchVanilla,
		},
	}
}

// toolDescriptors renders the tools/list payload.
func (s *Server) toolDescriptors() []map[string]any {
	descriptors := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		descriptors = append(descriptors, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": t.InputSchema,
		})
	}
	return descriptors
}

// objectSchema builds a JSON Schema object.
func objectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// stringProp builds a string property.
func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// intProp builds an integer property.
func intProp(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

// boolProp builds a boolean property.
func boolProp(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

// enumProp builds a string property restricted to values.
func enumProp(description string, values ...string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
		"enum":        values,
	}
}

// arrayProp builds an array of strings property.
func arrayProp(description string, values []string) map[string]any {
	property := map[string]any{
		"type":        "array",
		"description": description,
		"items":       map[string]any{"type": "string"},
	}
	if len(values) > 0 {
		property["items"] = map[string]any{"type": "string", "enum": values}
	}
	return property
}

// decodeArgs unmarshals tool arguments into target. Empty or null arguments
// leave the target untouched.
func decodeArgs(raw json.RawMessage, target any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if err := json.Unmarshal(trimmed, target); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// intValue resolves an optional integer argument.
func intValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

// syncArgs is the spec_sync payload.
type syncArgs struct {
	Version string   `json:"version"`
	Packs   []string `json:"packs"`
	Force   bool     `json:"force"`
	BaseURL string   `json:"base_url"`
	Tag     string   `json:"tag"`
}

// callSync runs one sync against the release manifest.
func callSync(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args syncArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Version) == "" {
		return nil, fmt.Errorf("version is required")
	}
	packs := make([]schema.PackKind, 0, len(args.Packs))
	for _, name := range args.Packs {
		packs = append(packs, schema.PackKind(strings.ToLower(strings.TrimSpace(name))))
	}
	return packsync.Run(ctx, packsync.Options{
		Version: args.Version,
		Packs:   packs,
		Force:   args.Force,
		BaseURL: args.BaseURL,
		Tag:     args.Tag,
		Cache:   s.engine.Cache(),
	})
}

// packetArgs is the spec_lookup_packet payload.
type packetArgs struct {
	Query     string `json:"query"`
	Version   string `json:"version"`
	Direction string `json:"direction"`
	State     string `json:"state"`
	Limit     *int   `json:"limit"`
}

// callLookupPacket runs the stage one packet lookup.
func callLookupPacket(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args packetArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Query) == "" {
		return nil, fmt.Errorf("query is required")
	}
	return s.engine.LookupPacket(ctx, query.PacketQuery{
		Query:     args.Query,
		Version:   args.Version,
		Direction: args.Direction,
		State:     args.State,
		Limit:     intValue(args.Limit),
	})
}

// registryArgs is the spec_lookup_registry payload.
type registryArgs struct {
	Query      string `json:"query"`
	Registry   string `json:"registry"`
	Key        string `json:"key"`
	ProtocolID *int   `json:"protocol_id"`
	NumericID  *int   `json:"numeric_id"`
	Version    string `json:"version"`
	Limit      *int   `json:"limit"`
}

// callLookupRegistry runs the stage one registry lookup.
func callLookupRegistry(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args registryArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	return s.engine.LookupRegistry(ctx, query.RegistryQuery{
		Query:      args.Query,
		Registry:   args.Registry,
		Key:        args.Key,
		ProtocolID: args.ProtocolID,
		NumericID:  args.NumericID,
		Version:    args.Version,
		Limit:      intValue(args.Limit),
	})
}

// apiArgs is the spec_lookup_api payload.
type apiArgs struct {
	Query      string `json:"query"`
	Module     string `json:"module"`
	Deprecated *bool  `json:"deprecated"`
	Version    string `json:"version"`
	Limit      *int   `json:"limit"`
}

// callLookupAPI runs the stage one API lookup.
func callLookupAPI(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args apiArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Query) == "" {
		return nil, fmt.Errorf("query is required")
	}
	return s.engine.LookupAPI(ctx, query.APIQuery{
		Query:      args.Query,
		Module:     args.Module,
		Deprecated: args.Deprecated,
		Version:    args.Version,
		Limit:      intValue(args.Limit),
	})
}

// symbolArgs is the spec_read_symbol payload.
type symbolArgs struct {
	Ref      string `json:"ref"`
	Module   string `json:"module"`
	MaxLines *int   `json:"max_lines"`
	Offset   int    `json:"offset"`
}

// callReadSymbol runs the stage two API drill-down.
func callReadSymbol(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args symbolArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Ref) == "" {
		return nil, fmt.Errorf("ref is required")
	}
	return s.engine.ReadSymbol(ctx, query.SymbolQuery{
		Ref:      args.Ref,
		Module:   args.Module,
		MaxLines: intValue(args.MaxLines),
		Offset:   args.Offset,
	})
}

// wikiSearchArgs is the spec_search_wiki payload.
type wikiSearchArgs struct {
	Query   string `json:"query"`
	Version string `json:"version"`
	Limit   *int   `json:"limit"`
}

// callSearchWiki runs the stage one wiki search.
func callSearchWiki(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args wikiSearchArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Query) == "" {
		return nil, fmt.Errorf("query is required")
	}
	return s.engine.SearchWiki(ctx, query.WikiQuery{
		Query:   args.Query,
		Version: args.Version,
		Limit:   intValue(args.Limit),
	})
}

// wikiSectionArgs is the spec_read_wiki_section payload.
type wikiSectionArgs struct {
	Page     string `json:"page"`
	Section  string `json:"section"`
	MaxLines *int   `json:"max_lines"`
}

// callReadWikiSection runs the stage two wiki drill-down.
func callReadWikiSection(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args wikiSectionArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Page) == "" {
		return nil, fmt.Errorf("page is required")
	}
	return s.engine.ReadWikiSection(ctx, query.WikiSectionQuery{
		Page:     args.Page,
		Section:  args.Section,
		MaxLines: intValue(args.MaxLines),
	})
}

// constraintArgs is the spec_check_constraints payload.
type constraintArgs struct {
	Query    string `json:"query"`
	Platform string `json:"platform"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Version  string `json:"version"`
	Limit    *int   `json:"limit"`
}

// callCheckConstraints runs a constraint rule lookup.
func callCheckConstraints(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args constraintArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	return s.engine.CheckConstraints(ctx, query.ConstraintQuery{
		Query:    args.Query,
		Platform: args.Platform,
		Severity: args.Severity,
		Category: args.Category,
		Version:  args.Version,
		Limit:    intValue(args.Limit),
	})
}

// diffArgs is the spec_diff_version payload.
type diffArgs struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Topics string `json:"topics"`
}

// callDiffVersion compares two core packs.
func callDiffVersion(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args diffArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.From) == "" {
		return nil, fmt.Errorf("from is required")
	}
	return s.engine.DiffVersion(ctx, query.DiffQuery{
		FromVersion: args.From,
		ToVersion:   args.To,
		Topics:      args.Topics,
	})
}

// vanillaArgs is the spec_search_vanilla payload.
type vanillaArgs struct {
	Query      string `json:"query"`
	Class      string `json:"class"`
	Method     string `json:"method"`
	Descriptor string `json:"descriptor"`
	Read       bool   `json:"read"`
	StartLine  int    `json:"start_line"`
	MaxLines   *int   `json:"max_lines"`
	Version    string `json:"version"`
	Limit      *int   `json:"limit"`
}

// callSearchVanilla searches the local decompiled index, or reads one bounded
// snippet when the caller asks for a class or member body.
func callSearchVanilla(ctx context.Context, s *Server, raw json.RawMessage) (any, error) {
	var args vanillaArgs
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.Read || strings.TrimSpace(args.Method) != "" {
		if strings.TrimSpace(args.Class) == "" {
			return nil, fmt.Errorf("class is required to read a vanilla snippet")
		}
		return s.engine.ReadVanillaSnippet(ctx, query.VanillaSnippetQuery{
			ClassName:  args.Class,
			Member:     args.Method,
			Descriptor: args.Descriptor,
			StartLine:  args.StartLine,
			MaxLines:   intValue(args.MaxLines),
			Version:    args.Version,
		})
	}
	return s.engine.SearchVanilla(ctx, query.VanillaQuery{
		Query:   args.Query,
		Class:   args.Class,
		Version: args.Version,
		Limit:   intValue(args.Limit),
	})
}
