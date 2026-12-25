package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/smile-minecraft/mc-spec/internal/cli"
	"github.com/smile-minecraft/mc-spec/internal/docs"
	"github.com/smile-minecraft/mc-spec/internal/query"
	"github.com/smile-minecraft/mc-spec/internal/schema"
	"github.com/smile-minecraft/mc-spec/internal/vanilla"
	"github.com/smile-minecraft/mc-spec/internal/wiki"
)

// rpcReply is one decoded JSON-RPC response line.
type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcFailure     `json:"error"`
}

// rpcFailure is the JSON-RPC error object.
type rpcFailure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// toolCallResult is the tools/call payload.
type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

// rpcMessage builds one outbound JSON-RPC request.
func rpcMessage(id int, method string, params any) map[string]any {
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if id > 0 {
		message["id"] = id
	}
	if params != nil {
		message["params"] = params
	}
	return message
}

// mcpSession feeds messages through "mc-spec mcp" and returns the replies keyed
// by request id.
func mcpSession(t *testing.T, cacheDir string, messages []map[string]any) map[int]rpcReply {
	t.Helper()
	var input bytes.Buffer
	for _, message := range messages {
		line, err := json.Marshal(message)
		if err != nil {
			t.Fatalf("encode request: %v", err)
		}
		input.Write(line)
		input.WriteByte('\n')
	}

	var stdout, stderr bytes.Buffer
	code := cli.RunWithInput([]string{"mcp", "--cache-dir", cacheDir}, &input, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("mc-spec mcp exited with %d: %s", code, stderr.String())
	}

	replies := map[int]rpcReply{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var reply rpcReply
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("decode reply %q: %v", line, err)
		}
		if reply.JSONRPC != "2.0" {
			t.Fatalf("reply %q is not JSON-RPC 2.0", line)
		}
		if len(reply.ID) == 0 {
			t.Fatalf("reply %q carries no id", line)
		}
		var id int
		if err := json.Unmarshal(reply.ID, &id); err != nil {
			t.Fatalf("decode reply id %s: %v", string(reply.ID), err)
		}
		replies[id] = reply
	}
	return replies
}

// toolCall builds a tools/call message.
func toolCall(id int, name string, args map[string]any) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	return rpcMessage(id, "tools/call", map[string]any{"name": name, "arguments": args})
}

// decodeTool unwraps a tools/call result into target.
func decodeTool(t *testing.T, replies map[int]rpcReply, id int, target any) toolCallResult {
	t.Helper()
	reply, ok := replies[id]
	if !ok {
		t.Fatalf("no reply for request %d", id)
	}
	if reply.Error != nil {
		t.Fatalf("request %d failed with %d %s", id, reply.Error.Code, reply.Error.Message)
	}
	var result toolCallResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode tools/call result %d: %v\n%s", id, err, string(reply.Result))
	}
	if result.IsError {
		text := ""
		if len(result.Content) > 0 {
			text = result.Content[0].Text
		}
		t.Fatalf("tool call %d reported an error: %s", id, text)
	}
	if len(result.Content) == 0 || result.Content[0].Type != "text" {
		t.Fatalf("tool call %d returned no text content: %s", id, string(reply.Result))
	}
	if target != nil && len(result.StructuredContent) > 0 {
		if err := json.Unmarshal(result.StructuredContent, target); err != nil {
			t.Fatalf("decode structured content %d: %v\n%s", id, err, string(result.StructuredContent))
		}
	}
	return result
}

// TestMCPHandshakeAndToolList covers the MCP handshake and the published tool
// surface.
func TestMCPHandshakeAndToolList(t *testing.T) {
	fx := newFixture(t)

	replies := mcpSession(t, fx.Root, []map[string]any{
		rpcMessage(1, "initialize", map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "mc-spec-tests", "version": "1.0.0"},
		}),
		rpcMessage(0, "notifications/initialized", nil),
		rpcMessage(2, "tools/list", nil),
		rpcMessage(3, "ping", nil),
		rpcMessage(4, "shutdown", nil),
	})

	if len(replies) != 4 {
		t.Fatalf("expected 4 replies (notifications never get one), got %d", len(replies))
	}

	var initResult struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(replies[1].Result, &initResult); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	if initResult.ProtocolVersion != "2024-11-05" {
		t.Fatalf("protocol version = %q", initResult.ProtocolVersion)
	}
	if initResult.ServerInfo.Name != "mc-spec" {
		t.Fatalf("server name = %q, want mc-spec", initResult.ServerInfo.Name)
	}
	if initResult.Capabilities.Tools == nil {
		t.Fatalf("server advertises no tools capability: %+v", initResult.Capabilities)
	}

	var listResult struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(replies[2].Result, &listResult); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	want := []string{
		"spec_sync",
		"spec_lookup_packet",
		"spec_lookup_registry",
		"spec_lookup_api",
		"spec_read_symbol",
		"spec_search_wiki",
		"spec_read_wiki_section",
		"spec_check_constraints",
		"spec_diff_version",
		"spec_search_vanilla",
	}
	if len(listResult.Tools) != len(want) {
		t.Fatalf("published %d tools, want %d", len(listResult.Tools), len(want))
	}
	names := map[string]bool{}
	for _, tool := range listResult.Tools {
		names[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("tool %s has no description", tool.Name)
		}
		if tool.InputSchema == nil || tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s has no object input schema", tool.Name)
		}
	}
	for _, name := range want {
		if !names[name] {
			t.Errorf("tool %s is missing from the published surface", name)
		}
	}
	if names["index-vanilla"] || names["spec_index_vanilla"] || names["index_vanilla"] {
		t.Fatalf("the blocking index-vanilla pipeline must never be exposed over MCP")
	}
	for name := range names {
		if strings.Contains(name, "index") {
			t.Fatalf("unexpected indexing tool %s on the MCP surface", name)
		}
	}

	var pong map[string]any
	if err := json.Unmarshal(replies[3].Result, &pong); err != nil {
		t.Fatalf("decode ping: %v", err)
	}
}

// TestMCPToolCalls covers every query tool of the MCP surface.
func TestMCPToolCalls(t *testing.T) {
	fx := newFixture(t)

	// The diff tool needs a second core pack.
	reports := fx.Root + "/reports-old"
	copyTree(t, repoPath(t, "internal", "ingest", "core", "testdata", "reports"), reports)
	writeFile(t, reports+"/packets.json", oldPacketsFixture)
	fx.addCoreVersion(t, "1.20.4", "0.9.0", reports)

	replies := mcpSession(t, fx.Root, []map[string]any{
		rpcMessage(1, "initialize", map[string]any{"protocolVersion": "2024-11-05"}),
		toolCall(2, "spec_lookup_packet", map[string]any{"query": "give_item", "version": fx.Version, "limit": 5}),
		toolCall(3, "spec_lookup_registry", map[string]any{"registry": "minecraft:block", "key": "minecraft:stone"}),
		toolCall(4, "spec_lookup_api", map[string]any{"query": "sendMessage", "limit": 5}),
		toolCall(5, "spec_read_symbol", map[string]any{"ref": "sendMessage"}),
		toolCall(6, "spec_search_wiki", map[string]any{"query": "handshake", "version": fx.Version}),
		toolCall(7, "spec_read_wiki_section", map[string]any{"page": "Java Edition protocol", "section": "Handshake"}),
		toolCall(8, "spec_check_constraints", map[string]any{"platform": "folia", "version": fx.Version}),
		toolCall(9, "spec_diff_version", map[string]any{"from": "1.20.4", "to": fx.Version, "topics": "packets"}),
		toolCall(10, "spec_search_vanilla", map[string]any{"query": "Level", "version": fx.Version}),
		toolCall(11, "spec_search_vanilla", map[string]any{
			"class":     "net.minecraft.world.level.Level",
			"read":      true,
			"max_lines": 500,
			"version":   fx.Version,
		}),
		toolCall(12, "spec_lookup_packet", map[string]any{"query": "give_item", "limit": 1}),
		rpcMessage(13, "shutdown", nil),
	})

	var packets query.PacketResult
	decodeTool(t, replies, 2, &packets)
	if packets.Count == 0 {
		t.Fatalf("spec_lookup_packet returned no hits: %+v", packets)
	}
	if packets.Authority.Tier != schema.TierPrimary || packets.Authority.License == "" {
		t.Fatalf("spec_lookup_packet authority = %+v", packets.Authority)
	}
	if packets.Limit != 5 {
		t.Fatalf("spec_lookup_packet limit = %d, want 5", packets.Limit)
	}

	var registries query.RegistryResult
	decodeTool(t, replies, 3, &registries)
	if registries.Count != 1 || registries.Hits[0].ProtocolID != 1 {
		t.Fatalf("spec_lookup_registry returned %+v", registries.Hits)
	}

	var apiLookup query.APIResult
	apiText := decodeTool(t, replies, 4, &apiLookup).Content[0].Text
	if apiLookup.Count == 0 {
		t.Fatalf("spec_lookup_api returned no hits: %+v", apiLookup)
	}
	if strings.Contains(apiText, "Documentation line 100") {
		t.Fatalf("spec_lookup_api leaked a documentation body")
	}

	var document docs.Document
	decodeTool(t, replies, 5, &document)
	if document.Lines != schema.DefaultMaxReadLines || !document.Truncated {
		t.Fatalf("spec_read_symbol returned %d lines (truncated=%v), want the %d line ceiling",
			document.Lines, document.Truncated, schema.DefaultMaxReadLines)
	}
	if document.Authority.License == "" {
		t.Fatalf("spec_read_symbol carries no license metadata: %+v", document.Authority)
	}

	var wikiSearch query.WikiResult
	decodeTool(t, replies, 6, &wikiSearch)
	if wikiSearch.Count == 0 {
		t.Fatalf("spec_search_wiki returned no hits: %+v", wikiSearch)
	}
	if !strings.Contains(wikiSearch.Attribution, schema.LicenseWikiCCBYSA) {
		t.Fatalf("spec_search_wiki attribution = %q", wikiSearch.Attribution)
	}
	for _, hit := range wikiSearch.Hits {
		if !strings.Contains(hit.License, schema.LicenseWikiCCBYSA) {
			t.Errorf("spec_search_wiki hit license = %q", hit.License)
		}
		if hit.Page == "" || hit.Section == "" {
			t.Errorf("spec_search_wiki hit carries no page or section: %+v", hit)
		}
	}

	var section wiki.Section
	decodeTool(t, replies, 7, &section)
	if !strings.Contains(section.License, schema.LicenseWikiCCBYSA) {
		t.Fatalf("spec_read_wiki_section license = %q", section.License)
	}
	if !strings.Contains(section.Content, "handshake packet") {
		t.Fatalf("spec_read_wiki_section body = %q", section.Content)
	}

	var constraints query.ConstraintResult
	decodeTool(t, replies, 8, &constraints)
	if constraints.Count == 0 {
		t.Fatalf("spec_check_constraints returned no hits: %+v", constraints)
	}

	var report struct {
		FromVersion string                       `json:"from_version"`
		ToVersion   string                       `json:"to_version"`
		Topics      []string                     `json:"topics"`
		Summary     struct{ Added, Removed int } `json:"summary"`
	}
	decodeTool(t, replies, 9, &report)
	if report.FromVersion != "1.20.4" || report.ToVersion != fx.Version {
		t.Fatalf("spec_diff_version versions = %q -> %q", report.FromVersion, report.ToVersion)
	}
	if len(report.Topics) != 1 || report.Topics[0] != "packets" {
		t.Fatalf("spec_diff_version topics = %v", report.Topics)
	}
	if report.Summary.Added == 0 {
		t.Fatalf("spec_diff_version reported no additions: %+v", report.Summary)
	}

	var vanillaSearch query.VanillaResult
	decodeTool(t, replies, 10, &vanillaSearch)
	if vanillaSearch.Count == 0 {
		t.Fatalf("spec_search_vanilla returned no hits: %+v", vanillaSearch)
	}
	if !vanillaSearch.Authority.LocalOnly || vanillaSearch.Warning == "" {
		t.Fatalf("spec_search_vanilla is not marked local-only: %+v", vanillaSearch)
	}

	var snippet vanilla.Snippet
	decodeTool(t, replies, 11, &snippet)
	if snippet.MaxLines != schema.DefaultMaxReadLines {
		t.Fatalf("spec_search_vanilla read budget = %d, want %d", snippet.MaxLines, schema.DefaultMaxReadLines)
	}
	if len(snippet.Lines) != schema.DefaultMaxReadLines {
		t.Fatalf("spec_search_vanilla returned %d lines, want %d", len(snippet.Lines), schema.DefaultMaxReadLines)
	}
	if !snippet.Truncated || !snippet.Authority.LocalOnly {
		t.Fatalf("spec_search_vanilla snippet = %+v", snippet)
	}

	// The second packet call proves the server keeps no per call state.
	var limited query.PacketResult
	decodeTool(t, replies, 12, &limited)
	if limited.Limit != 1 || limited.Count > 1 {
		t.Fatalf("spec_lookup_packet limit was not applied: %+v", limited)
	}
}

// TestMCPErrors covers the JSON-RPC error paths.
func TestMCPErrors(t *testing.T) {
	fx := newFixture(t)

	var input bytes.Buffer
	input.WriteString("not json at all\n")
	input.WriteString(`{"jsonrpc":"2.0","id":2,"method":"nope"}` + "\n")
	input.WriteString(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"missing_tool","arguments":{}}}` + "\n")
	input.WriteString(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"spec_lookup_packet","arguments":{}}}` + "\n")
	input.WriteString(`{"jsonrpc":"2.0","id":5,"method":"shutdown"}` + "\n")

	var stdout, stderr bytes.Buffer
	code := cli.RunWithInput([]string{"mcp", "--cache-dir", fx.Root}, &input, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("mc-spec mcp exited with %d: %s", code, stderr.String())
	}

	replies := map[int]rpcReply{}
	parseErrors := 0
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var reply rpcReply
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("decode reply %q: %v", line, err)
		}
		if len(reply.ID) == 0 {
			parseErrors++
			if reply.Error == nil || reply.Error.Code != -32700 {
				t.Fatalf("a malformed line must answer with a parse error, got %s", line)
			}
			continue
		}
		var id int
		if err := json.Unmarshal(reply.ID, &id); err != nil {
			t.Fatalf("decode reply id: %v", err)
		}
		replies[id] = reply
	}
	if parseErrors != 1 {
		t.Fatalf("expected exactly one parse error reply, got %d", parseErrors)
	}
	if replies[2].Error == nil || replies[2].Error.Code != -32601 {
		t.Fatalf("an unknown method must answer -32601, got %+v", replies[2].Error)
	}
	if replies[3].Error == nil || replies[3].Error.Code != -32602 {
		t.Fatalf("an unknown tool must answer -32602, got %+v", replies[3].Error)
	}

	// A tool level failure is reported inside the result, not as a protocol error.
	if replies[4].Error != nil {
		t.Fatalf("a tool level failure must not be a JSON-RPC error: %+v", replies[4].Error)
	}
	var toolFailure toolCallResult
	if err := json.Unmarshal(replies[4].Result, &toolFailure); err != nil {
		t.Fatalf("decode tool failure: %v", err)
	}
	if !toolFailure.IsError {
		t.Fatalf("a missing argument must set isError: %s", string(replies[4].Result))
	}
	if len(toolFailure.Content) == 0 || !strings.Contains(toolFailure.Content[0].Text, "required") {
		t.Fatalf("the tool failure carries no actionable message: %s", string(replies[4].Result))
	}
}

// writeFile is a small helper for the tests that mutate a fixture.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
