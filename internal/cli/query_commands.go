package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/docs"
	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/wiki"
)

// runPacket implements "mc-spec packet".
func runPacket(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("packet")
	var flags queryFlags
	flags.register(fs)
	direction := fs.String("direction", "", "protocol direction filter (clientbound or serverbound)")
	state := fs.String("state", "", "protocol state filter")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	needle := requireNeedle(fs.Args())
	if needle == "" {
		return fail(stderr, flags.json, fmt.Errorf("packet: %w", errMissingArgument))
	}
	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	result, err := engine.LookupPacket(context.Background(), query.PacketQuery{
		Query:     needle,
		Version:   flags.version,
		Direction: *direction,
		State:     *state,
		Limit:     flags.limit,
	})
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printPacketResult(stdout, result)
	return exitOK
}

// printPacketResult renders a packet lookup in a compact human form.
func printPacketResult(w io.Writer, result *query.PacketResult) {
	fmt.Fprintln(w, headline("packet", result.Query, result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		scope := hit.Direction
		if hit.State != "" {
			scope += "/" + hit.State
		}
		line := fmt.Sprintf("  %2d. #%d %s [%s] fields=%d", i+1, hit.PacketID, hit.Name, scope, hit.FieldCount)
		if hit.Score != 0 {
			line += fmt.Sprintf(" score=%.3f", hit.Score)
		}
		fmt.Fprintln(w, line)
		if hit.Summary != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Summary))
		}
	}
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// runRegistry implements "mc-spec registry".
func runRegistry(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("registry")
	var flags queryFlags
	flags.register(fs)
	registry := fs.String("registry", "", "registry type, for example minecraft:item")
	key := fs.String("key", "", "exact registry key")
	protocolID := fs.Int("protocol-id", -1, "match entries that carry this protocol id")
	numericID := fs.Int("numeric-id", -1, "match entries that carry this numeric id")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	needle := requireNeedle(fs.Args())

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	request := query.RegistryQuery{
		Query:    needle,
		Registry: *registry,
		Key:      *key,
		Version:  flags.version,
		Limit:    flags.limit,
	}
	if *protocolID >= 0 {
		value := *protocolID
		request.ProtocolID = &value
	}
	if *numericID >= 0 {
		value := *numericID
		request.NumericID = &value
	}

	result, err := engine.LookupRegistry(context.Background(), request)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printRegistryResult(stdout, result)
	return exitOK
}

// printRegistryResult renders a registry lookup in a compact human form.
func printRegistryResult(w io.Writer, result *query.RegistryResult) {
	label := result.Query
	if result.Key != "" {
		label = result.Key
	}
	if result.Registry != "" {
		label = result.Registry + " " + label
	}
	fmt.Fprintln(w, headline("registry", strings.TrimSpace(label), result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		fmt.Fprintf(w, "  %2d. %s %s numeric=%d protocol=%d\n",
			i+1, hit.Registry, hit.Key, hit.NumericID, hit.ProtocolID)
		if hit.Summary != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Summary))
		}
	}
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// runAPI implements "mc-spec api".
func runAPI(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("api")
	var flags queryFlags
	flags.register(fs)
	module := fs.String("module", "", "restrict to one module: paper, folia, adventure, minimessage, pumpkin")
	deprecated := fs.String("deprecated", "", "restrict to deprecated (true) or current (false) symbols")
	read := fs.String("read", "", "drill into one symbol by id, signature or name")
	offset := fs.Int("offset", 0, "start the body of a drill-down read at this line")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	needle := requireNeedle(fs.Args())
	if needle == "" && strings.TrimSpace(*read) == "" {
		return fail(stderr, flags.json, fmt.Errorf("api: %w", errMissingArgument))
	}

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	if ref := strings.TrimSpace(*read); ref != "" {
		document, err := engine.ReadSymbol(context.Background(), query.SymbolQuery{
			Ref:      ref,
			Module:   *module,
			MaxLines: flags.maxLines,
			Offset:   *offset,
		})
		if err != nil {
			return fail(stderr, flags.json, err)
		}
		if flags.json {
			if err := writeJSON(stdout, document); err != nil {
				return fail(stderr, flags.json, err)
			}
			return exitOK
		}
		printSymbolDocument(stdout, document)
		return exitOK
	}

	deprecatedFilter, err := parseBoolFlag(*deprecated)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	result, err := engine.LookupAPI(context.Background(), query.APIQuery{
		Query:      needle,
		Module:     *module,
		Deprecated: deprecatedFilter,
		Version:    flags.version,
		Limit:      flags.limit,
	})
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printAPIResult(stdout, result)
	return exitOK
}

// printAPIResult renders an API lookup in a compact human form.
func printAPIResult(w io.Writer, result *query.APIResult) {
	fmt.Fprintln(w, headline("api", result.Query, result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		line := fmt.Sprintf("  %2d. [%s] %s", i+1, hit.Module, hit.Signature)
		if hit.Deprecated {
			line += " (deprecated"
			if hit.Replacement != "" {
				line += " -> " + hit.Replacement
			}
			line += ")"
		}
		if hit.Score != 0 {
			line += fmt.Sprintf(" score=%.3f", hit.Score)
		}
		fmt.Fprintln(w, line)
		if hit.Digest != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Digest))
		}
	}
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// runWiki implements "mc-spec wiki".
func runWiki(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("wiki")
	var flags queryFlags
	flags.register(fs)
	page := fs.String("page", "", "wiki page to drill into")
	section := fs.String("section", "", "wiki section to drill into")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	needle := requireNeedle(fs.Args())
	if needle == "" && strings.TrimSpace(*page) == "" {
		return fail(stderr, flags.json, fmt.Errorf("wiki: %w", errMissingArgument))
	}

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	if target := strings.TrimSpace(*page); target != "" {
		chunk, err := engine.ReadWikiSection(context.Background(), query.WikiSectionQuery{
			Page:     target,
			Section:  *section,
			MaxLines: flags.maxLines,
		})
		if err != nil {
			return fail(stderr, flags.json, err)
		}
		if flags.json {
			if err := writeJSON(stdout, chunk); err != nil {
				return fail(stderr, flags.json, err)
			}
			return exitOK
		}
		printWikiSection(stdout, chunk)
		return exitOK
	}

	result, err := engine.SearchWiki(context.Background(), query.WikiQuery{
		Query:   needle,
		Version: flags.version,
		Limit:   flags.limit,
	})
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printWikiResult(stdout, result)
	return exitOK
}

// printWikiResult renders a wiki search in a compact human form.
func printWikiResult(w io.Writer, result *query.WikiResult) {
	fmt.Fprintln(w, headline("wiki", result.Query, result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		fmt.Fprintf(w, "  %2d. %s (%.3f)\n", i+1, hit.Path, hit.Score)
		if hit.Summary != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Summary))
		}
	}
	fmt.Fprintf(w, "attribution: %s\n", result.Attribution)
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// runConstraints implements "mc-spec constraints".
func runConstraints(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("constraints")
	var flags queryFlags
	flags.register(fs)
	platform := fs.String("platform", "", "server core the rules must apply to (folia, paper, vanilla, pumpkinmc)")
	severity := fs.String("severity", "", "restrict to one severity (error, warning, info)")
	category := fs.String("category", "", "restrict to one rule category")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	result, err := engine.CheckConstraints(context.Background(), query.ConstraintQuery{
		Query:    requireNeedle(fs.Args()),
		Platform: *platform,
		Severity: *severity,
		Category: *category,
		Version:  flags.version,
		Limit:    flags.limit,
	})
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printConstraintResult(stdout, result)
	return exitOK
}

// printConstraintResult renders a constraint lookup in a compact human form.
func printConstraintResult(w io.Writer, result *query.ConstraintResult) {
	label := result.Query
	if label == "" {
		label = strings.TrimSpace(result.Platform + " " + result.Category)
	}
	fmt.Fprintln(w, headline("constraints", label, result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		fmt.Fprintf(w, "  %2d. [%s] %s — %s\n", i+1, strings.ToUpper(hit.Severity), hit.ConstraintKey, hit.Title)
		if hit.Body != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Body))
		}
		if hit.Truncated {
			fmt.Fprintln(w, "      (body truncated to the read budget)")
		}
	}
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// printSymbolDocument renders one drill-down documentation body.
func printSymbolDocument(w io.Writer, document *docs.Document) {
	fmt.Fprintf(w, "%s [%s] %s\n", document.Signature, document.Module, authorityLine(document.Authority))
	if document.Deprecated {
		fmt.Fprintf(w, "deprecated: %s (replacement: %s)\n", document.DeprecatedSince, document.Replacement)
	}
	if document.SourceURL != "" {
		fmt.Fprintf(w, "source: %s\n", document.SourceURL)
	}
	fmt.Fprintln(w, "---")
	fmt.Fprintln(w, document.Body)
	if document.Truncated {
		fmt.Fprintf(w, "--- truncated: showing %d of %d lines (read budget %d)\n",
			document.Lines, document.TotalLines, document.MaxReadLines)
	}
	if document.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", document.Notice)
	}
}

// printWikiSection renders one drill-down wiki chunk with its attribution.
func printWikiSection(w io.Writer, chunk *wiki.Section) {
	fmt.Fprintf(w, "%s [%s]\n", chunk.Path, authorityLine(chunk.Authority))
	fmt.Fprintf(w, "source: %s\nlicense: %s\n", chunk.SourceURL, chunk.License)
	fmt.Fprintln(w, "---")
	fmt.Fprintln(w, chunk.Content)
	if chunk.Truncated {
		fmt.Fprintf(w, "--- truncated: showing %d of %d lines (read budget %d)\n",
			chunk.MaxLines, chunk.TotalLines, chunk.MaxLines)
	}
}

// parseBoolFlag turns an optional tri-state boolean flag into a pointer.
func parseBoolFlag(raw string) (*bool, error) {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" || trimmed == "any" {
		return nil, nil
	}
	value, err := strconv.ParseBool(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid boolean %q", raw)
	}
	return &value, nil
}

// oneLine collapses a multi line summary into a single readable line.
func oneLine(text string) string {
	fields := strings.Fields(text)
	joined := strings.Join(fields, " ")
	const maxLen = 160
	if len(joined) <= maxLen {
		return joined
	}
	return joined[:maxLen] + "..."
}
