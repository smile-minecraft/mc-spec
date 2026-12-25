// Package mcp serves the mc-spec query engine over the Model Context Protocol.
//
// The transport is newline delimited JSON-RPC 2.0 over stdio, implemented with
// the Go standard library only: no MCP SDK, no third party dependency. The
// server answers the handshake methods (initialize, notifications/initialized,
// ping), publishes its tool surface through tools/list and executes tools
// through tools/call.
//
// Every tool is a thin adapter over internal/query, so the CLI and the MCP
// server always return the same shapes, the same authority tier and the same
// 120 line drill-down budget. The blocking "index-vanilla" pipeline is
// deliberately absent from the tool surface: it downloads and decompiles a
// large external artifact and stays a local CLI command.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/smile-minecraft/mc-spec/internal/query"
)

// Protocol constants.
const (
	// ProtocolVersion is the MCP revision this server implements.
	ProtocolVersion = "2024-11-05"
	// ServerName is reported in serverInfo.
	ServerName = "mc-spec"
	// DefaultServerVersion is used when the caller passes no build version.
	DefaultServerVersion = "0.1.0"
)

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// errStop is the sentinel that ends the read loop after "shutdown".
var errStop = errors.New("mcp: shutdown requested")

// Server answers MCP requests with the shared query engine.
type Server struct {
	engine  *query.Engine
	version string
	tools   []tool
}

// New returns a server bound to engine.
func New(engine *query.Engine, version string) *Server {
	if version == "" {
		version = DefaultServerVersion
	}
	server := &Server{engine: engine, version: version}
	server.tools = server.registry()
	return server
}

// Tools returns the names of the registered tools in registration order.
func (s *Server) Tools() []string {
	names := make([]string, 0, len(s.tools))
	for _, t := range s.tools {
		names = append(names, t.Name)
	}
	return names
}

// request is one inbound JSON-RPC message.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// response is one outbound JSON-RPC message.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Error implements the error interface so a failed call can travel through the
// dispatch helpers.
func (e *rpcError) Error() string { return fmt.Sprintf("mcp: %d %s", e.Code, e.Message) }

// Serve reads newline delimited JSON-RPC messages from in and writes the
// responses to out until the stream ends or a shutdown request arrives.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	writer := bufio.NewWriter(out)

	for {
		if err := ctx.Err(); err != nil {
			_ = writer.Flush()
			return err
		}
		line, readErr := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			stop, err := s.handleMessage(ctx, trimmed, writer)
			if flushErr := writer.Flush(); flushErr != nil {
				return flushErr
			}
			if err != nil && !errors.Is(err, errStop) {
				return err
			}
			if stop || errors.Is(err, errStop) {
				return nil
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// handleMessage dispatches one inbound message and reports whether the server
// should stop.
func (s *Server) handleMessage(ctx context.Context, line []byte, out io.Writer) (bool, error) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return false, writeResponse(out, response{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: codeParseError, Message: "invalid JSON: " + err.Error()},
		})
	}
	if req.Method == "" {
		return false, writeResponse(out, response{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: codeInvalidRequest, Message: "missing method"},
		})
	}
	// A message without an id is a notification: it never gets a response.
	if isNotification(req.ID) {
		return req.Method == "shutdown", nil
	}

	result, rpcErr := s.dispatch(ctx, &req)
	reply := response{JSONRPC: "2.0", ID: req.ID}
	if rpcErr != nil {
		reply.Error = rpcErr
	} else {
		reply.Result = result
	}
	if err := writeResponse(out, reply); err != nil {
		return false, err
	}
	return req.Method == "shutdown", nil
}

// dispatch routes one request to its handler.
func (s *Server) dispatch(ctx context.Context, req *request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return s.initialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.toolDescriptors()}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	case "shutdown":
		return map[string]any{}, nil
	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: "unknown method " + req.Method}
	}
}

// initializeParams is the client half of the handshake.
type initializeParams struct {
	ProtocolVersion string `json:"protocolVersion"`
}

// initialize answers the MCP handshake.
func (s *Server) initialize(raw json.RawMessage) any {
	params := initializeParams{}
	_ = json.Unmarshal(raw, &params)
	version := ProtocolVersion
	if params.ProtocolVersion != "" {
		version = params.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    ServerName,
			"version": s.version,
		},
		"instructions": "Two stage mc-spec knowledge lookup: search first (Top-K summaries only), " +
			"then drill down with the read_* tools, which are capped at 120 lines per read. " +
			"Every response carries its authority tier and license.",
	}
}

// callParams is the tools/call payload.
type callParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// callTool executes one registered tool.
func (s *Server) callTool(ctx context.Context, raw json.RawMessage) (any, *rpcError) {
	params := callParams{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "invalid params: " + err.Error()}
		}
	}
	if params.Name == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "tool name is required"}
	}
	for _, t := range s.tools {
		if t.Name != params.Name {
			continue
		}
		payload, err := t.Call(ctx, s, params.Arguments)
		if err != nil {
			return toolResult(fmt.Sprintf("%v", err), nil, true), nil
		}
		text, marshalErr := json.MarshalIndent(payload, "", "  ")
		if marshalErr != nil {
			return toolResult("cannot encode result: "+marshalErr.Error(), nil, true), nil
		}
		return toolResult(string(text), payload, false), nil
	}
	return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool " + params.Name}
}

// toolResult renders a tools/call result. Tool failures are reported inside the
// result with isError, as the MCP specification requires, so a model can see
// the message instead of losing the whole turn.
func toolResult(text string, structured any, isError bool) any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
	if structured != nil {
		result["structuredContent"] = structured
	}
	return result
}

// isNotification reports whether an id is absent, which makes the message a
// notification.
func isNotification(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) == 0 || string(trimmed) == "null"
}

// writeResponse encodes one response as a single JSON line.
func writeResponse(out io.Writer, reply response) error {
	data, err := json.Marshal(reply)
	if err != nil {
		return fmt.Errorf("mcp: encode response: %w", err)
	}
	if _, err := out.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("mcp: write response: %w", err)
	}
	return nil
}
