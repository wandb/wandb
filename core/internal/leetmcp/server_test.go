package leetmcp_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/leetmcp"
	"github.com/wandb/wandb/core/internal/transactionlog"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// serve answers the request lines on a fresh server, which must stop at the
// end of its input without an error, and returns the decoded responses.
func serve(t *testing.T, lines ...string) []map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader(strings.Join(lines, "\n") + "\n")
	require.NoError(t, leetmcp.Serve(stdin, &stdout, &stderr))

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

	props := byName["leet_runs"]["inputSchema"].(map[string]any)["properties"].(map[string]any)
	assert.Equal(t, "string", props["path"].(map[string]any)["type"])
	assert.Equal(t, "array", props["state"].(map[string]any)["type"])
	assert.Equal(t, map[string]any{"type": "string"}, props["state"].(map[string]any)["items"])
	assert.Equal(t, "integer", props["limit"].(map[string]any)["type"])
	assert.Equal(t, "boolean", props["glob"].(map[string]any)["type"])
	assert.Equal(t, map[string]any{
		"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false,
	}, byName["leet_runs"]["annotations"])
}

func TestServe_ToolsCall(t *testing.T) {
	wandbDir := t.TempDir()
	dir := filepath.Join(wandbDir, "run-20250101_000000-abc")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	w, err := transactionlog.OpenWriter(filepath.Join(dir, "run-abc.wandb"), 0)
	require.NoError(t, err)
	require.NoError(t, w.Write(&spb.Record{RecordType: &spb.Record_Run{
		Run: &spb.RunRecord{RunId: "abc", DisplayName: "first"},
	}}))
	require.NoError(t, w.Close())
	notes := filepath.Join(wandbDir, "notes.txt")
	require.NoError(t, os.WriteFile(notes, []byte("notes"), 0o644))

	call := func(arguments map[string]any) map[string]any {
		if arguments["path"] == nil {
			arguments["path"] = wandbDir
		}
		args, _ := json.Marshal(arguments)
		resps := serve(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call",`+
			`"params":{"name":"leet_runs","arguments":`+string(args)+`}}`)
		require.Len(t, resps, 1)
		return result(t, resps[0])
	}

	res := call(map[string]any{})
	assert.Equal(t, false, res["isError"])
	content := res["structuredContent"].(map[string]any)
	assert.Equal(t, "leet.runs/1", content["schema"])
	assert.Equal(t, "first", content["runs"].([]any)[0].(map[string]any)["name"])
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	assert.Contains(t, text, `"schema":"leet.runs/1"`)

	for _, bad := range []map[string]any{{"limit": -1}, {"limitz": 1}, {"path": notes}} {
		res := call(bad)
		assert.Equal(t, true, res["isError"])
		assert.Equal(t, "bad_request", res["structuredContent"].(map[string]any)["error"])
	}

	content = call(map[string]any{"limit": "1"})["structuredContent"].(map[string]any)
	assert.Equal(t, "limit has the wrong type", content["message"])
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
