// Package leetmcp serves the wandb leet query verbs as the tools of an MCP
// server: one JSON-RPC 2.0 message per line on stdin and stdout.
package leetmcp

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/errgroup"

	"github.com/wandb/wandb/core/internal/leet"
	"github.com/wandb/wandb/core/internal/version"
)

// supportedVersions are the MCP protocol versions the server speaks,
// newest first.
var supportedVersions = []string{"2026-07-28", "2025-11-25", "2025-06-18"}

// legacyVersions are the supported versions with an initialize handshake.
// The server answers initialize with the client's version when it is one
// of them and with the newest of them otherwise.
var legacyVersions = supportedVersions[1:]

// The JSON-RPC error codes the server replies with.
const (
	errParse              = -32700
	errInvalidRequest     = -32600
	errMethodNotFound     = -32601
	errInvalidParams      = -32602
	errResourceNotFound   = -32002
	errUnsupportedVersion = -32022
)

var (
	capabilities = map[string]any{"tools": map[string]any{}, "resources": map[string]any{}}
	serverInfo   = map[string]any{"name": "wandb-leet", "version": version.Version}
)

// The LEET panel: the MCP App that renders the result of leet_view in a
// client that declared the extension io.modelcontextprotocol/ui.
const (
	panelURI      = "ui://leet/panel"
	panelMIMEType = "text/html;profile=mcp-app"
)

var panelMeta = map[string]any{"ui": map[string]any{"prefersBorder": true}}

// panelHTML is the panel's HTML, which draws the runs and charts it reads
// through leet_history calls that the client proxies to this server.
//
//go:embed panel.html
var panelHTML string

// server answers the requests of one client.
type server struct {
	// baseURL is the URL of the W&B server whose URLs the tools read, or
	// "" when they read local runs only.
	baseURL string

	// appURLs are the URL prefixes of the W&B app pages of that server,
	// such as https://wandb.ai, which name it too.
	appURLs []string

	// apps is whether the client declared in initialize that it renders
	// MCP Apps.
	apps atomic.Bool
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// params are the fields of a request's params the server reads.
type params struct {
	Meta struct {
		ProtocolVersion    string          `json:"io.modelcontextprotocol/protocolVersion"`
		ClientCapabilities json.RawMessage `json:"io.modelcontextprotocol/clientCapabilities"`
	} `json:"_meta"`
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    json.RawMessage `json:"capabilities"`
	Name            string          `json:"name"`
	Arguments       json.RawMessage `json:"arguments"`
	URI             string          `json:"uri"`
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
	Data    any    `json:"data,omitempty"`
}

// maxToolCalls is how many tool calls the server runs at a time.
const maxToolCalls = 8

// Serve answers the requests read from stdin on stdout until stdin ends,
// noting protocol errors on stderr. A tool call is answered when it is
// done, so that a slow one holds up no other request. The tools read the
// W&B URLs of the server at baseURL and of its app pages under the appURLs
// prefixes, or none when baseURL is empty.
func Serve(stdin io.Reader, stdout, stderr io.Writer, baseURL string, appURLs []string) error {
	slices.SortFunc(appURLs, func(a, b string) int { return len(b) - len(a) })
	s := &server{baseURL: strings.TrimSuffix(baseURL, "/"), appURLs: appURLs}

	var mu sync.Mutex
	write := func(resp *response) error {
		if resp == nil {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if resp.Error != nil {
			fmt.Fprintf(stderr, "wandb leet mcp: %s\n", resp.Error.Message)
		}
		return writeJSON(stdout, resp)
	}
	var calls errgroup.Group
	slots := make(chan struct{}, maxToolCalls)

	reader := bufio.NewReader(stdin)
	for {
		line, err := reader.ReadBytes('\n')
		req, resp := parseRequest(line)
		switch {
		case req == nil:
		case req.Method == "tools/call":
			calls.Go(func() error {
				slots <- struct{}{}
				defer func() { <-slots }()
				return write(s.respond(req))
			})
		default:
			resp = s.respond(req)
		}
		if err := write(resp); err != nil {
			return err
		}
		if errors.Is(err, io.EOF) {
			return calls.Wait()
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
func (s *server) respond(req *request) *response {
	slog.Debug("mcp: request", "method", req.Method, "id", string(req.ID))
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	result, rpcErr := s.handle(req)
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

// handle answers one request. A request carrying the protocol version of
// the 2026-07-28 revision in its _meta gets that revision's result fields.
func (s *server) handle(req *request) (map[string]any, *rpcError) {
	p, rpcErr := parseParams(req.Params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := checkMeta(req.Method, p); rpcErr != nil {
		return nil, rpcErr
	}

	modern := p.Meta.ProtocolVersion != ""
	apps := s.apps.Load()
	if modern {
		apps = rendersApps(p.Meta.ClientCapabilities)
	}
	var result map[string]any
	switch req.Method {
	case "initialize":
		s.apps.Store(rendersApps(p.Capabilities))
		protocolVersion := legacyVersions[0]
		if slices.Contains(legacyVersions, p.ProtocolVersion) {
			protocolVersion = p.ProtocolVersion
		}
		result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    capabilities,
			"serverInfo":      serverInfo,
		}
	case "server/discover":
		result = map[string]any{
			"supportedVersions": supportedVersions,
			"capabilities":      capabilities,
		}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = listTools(apps)
	case "tools/call":
		if result, rpcErr = s.callTool(p.Name, p.Arguments); rpcErr != nil {
			return nil, rpcErr
		}
	case "resources/list":
		result = map[string]any{"resources": panelResources(apps)}
	case "resources/templates/list":
		result = map[string]any{"resourceTemplates": []any{}}
	case "resources/read":
		if result, rpcErr = readResource(apps, modern, p.URI); rpcErr != nil {
			return nil, rpcErr
		}
	default:
		return nil, &rpcError{
			Code:    errMethodNotFound,
			Message: fmt.Sprintf("unknown method %q", req.Method),
		}
	}
	if modern {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{"io.modelcontextprotocol/serverInfo": serverInfo}
		// Every result but a tool's must say how long a client may cache it.
		if req.Method != "tools/call" {
			result["ttlMs"], result["cacheScope"] = 0, "private"
		}
	}
	return result, nil
}

// checkMeta returns an error for a request of the 2026-07-28 revision, or
// any server/discover, whose _meta lacks the protocol version or the
// client's capabilities.
func checkMeta(method string, p params) *rpcError {
	modern := p.Meta.ProtocolVersion != ""
	if (modern || method == "server/discover") &&
		(!modern || len(p.Meta.ClientCapabilities) == 0) {
		return &rpcError{
			Code:    errInvalidParams,
			Message: "_meta needs a protocol version and client capabilities",
		}
	}
	return nil
}

// parseParams decodes a request's params. A request that carries a
// protocol version in its _meta must carry one the server speaks.
func parseParams(raw json.RawMessage) (params, *rpcError) {
	var p params
	if len(raw) > 0 && json.Unmarshal(raw, &p) != nil {
		return p, &rpcError{Code: errInvalidParams, Message: "invalid params"}
	}
	if v := p.Meta.ProtocolVersion; v != "" && !slices.Contains(supportedVersions, v) {
		return p, &rpcError{
			Code:    errUnsupportedVersion,
			Message: "unsupported protocol version",
			Data:    map[string]any{"supported": supportedVersions, "requested": v},
		}
	}
	return p, nil
}

// panelResources is the list of resources/list: the panel for a client
// that renders apps, else nothing.
func panelResources(apps bool) []any {
	if !apps {
		return []any{}
	}
	return []any{map[string]any{
		"uri":         panelURI,
		"name":        "leet_panel",
		"description": "Charts of the runs that leet_view listed.",
		"mimeType":    panelMIMEType,
		"_meta":       panelMeta,
	}}
}

// readResource answers resources/read: the panel's HTML for a client that
// renders apps, else Resource not found with the code of the client's
// protocol revision.
func readResource(apps, modern bool, uri string) (map[string]any, *rpcError) {
	if !apps || uri != panelURI {
		code := errResourceNotFound
		if modern {
			code = errInvalidParams
		}
		return nil, &rpcError{
			Code:    code,
			Message: "Resource not found",
			Data:    map[string]any{"uri": uri},
		}
	}
	return map[string]any{"contents": []any{map[string]any{
		"uri":      panelURI,
		"mimeType": panelMIMEType,
		"text":     panelHTML,
		"_meta":    panelMeta,
	}}}, nil
}

// rendersApps is whether a client's capabilities declare the MCP Apps
// extension for the panel's MIME type.
func rendersApps(capabilities json.RawMessage) bool {
	var c struct {
		Extensions struct {
			UI struct {
				MIMETypes []string `json:"mimeTypes"`
			} `json:"io.modelcontextprotocol/ui"`
		} `json:"extensions"`
	}
	_ = json.Unmarshal(capabilities, &c)
	return slices.Contains(c.Extensions.UI.MIMETypes, panelMIMEType)
}

// callTool runs a tool and returns its result: the tool's JSON object as
// text and as structuredContent, or with isError the leet.error/1 object.
// The text of a tool with a panel leaves out what only the panel reads.
func (s *server) callTool(name string, args json.RawMessage) (map[string]any, *rpcError) {
	i := slices.IndexFunc(tools, func(t tool) bool { return t.name == name })
	if i < 0 {
		return nil, &rpcError{Code: errInvalidParams, Message: fmt.Sprintf("unknown tool %q", name)}
	}

	var out bytes.Buffer
	err := tools[i].run(s, args, &out)
	if err != nil {
		out.Reset()
		leet.WriteQueryError(&out, err)
	}
	text := strings.TrimSpace(out.String())
	var structured any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	_ = dec.Decode(&structured)
	// The panel draws structuredContent. The model reads the view and the
	// listing without its runs.
	if view, ok := structured.(map[string]any); ok && tools[i].ui != "" && err == nil {
		runs, _ := view["runs"].(map[string]any)
		listing := maps.Clone(runs)
		delete(listing, "runs")
		brief, _ := json.Marshal(map[string]any{
			"schema": view["schema"], "view": view["view"], "runs": listing,
		})
		text = string(brief)
	}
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
