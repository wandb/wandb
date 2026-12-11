// Package leetmcp serves the wandb leet query verbs as the tools of an MCP
// server: one JSON-RPC 2.0 message per line on stdin and stdout.
package leetmcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"

	"github.com/wandb/wandb/core/internal/leet"
	"github.com/wandb/wandb/core/internal/version"
)

// supportedVersions are the MCP protocol versions the server speaks,
// newest first. The server answers initialize with the client's version
// when it is one of them and with the newest of them otherwise.
var supportedVersions = []string{"2025-11-25", "2025-06-18"}

// The JSON-RPC error codes the server replies with.
const (
	errParse          = -32700
	errInvalidRequest = -32600
	errMethodNotFound = -32601
	errInvalidParams  = -32602
)

var (
	capabilities = map[string]any{"tools": map[string]any{}}
	serverInfo   = map[string]any{"name": "wandb-leet", "version": version.Version}
)

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// params are the fields of a request's params the server reads.
type params struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Name            string          `json:"name"`
	Arguments       json.RawMessage `json:"arguments"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve answers the requests read from stdin on stdout until stdin ends,
// noting protocol errors on stderr.
func Serve(stdin io.Reader, stdout, stderr io.Writer) error {
	reader := bufio.NewReader(stdin)
	for {
		line, err := reader.ReadBytes('\n')
		req, resp := parseRequest(line)
		if req != nil {
			resp = respond(req)
		}
		if resp != nil {
			if resp.Error != nil {
				fmt.Fprintf(stderr, "wandb leet mcp: %s\n", resp.Error.Message)
			}
			if err := writeJSON(stdout, resp); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// parseRequest returns the request on one line, or without one the
// response to it: an error, or nil for a blank line or a notification.
func parseRequest(line []byte) (*request, *response) {
	var req request
	switch line = bytes.TrimSpace(line); {
	case len(line) == 0:
		return nil, nil
	case !json.Valid(line):
		return nil, invalid(errParse, "invalid JSON")
	case json.Unmarshal(line, &req) != nil:
		return nil, invalid(errInvalidRequest, "invalid request")
	case len(req.ID) == 0:
		return nil, nil
	}
	return &req, nil
}

// respond returns the response to a request.
func respond(req *request) *response {
	slog.Debug("mcp: request", "method", req.Method, "id", string(req.ID))
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	result, rpcErr := handle(req)
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	return resp
}

// invalid is the response to a message that is not a request, with no id.
func invalid(code int, message string) *response {
	return &response{JSONRPC: "2.0", Error: &rpcError{Code: code, Message: message}}
}

// handle answers one request.
func handle(req *request) (map[string]any, *rpcError) {
	var p params
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &p) != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: "invalid params"}
	}

	var result map[string]any
	switch req.Method {
	case "initialize":
		protocolVersion := supportedVersions[0]
		if slices.Contains(supportedVersions, p.ProtocolVersion) {
			protocolVersion = p.ProtocolVersion
		}
		result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    capabilities,
			"serverInfo":      serverInfo,
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = listTools()
	case "tools/call":
		return callTool(p.Name, p.Arguments)
	default:
		return nil, &rpcError{
			Code:    errMethodNotFound,
			Message: fmt.Sprintf("unknown method %q", req.Method),
		}
	}
	return result, nil
}

// callTool runs a tool and returns its result: the tool's JSON object as
// text and as structuredContent, or with isError the leet.error/1 object.
func callTool(name string, args json.RawMessage) (map[string]any, *rpcError) {
	i := slices.IndexFunc(tools, func(t tool) bool { return t.name == name })
	if i < 0 {
		return nil, &rpcError{Code: errInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
	}

	var out bytes.Buffer
	err := tools[i].run(args, &out)
	if err != nil {
		out.Reset()
		leet.WriteQueryError(&out, err)
	}
	text := strings.TrimSpace(out.String())
	var structured any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	_ = dec.Decode(&structured)
	return map[string]any{
		"content":           []any{map[string]any{"type": "text", "text": text}},
		"structuredContent": structured,
		"isError":           err != nil,
	}, nil
}

// writeJSON writes v as one line of JSON.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
