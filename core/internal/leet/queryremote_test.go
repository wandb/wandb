package leet_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/leet"
)

// leetRun is the LeetRun fragment of the run abc as the W&B server returns it.
const leetRun = `"name":"abc","displayName":"first","state":"finished","notes":"n",` +
	`"tags":["t"],"config":"{\"lr\":{\"value\":0.1}}",` +
	`"createdAt":"2026-10-21T00:00:00Z","heartbeatAt":"2026-10-21T00:05:00Z"`

func remoteQuery(t *testing.T, out *bytes.Buffer, err error) map[string]any {
	t.Helper()
	require.NoError(t, err)
	var obj map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &obj), out.String())
	return obj
}

func TestListRemoteRuns_PagesAndDedupes(t *testing.T) {
	client := gqlmock.NewMockClient()
	client.StubMatchOnce(gqlmock.WithOpName("QueryProjectRuns"),
		`{"project":{"runs":{"edges":[{"node":{`+leetRun+`}}],`+
			`"pageInfo":{"endCursor":"c1","hasNextPage":true}}}}`)
	client.StubMatchOnce(
		gomock.All(gqlmock.WithOpName("QueryProjectRuns"),
			gqlmock.WithVariables(gqlmock.GQLVar("cursor", gomock.Eq("c1")))),
		`{"project":{"runs":{"edges":[{"node":{`+leetRun+`}},`+
			`{"node":{"name":"def","state":"running","createdAt":"2026-10-20T00:00:00Z"}}],`+
			`"pageInfo":{"endCursor":null,"hasNextPage":false}}}}`)
	params := &leet.RemoteRunParams{BaseURL: "https://api.wandb.ai", Entity: "e", Project: "p"}

	var out bytes.Buffer
	err := leet.ListRemoteRunsWith(leet.NewRemoteClientsForTest(client), params,
		leet.RunsQuery{}, &out)
	obj := remoteQuery(t, &out, err)

	assert.True(t, client.AllStubsUsed())
	assert.Equal(t, "leet.runs/1", obj["schema"])
	assert.Equal(t, map[string]any{
		"kind": "remote", "path": nil, "url": "https://api.wandb.ai/e/p",
		"entity": "e", "project": "p", "run_id": nil,
	}, obj["source"])
	assert.EqualValues(t, 2, obj["total"])
	assert.Equal(t, map[string]any{"finished": 1.0, "running": 1.0}, obj["states"])
	assert.Equal(t, false, obj["truncated"])
	runs := obj["runs"].([]any)
	require.Len(t, runs, 2)
	assert.Equal(t, map[string]any{
		"run_key": nil, "run_id": "abc", "name": "first", "entity": "e", "project": "p",
		"state": "finished", "state_detail": "finished",
		"start_time": "2026-10-21T00:00:00Z", "last_write": "2026-10-21T00:05:00Z",
		"exit_code": nil, "step": nil, "tags": []any{"t"}, "notes": "n", "file": nil,
		"selected": false, "pinned": false,
	}, runs[0])
	second := runs[1].(map[string]any)
	assert.Equal(t, "def", second["name"])
	assert.Equal(t, "running", second["state"])
	assert.Nil(t, second["last_write"])
}

func TestListRemoteRuns_StopsScanningAtLimit(t *testing.T) {
	client := gqlmock.NewMockClient()
	edges := strings.TrimSuffix(strings.Repeat(`{"node":{`+leetRun+`}},`, 100), ",")
	for range 20 {
		client.StubMatchOnce(gqlmock.WithOpName("QueryProjectRuns"),
			`{"project":{"runs":{"edges":[`+edges+`],`+
				`"pageInfo":{"endCursor":"c","hasNextPage":true}}}}`)
	}
	params := &leet.RemoteRunParams{BaseURL: "https://api.wandb.ai", Entity: "e", Project: "p"}

	var out bytes.Buffer
	err := leet.ListRemoteRunsWith(leet.NewRemoteClientsForTest(client), params,
		leet.RunsQuery{Filter: "name:nomatch"}, &out)
	obj := remoteQuery(t, &out, err)

	assert.True(t, client.AllStubsUsed())
	assert.Empty(t, obj["runs"])
	assert.EqualValues(t, 2000, obj["runs_scanned"])
	assert.Equal(t, true, obj["truncated"])
	assert.Equal(t,
		[]any{"checked the newest 2000 runs of the project; older runs may match too"},
		obj["warnings"])
}
