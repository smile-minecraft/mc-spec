package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/smile-minecraft/mc-spec/internal/cache"
	"github.com/smile-minecraft/mc-spec/internal/diff"
	"github.com/smile-minecraft/mc-spec/internal/mcp"
	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	packsync "github.com/smile-minecraft/mc-spec/internal/sync"
	"github.com/smile-minecraft/mc-spec/internal/vanilla"
)

// openCache resolves the cache handle of a command.
func openCache(dir string) (*cache.Cache, error) {
	if strings.TrimSpace(dir) == "" {
		return cache.Open()
	}
	return cache.New(dir)
}

// runSync implements "mc-spec sync".
func runSync(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("sync")
	var flags queryFlags
	flags.register(fs)
	packs := fs.String("pack", "", "comma separated pack kinds to sync (default core,wiki,docs)")
	force := fs.Bool("force", false, "re-download even when the local copy already matches its digest")
	baseURL := fs.String("base-url", "", "override the release download base URL")
	tag := fs.String("tag", "", "override the release tag (default v<version>)")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	if strings.TrimSpace(flags.version) == "" {
		return fail(stderr, flags.json, fmt.Errorf("sync: --version is required"))
	}

	handle, err := openCache(flags.cacheDir)
	if err != nil {
		return fail(stderr, flags.json, err)
	}

	options := packsync.Options{
		Version: flags.version,
		Force:   *force,
		BaseURL: *baseURL,
		Tag:     *tag,
		Cache:   handle,
	}
	if trimmed := strings.TrimSpace(*packs); trimmed != "" {
		for _, name := range strings.Split(trimmed, ",") {
			kind := schema.PackKind(strings.ToLower(strings.TrimSpace(name)))
			if kind == "" {
				continue
			}
			options.Packs = append(options.Packs, kind)
		}
	}
	if !flags.json {
		options.Progress = func(line string) { fmt.Fprintln(stderr, "  "+line) }
	}

	result, err := packsync.Run(context.Background(), options)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printSyncResult(stdout, result)
	return exitOK
}

// printSyncResult renders one sync run in a compact human form.
func printSyncResult(w io.Writer, result *packsync.Result) {
	fmt.Fprintf(w, "sync %s (tag %s) -> %s\n", result.Version, result.Tag, result.CacheRoot)
	for _, pack := range result.Packs {
		state := "downloaded"
		if pack.Cached {
			state = "cached"
		}
		fmt.Fprintf(w, "  %-5s %s %s (%d bytes, sha256 %s)\n",
			pack.Kind, pack.PackVersion, state, pack.SizeBytes, shortSHA(pack.SHA256))
	}
	for _, skipped := range result.Skipped {
		fmt.Fprintf(w, "  %-5s skipped: %s\n", skipped.Kind, skipped.Reason)
	}
}

// shortSHA abbreviates a digest for human output.
func shortSHA(digest string) string {
	if len(digest) <= 12 {
		return digest
	}
	return digest[:12]
}

// runIndexVanilla implements "mc-spec index-vanilla". The command is local
// only: it downloads and decompiles a large artifact and is therefore never
// exposed as an MCP tool.
func runIndexVanilla(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("index-vanilla")
	var flags queryFlags
	flags.register(fs)
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	if strings.TrimSpace(flags.version) == "" {
		return fail(stderr, flags.json, fmt.Errorf("index-vanilla: --version is required"))
	}

	options := vanilla.IndexOptions{Version: flags.version}
	if !flags.json {
		options.Progress = func(line string) { fmt.Fprintln(stderr, "  "+line) }
	}
	result, err := vanilla.IndexVanilla(context.Background(), options)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, result); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	fmt.Fprintf(stdout, "indexed %s -> %s (%d classes, %d chunks, %d rows)\n",
		result.Version, result.DBPath, result.Classes, result.Chunks, result.Rows)
	return exitOK
}

// runDiffVersion implements "mc-spec diff-version".
func runDiffVersion(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("diff-version")
	var flags queryFlags
	flags.register(fs)
	from := fs.String("from", "", "older Minecraft version")
	to := fs.String("to", "", "newer Minecraft version")
	topic := fs.String("topic", "", "comma separated topics: packets, registries, api")
	topics := fs.String("topics", "", "alias of --topic")
	fromPath := fs.String("from-path", "", "compare against this core pack instead of a synced version")
	toPath := fs.String("to-path", "", "compare against this core pack instead of a synced version")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}

	selectedTopics := strings.TrimSpace(*topic)
	if selectedTopics == "" {
		selectedTopics = strings.TrimSpace(*topics)
	}

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	report, err := engine.DiffVersion(context.Background(), query.DiffQuery{
		FromVersion: *from,
		ToVersion:   *to,
		FromPath:    *fromPath,
		ToPath:      *toPath,
		Topics:      selectedTopics,
	})
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	if flags.json {
		if err := writeJSON(stdout, report); err != nil {
			return fail(stderr, flags.json, err)
		}
		return exitOK
	}
	printDiffReport(stdout, report)
	return exitOK
}

// printDiffReport renders a version comparison in a compact human form.
func printDiffReport(w io.Writer, report *diff.DiffReport) {
	fmt.Fprintf(w, "diff %s -> %s: +%d -%d ~%d (breaking %d)\n",
		report.FromVersion, report.ToVersion,
		report.Summary.Added, report.Summary.Removed, report.Summary.Changed, report.Summary.Breaking)
	for _, section := range []*diff.TopicReport{report.Packets, report.Registries, report.API} {
		if section == nil {
			continue
		}
		fmt.Fprintf(w, "  %-10s +%d -%d ~%d (breaking %d)\n", section.Topic,
			len(section.Added), len(section.Removed), len(section.Changed), len(section.Breaking))
	}
	if len(report.BreakingChanges) > 0 {
		fmt.Fprintln(w, "breaking changes:")
		for _, change := range report.BreakingChanges {
			reason := change.Reason
			if reason == "" {
				reason = string(change.Kind)
			}
			fmt.Fprintf(w, "  - [%s] %s: %s\n", change.Topic, change.Key, reason)
		}
	}
}

// runVanilla implements "mc-spec vanilla".
func runVanilla(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("vanilla")
	var flags queryFlags
	flags.register(fs)
	className := fs.String("class", "", "fully qualified class to search inside or to read from")
	member := fs.String("method", "", "member name to read (implies --read)")
	descriptor := fs.String("descriptor", "", "JVM descriptor that disambiguates overloads")
	read := fs.Bool("read", false, "read a bounded snippet of --class instead of searching")
	startLine := fs.Int("start-line", 0, "first line of the snippet window, one based")
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	needle := requireNeedle(fs.Args())

	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	if *read || strings.TrimSpace(*member) != "" {
		if strings.TrimSpace(*className) == "" {
			return fail(stderr, flags.json, fmt.Errorf("vanilla: --class is required to read a snippet"))
		}
		snippet, err := engine.ReadVanillaSnippet(context.Background(), query.VanillaSnippetQuery{
			ClassName:  *className,
			Member:     *member,
			Descriptor: *descriptor,
			StartLine:  *startLine,
			MaxLines:   flags.maxLines,
			Version:    flags.version,
		})
		if err != nil {
			return fail(stderr, flags.json, err)
		}
		if flags.json {
			if err := writeJSON(stdout, snippet); err != nil {
				return fail(stderr, flags.json, err)
			}
			return exitOK
		}
		printVanillaSnippet(stdout, snippet)
		return exitOK
	}

	if needle == "" && strings.TrimSpace(*className) == "" {
		return fail(stderr, flags.json, fmt.Errorf("vanilla: %w", errMissingArgument))
	}
	result, err := engine.SearchVanilla(context.Background(), query.VanillaQuery{
		Query:   needle,
		Class:   *className,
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
	printVanillaResult(stdout, result)
	return exitOK
}

// printVanillaResult renders a vanilla search in a compact human form.
func printVanillaResult(w io.Writer, result *query.VanillaResult) {
	label := result.Query
	if label == "" {
		label = result.Class
	}
	fmt.Fprintln(w, headline("vanilla", label, result.Version, result.Count, result.Authority))
	for i, hit := range result.Hits {
		fmt.Fprintf(w, "  %2d. %s", i+1, hit.ClassName)
		if hit.Member != "" {
			fmt.Fprintf(w, "#%s", hit.Member)
		}
		if hit.Descriptor != "" {
			fmt.Fprintf(w, " %s", hit.Descriptor)
		}
		if hit.Score != 0 {
			fmt.Fprintf(w, " score=%.3f", hit.Score)
		}
		fmt.Fprintln(w)
		if hit.Signature != "" {
			fmt.Fprintf(w, "      %s\n", oneLine(hit.Signature))
		}
	}
	if result.Warning != "" {
		fmt.Fprintf(w, "warning: %s\n", result.Warning)
	}
	if result.Notice != "" {
		fmt.Fprintf(w, "note: %s\n", result.Notice)
	}
}

// printVanillaSnippet renders one bounded decompiled snippet.
func printVanillaSnippet(w io.Writer, snippet *vanilla.Snippet) {
	fmt.Fprintf(w, "%s [%s]\n", snippet.ClassName, authorityLine(snippet.Authority))
	fmt.Fprintf(w, "lines %d-%d of %d (budget %d)\n",
		snippet.FirstLine, snippet.LastLine, snippet.TotalLines, snippet.MaxLines)
	fmt.Fprintln(w, "---")
	fmt.Fprintln(w, snippet.Body)
	if snippet.Truncated {
		fmt.Fprintln(w, "--- truncated to the read budget")
	}
	if snippet.Warning != "" {
		fmt.Fprintf(w, "warning: %s\n", snippet.Warning)
	}
}

// runMCPWithInput implements "mc-spec mcp": the JSON-RPC 2.0 server over
// stdio, with an injectable stdin so the transport stays testable.
func runMCPWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("mcp")
	var flags queryFlags
	flags.register(fs)
	if !parseFlags(fs, args, stderr) {
		return exitUsage
	}
	engine, err := openEngine(flags)
	if err != nil {
		return fail(stderr, flags.json, err)
	}
	defer func() { _ = engine.Close() }()

	server := mcp.New(engine, Version)
	if err := server.Serve(context.Background(), stdin, stdout); err != nil {
		return fail(stderr, flags.json, err)
	}
	return exitOK
}
