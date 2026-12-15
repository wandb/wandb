package filestream_test

import (
	"encoding/json"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/apitest"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch/testfixtures"
	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	historyJSONL        = "jsonl"
	historyProto        = "proto+v1"
	firstHistoryStep    = int64(1<<53 + 1)
	historyRequestLimit = 256
)

type uploadedHistoryRow struct {
	offset int
	value  map[string]any
}

func TestHistoryChunkingParity(t *testing.T) {
	rows := parityHistoryRows(t)
	jsonl, jsonlChunks := collectHistoryUploads(t, historyJSONL, nil, rows)
	typed, typedChunks := collectHistoryUploads(t, historyProto, nil, rows)
	require.Greater(t, jsonlChunks, 1, "JSONL history must span requests")
	require.Greater(t, typedChunks, 1, "typed history must span requests")
	requireHistoryOffsets(t, jsonl, 0, len(rows))
	requireHistoryOffsets(t, typed, 0, len(rows))
	for i, row := range jsonl {
		require.True(t, maps.EqualFunc(row.value, typed[i].value, sameHistoryValue),
			"history row at offset %d differs", row.offset)
	}
}

func TestHistoryCrossEncodingResume(t *testing.T) {
	rows := parityHistoryRows(t)
	mid := len(rows) / 2
	for _, tc := range []struct {
		name   string
		first  string
		second string
	}{
		{name: "typed to JSONL", first: historyProto, second: historyJSONL},
		{name: "JSONL to typed", first: historyJSONL, second: historyProto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, _ := collectHistoryUploads(t, tc.first, nil, rows[:mid])
			requireHistoryOffsets(t, first, 0, mid)
			var count int
			for _, row := range first {
				count = max(count, row.offset+1)
			}
			offsets := filestream.FileStreamOffsetMap{filestream.HistoryChunk: count}
			resumed, _ := collectHistoryUploads(t, tc.second, offsets, rows[mid:])
			requireHistoryOffsets(t, resumed, count, len(rows)-mid)
		})
	}
}

func requireHistoryOffsets(t *testing.T, rows []uploadedHistoryRow, start, count int) {
	t.Helper()
	require.Equal(t, count, len(rows), "history row count")
	for i, row := range rows {
		require.Equal(t, start+i, row.offset)
		require.True(t, row.value["_step"] == firstHistoryStep+int64(start+i),
			"history sequence differs at offset %d", row.offset)
	}
}

func collectHistoryUploads(
	t *testing.T,
	encoding string,
	offsets filestream.FileStreamOffsetMap,
	rows []*runhistory.RunHistory,
) ([]uploadedHistoryRow, int) {
	t.Helper()
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") },
	))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	factory := filestream.FileStreamFactory{
		BaseURL: baseURL,
		FeatureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
			spb.ServerFeature_FILESTREAM_PROTO_V1: true,
		}),
		Logger:  observability.NewNoOpLogger(),
		Printer: observability.NewPrinter(0),
		Settings: settings.From(&spb.Settings{
			XFileStreamHistoryEncoding: wrapperspb.String(encoding),
			XFileStreamNoGzip:          wrapperspb.Bool(true),
		}),
		MaxRequestSizeBytes: historyRequestLimit,
	}
	client := retryablehttp.NewClient()
	client.Logger = nil
	fs := factory.New(client, t.Context(), time.Hour, rate.NewLimiter(rate.Inf, 1))
	fs.Start("entity", "project", "run", "", offsets)
	for _, row := range rows {
		fs.StreamUpdate(&filestream.HistoryUpdate{Row: row})
	}
	fs.FinishWithoutExit()

	var uploaded []uploadedHistoryRow
	chunks := 0
	for _, request := range server.Requests() {
		offset, decoded := decodeHistoryUpload(t, encoding, request)
		if len(decoded) > 0 {
			chunks++
		}
		for i, row := range decoded {
			uploaded = append(uploaded, uploadedHistoryRow{offset: offset + i, value: row})
		}
	}
	return uploaded, chunks
}

func decodeHistoryUpload(
	t *testing.T,
	encoding string,
	request apitest.RequestCopy,
) (int, []map[string]any) {
	t.Helper()
	if encoding == historyProto {
		require.Equal(
			t,
			"application/vnd.wandb.filestream.proto+v1",
			request.Header.Get("Content-Type"),
		)
		var upload filestreamv1.FileStreamUpload
		require.True(
			t,
			proto.Unmarshal(request.Body, &upload) == nil,
			"could not decode typed upload",
		)
		for _, file := range upload.Files {
			require.False(
				t,
				file.Name == filestream.HistoryFileName,
				"typed upload contains JSONL history",
			)
		}
		if upload.History == nil {
			return 0, nil
		}
		decoded := testfixtures.DecodeBatch(t, upload.History.Batch)
		require.EqualValues(t, upload.History.RowCount, len(decoded))
		rows := make([]map[string]any, len(decoded))
		for i, row := range decoded {
			rows[i] = make(map[string]any, len(row))
			for key, cell := range row {
				rows[i][key] = cell.Value
			}
		}
		return int(upload.History.Offset), rows
	}
	require.Equal(t, "application/json", request.Header.Get("Content-Type"))
	var upload filestream.FileStreamRequestJSON
	require.True(t, json.Unmarshal(request.Body, &upload) == nil, "could not decode JSONL upload")
	history := upload.Files[filestream.HistoryFileName]
	rows := make([]map[string]any, len(history.Content))
	for i, line := range history.Content {
		row, err := simplejsonext.UnmarshalObjectString(line)
		require.True(t, err == nil, "could not decode history row at chunk index %d", i)
		rows[i] = row
	}
	return history.Offset, rows
}

func parityHistoryRows(t *testing.T) []*runhistory.RunHistory {
	t.Helper()
	var rows []*runhistory.RunHistory
	for group := range slices.Chunk(testfixtures.Fixtures, 6) {
		row := runhistory.New()
		row.SetInt(pathtree.PathOf("_step"), firstHistoryStep+int64(len(rows)))
		for i, fixture := range group {
			item := proto.Clone(fixture.Item).(*spb.HistoryItem)
			item.Key = strconv.Itoa(i)
			require.True(t, row.SetFromRecord(item) == nil, "could not build history fixture")
		}
		rows = append(rows, row)
	}
	return rows
}

func sameHistoryValue(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, sameHistoryValue)
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, sameHistoryValue)
	case float64:
		y, ok := b.(float64)
		return ok && (math.Float64bits(x) == math.Float64bits(y) || math.IsNaN(x) && math.IsNaN(y))
	case int64:
		// JSONL emits some integral floats as integers. Never round an
		// integer through float64 to compare them.
		if y, ok := b.(float64); ok {
			return y >= math.MinInt64 && y < -float64(math.MinInt64) && math.Trunc(y) == y &&
				int64(y) == x
		}
		return a == b
	default:
		return a == b
	}
}
