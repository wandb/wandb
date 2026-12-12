package leetmcp_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/leet"
	"github.com/wandb/wandb/core/internal/leetmcp"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
	`"io.modelcontextprotocol/clientCapabilities":{}}`

// serve answers the request lines on a fresh server, which must stop at the
// end of its input without an error, and returns the decoded responses.
func serve(t *testing.T, lines ...string) []map[string]any {
	t.Helper()
	return serveWith(t, "", nil, lines...)
}

// serveWith is serve on a server reading the W&B URLs of baseURL and of
// its app pages under the appURLs prefixes.
func serveWith(t *testing.T, baseURL string, appURLs []string, lines ...string) []map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader(strings.Join(lines, "\n") + "\n")
	require.NoError(t, leetmcp.Serve(stdin, &stdout, &stderr, baseURL, appURLs))

	var responses []map[string]any
	for line := range strings.Lines(stdout.String()) {
		var resp map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &resp), line)
		responses = append(responses, resp)
	}
	return responses
}

func result(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	require.Nil(t, resp["error"])
	return resp["result"].(map[string]any)
}

func rpcError(t *testing.T, resp map[string]any) map[string]any {
	t.Helper()
	require.Nil(t, resp["result"])
	return resp["error"].(map[string]any)
}

func TestServe_LegacyHandshake(t *testing.T) {
	resps := serve(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25",`+
			`"capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2026-07-28"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
	)
	require.Len(t, resps, 3)

	initialize := result(t, resps[0])
	assert.Equal(t, "2025-11-25", initialize["protocolVersion"])
	assert.Equal(t, "wandb-leet", initialize["serverInfo"].(map[string]any)["name"])
	assert.Equal(t, "2025-11-25", result(t, resps[1])["protocolVersion"])
	assert.NotContains(t, result(t, resps[2]), "resultType")

	byName := make(map[string]map[string]any)
	for _, tool := range result(t, resps[2])["tools"].([]any) {
		tool := tool.(map[string]any)
		byName[tool["name"].(string)] = tool
		props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for name, prop := range props {
			assert.NotEmpty(t, prop.(map[string]any)["description"], tool["name"], name)
		}
	}

	history := byName["leet_history"]["inputSchema"].(map[string]any)
	props := history["properties"].(map[string]any)
	assert.Equal(t, "array", props["keys"].(map[string]any)["type"])
	assert.Equal(t, map[string]any{"type": "string"}, props["keys"].(map[string]any)["items"])
	assert.Equal(t, "integer", props["bins"].(map[string]any)["type"])
	assert.Equal(t, "integer", props["min_step"].(map[string]any)["type"])
	assert.Contains(t, props, "run")
	assert.NotContains(t, props, "follow")
	assert.Equal(t, []any{"keys"}, history["required"])
	assert.Equal(t, map[string]any{
		"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false,
	}, byName["leet_history"]["annotations"])

	runs := byName["leet_runs"]["inputSchema"].(map[string]any)
	assert.NotContains(t, runs["properties"], "run")
	assert.NotContains(t, runs, "required")

	session := byName["leet_session"]["inputSchema"].(map[string]any)
	method := session["properties"].(map[string]any)["method"].(map[string]any)
	assert.ElementsMatch(t, leet.ControlMethods, method["enum"])
	assert.Equal(t, []any{"method"}, session["required"])
	assert.Equal(t, false, byName["leet_session"]["annotations"].(map[string]any)["readOnlyHint"])
}

func TestServe_ModernRequests(t *testing.T) {
	runsArgs, _ := json.Marshal(map[string]any{"path": t.TempDir()})
	resps := serve(t,
		`{"jsonrpc":"2.0","id":"a","method":"server/discover","params":{`+modernMeta+`}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping","params":{"_meta":`+
			`{"io.modelcontextprotocol/protocolVersion":"1900-01-01",`+
			`"io.modelcontextprotocol/clientCapabilities":{}}}}`,
		// Last: a tool call is answered when it is done, after later requests.
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"leet_runs",`+
			`"arguments":`+string(runsArgs)+`,`+modernMeta+`}}`,
	)
	require.Len(t, resps, 3)
	supported := []any{"2026-07-28", "2025-11-25", "2025-06-18"}

	assert.Equal(t, "a", resps[0]["id"])
	discover := result(t, resps[0])
	assert.Equal(t, supported, discover["supportedVersions"])
	assert.Equal(t, "complete", discover["resultType"])
	assert.EqualValues(t, 0, discover["ttlMs"])
	assert.Equal(t, "private", discover["cacheScope"])
	serverInfo := discover["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"]
	assert.Equal(t, "wandb-leet", serverInfo.(map[string]any)["name"])

	rpcErr := rpcError(t, resps[1])
	assert.EqualValues(t, -32022, rpcErr["code"])
	assert.Equal(t, supported, rpcErr["data"].(map[string]any)["supported"])

	call := result(t, resps[2])
	assert.Equal(t, "complete", call["resultType"])
	assert.Equal(t, false, call["isError"])

	for _, resp := range serve(t,
		`{"jsonrpc":"2.0","id":4,"method":"server/discover"}`,
		`{"jsonrpc":"2.0","id":5,"method":"server/discover","params":{"_meta":`+
			`{"io.modelcontextprotocol/clientCapabilities":{}}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/list","params":{"_meta":`+
			`{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
	) {
		assert.EqualValues(t, -32602, rpcError(t, resp)["code"], resp["id"])
	}
}

func TestServe_ToolsCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run-abc.wandb")
	w, err := transactionlog.OpenWriter(path, 0)
	require.NoError(t, err)
	for step := range int64(3) {
		require.NoError(t, w.Write(&spb.Record{RecordType: &spb.Record_History{
			History: &spb.HistoryRecord{
				Step: &spb.HistoryStep{Num: step},
				Item: []*spb.HistoryItem{
					{Key: "loss", ValueJson: "1.5"},
					{Key: "acc", ValueJson: "0.5"},
				},
			},
		}}))
	}
	require.NoError(t, w.Close())
	notes := filepath.Join(filepath.Dir(path), "notes.txt")
	require.NoError(t, os.WriteFile(notes, []byte("notes"), 0o644))

	call := func(arguments map[string]any) map[string]any {
		if _, ok := arguments["path"]; !ok {
			arguments["path"] = path
		}
		args, _ := json.Marshal(arguments)
		resps := serve(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
			`"params":{"name":"leet_history","arguments":`+string(args)+`}}`)
		require.Len(t, resps, 1)
		return result(t, resps[0])
	}

	res := call(map[string]any{"keys": []string{"loss", "acc"}})
	assert.Equal(t, false, res["isError"])
	content := res["structuredContent"].(map[string]any)
	assert.Equal(t, "leet.history/1", content["schema"])
	assert.Equal(t, []any{"acc", "loss"}, content["keys"])
	assert.Len(t, content["rows"], 3)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	assert.Contains(t, text, `"schema":"leet.history/1"`)

	for _, bad := range []map[string]any{
		{"keys": []string{"loss"}, "bins": 2, "last": 1},
		{"keyz": []string{"loss"}},
		{"keys": []string{"loss"}, "follow": true},
		{"keys": []string{"loss"}, "Follow": true},
		{"keys": []string{"loss"}, "path": notes},
	} {
		res := call(bad)
		assert.Equal(t, true, res["isError"])
		assert.Equal(t, "bad_request", res["structuredContent"].(map[string]any)["error"])
	}

	res = call(map[string]any{"keys": "loss"})
	assert.Equal(t, "keys has the wrong type", res["structuredContent"].(map[string]any)["message"])

	res = call(map[string]any{"keys": []string{"loss"}, "path": "https://wandb.ai/e/p/runs/x"})
	assert.Equal(t, "not_available", res["structuredContent"].(map[string]any)["error"])
}

func TestServe_SessionPath(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	wandbDir := filepath.Join(tmp, "wandb")
	runDir := filepath.Join(wandbDir, "run-20260611_143629-7pkb4mck")
	require.NoError(t, os.MkdirAll(runDir, 0o755))
	require.NoError(t, os.Symlink(runDir, filepath.Join(wandbDir, "latest-run")))

	call := func(path string) map[string]any {
		args, _ := json.Marshal(map[string]any{"path": path, "method": "status"})
		resps := serve(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
			`"params":{"name":"leet_session","arguments":`+string(args)+`}}`)
		require.Len(t, resps, 1)
		return result(t, resps[0])["structuredContent"].(map[string]any)
	}

	res := call(filepath.Join(wandbDir, "latest-run"))
	assert.Equal(t, "no_session", res["error"])
	assert.Contains(t, res["message"], `"`+wandbDir+`"`)
	assert.Equal(t, "path_not_found", call(filepath.Join(wandbDir, "nope"))["error"])
}

func TestServe_FindsTheWandbDirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv("WANDB_DIR", "")
	t.Chdir(root)
	runs := func(arguments map[string]any) map[string]any {
		args, _ := json.Marshal(arguments)
		resps := serve(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
			`"params":{"name":"leet_runs","arguments":`+string(args)+`}}`)
		require.Len(t, resps, 1)
		return result(t, resps[0])["structuredContent"].(map[string]any)
	}
	path := func(res map[string]any) any { return res["source"].(map[string]any)["path"] }

	assert.Equal(t, "path_not_found", runs(map[string]any{})["error"])

	// A wandb directory without run directories, such as a Python package,
	// is not one.
	pkg := filepath.Join(root, "exp", "pkg", "wandb", "run-scripts")
	require.NoError(t, os.MkdirAll(pkg, 0o755))
	a := filepath.Join(root, "exp", "a", "wandb")
	require.NoError(t, os.MkdirAll(filepath.Join(a, "run-20250101_000000-a"), 0o755))
	assert.Equal(t, a, path(runs(map[string]any{})))
	assert.Equal(t, a, path(runs(map[string]any{"path": filepath.Dir(a)})))

	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(root, link))
	t.Setenv("WANDB_DIR", link)
	assert.Equal(t, a, path(runs(map[string]any{})))
	t.Setenv("WANDB_DIR", "")

	b := filepath.Join(root, "exp", "b", "wandb")
	require.NoError(t, os.MkdirAll(filepath.Join(b, "offline-run-20250101_000000-b"), 0o755))
	res := runs(map[string]any{})
	assert.Equal(t, "bad_request", res["error"])
	assert.Contains(t, res["message"], a+", "+b)

	c := filepath.Join(root, "wandb")
	require.NoError(t, os.MkdirAll(filepath.Join(c, "run-20250101_000000-c"), 0o755))
	assert.Equal(t, c, path(runs(map[string]any{})))

	t.Chdir(c)
	assert.Equal(t, c, path(runs(map[string]any{})))
}

func TestServe_ParseErrorThenContinues(t *testing.T) {
	resps := serve(t,
		`not json`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":8,"method":"ping","params":"x"}`,
		`{"jsonrpc":"2.0","id":7,"method":"ping"}`,
	)
	require.Len(t, resps, 4)

	assert.EqualValues(t, -32700, rpcError(t, resps[0])["code"])
	assert.Nil(t, resps[0]["id"])
	assert.EqualValues(t, -32600, rpcError(t, resps[1])["code"])
	assert.EqualValues(t, 8, resps[2]["id"])
	assert.EqualValues(t, -32602, rpcError(t, resps[2])["code"])
	assert.EqualValues(t, 7, resps[3]["id"])
	assert.Equal(t, map[string]any{}, result(t, resps[3]))
}

func TestServe_AnswersWhileToolCallsWait(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte(`{"data":{"project":null}}`))
	}))
	defer srv.Close()
	t.Setenv("WANDB_API_KEY", strings.Repeat("k", 40))

	// More calls than run at a time, each held by the W&B server, then a ping.
	lines := strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+
		`{"name":"leet_runs","arguments":{"path":"`+srv.URL+`/e/p"}}}`+"\n", 9) +
		`{"jsonrpc":"2.0","id":"ping","method":"ping"}` + "\n"
	stdout, w := io.Pipe()
	go func() {
		_ = w.CloseWithError(leetmcp.Serve(strings.NewReader(lines), w, io.Discard, srv.URL, nil))
	}()

	first, err := bufio.NewReader(stdout).ReadString('\n')
	close(release)
	_, _ = io.Copy(io.Discard, stdout)
	require.NoError(t, err)
	assert.Contains(t, first, `"id":"ping"`)
}

func TestServe_RemoteURLHostRule(t *testing.T) {
	t.Setenv("WANDB_API_KEY", "")
	call := func(baseURL string, appURLs []string, path string) map[string]any {
		resps := serveWith(t, baseURL, appURLs, `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
			`"params":{"name":"leet_runs","arguments":{"path":"`+path+`"}}}`)
		require.Len(t, resps, 1)
		res := result(t, resps[0])
		require.Equal(t, true, res["isError"])
		return res["structuredContent"].(map[string]any)
	}
	noKey := "no W&B credentials: run wandb login and restart the server"
	forge := "https://api.forge.coreweave.com"
	forgeApps := []string{"https://wandb.ai", "https://forge.coreweave.com/wandb"}

	e := call("", nil, "https://api.wandb.ai/e/p")
	assert.Equal(t, "not_available", e["error"])
	assert.Equal(t, noKey, e["message"])

	e = call("https://api.wandb.ai", nil, "https://example.com/e/p")
	assert.Equal(t, "bad_request", e["error"])
	assert.Equal(t,
		"URL host example.com is not the configured W&B server https://api.wandb.ai",
		e["message"])

	e = call(forge, forgeApps, "https://api.wandb.ai/e/p")
	assert.Equal(t, "bad_request", e["error"])
	assert.Equal(t, "URL host api.wandb.ai is not the configured W&B server "+forge,
		e["message"])

	for _, path := range []string{
		"https://api.forge.coreweave.com/e/p/runs/x",
		"https://wandb.ai/e/p",
		"https://WANDB.AI/e/p",
		"http://wandb.ai/e/p",
		"https://forge.coreweave.com/wandb/e/p",
	} {
		e = call(forge, forgeApps, path)
		assert.Equal(t, "not_available", e["error"], path)
		assert.Equal(t, noKey, e["message"], path)
	}
}
