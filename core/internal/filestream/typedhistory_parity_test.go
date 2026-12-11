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
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"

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

const historyRequestLimit = 256

func TestHistoryChunkingParity(t *testing.T) {
	rows := parityHistoryRows(t)
	jsonl := collectHistoryUploads(t, false, nil, rows, nil)
	typed := collectHistoryUploads(t, true, nil, rows, nil)
	requireHistoryRows(t, jsonl, typed)
}

func TestHistoryCrossEncodingResume(t *testing.T) {
	rows := parityHistoryRows(t)
	mid := len(rows) - 3
	for _, tc := range []struct {
		name       string
		firstTyped bool
	}{
		{name: "typed to JSONL", firstTyped: true},
		{name: "JSONL to typed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accepted := collectHistoryUploads(t, tc.firstTyped, nil, rows[:mid], nil)
			offsets := filestream.FileStreamOffsetMap{filestream.HistoryChunk: len(accepted)}
			collectHistoryUploads(t, !tc.firstTyped, offsets, rows[mid:], accepted)
		})
	}
}

func TestHistoryChunkDrain(t *testing.T) {
	rows := parityHistoryRows(t)
	// End on an open batch so the ownership check also covers Pop of that batch.
	rows = rows[:len(rows)-1]
	oversizedOffset := len(rows) - 3
	for _, tc := range []struct {
		name  string
		typed bool
	}{
		{name: "typed", typed: true},
		{name: "JSONL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkHistoryDrain(t, tc.typed, rows, oversizedOffset)
		})
	}
}

func checkHistoryDrain(
	t *testing.T,
	typed bool,
	rows []*runhistory.RunHistory,
	oversizedOffset int,
) {
	t.Helper()
	want := jsonHistoryRows(t, rows)
	state := &filestream.FileStreamState{MaxRequestSizeBytes: historyRequestLimit}
	buffer := &filestream.FileStreamRequest{}
	requests := historyRequests(t, typed, rows)
	for _, req := range requests {
		filestream.MergeForTest(state, buffer, req)
	}
	ctx := historyUpdateContext()
	var chunks []*filestream.FileStreamRequestJSON
	var snapshots [][]byte
	var end int
	for more := true; more; {
		var chunk *filestream.FileStreamRequestJSON
		chunk, more = state.Pop(buffer, ctx.Logger, ctx.Printer)
		wire, offset, decoded := roundTripHistoryChunk(t, typed, chunk)
		require.Equal(t, end, offset)
		end += len(decoded)
		require.LessOrEqual(t, end, len(want))
		requireHistoryRows(t, want[offset:end], decoded)
		require.Equal(t, end < len(want), more)
		if offset <= oversizedOffset && oversizedOffset < end {
			require.Equal(t, oversizedOffset, offset, "oversized row must be a singleton")
			require.Len(t, decoded, 1)
		}
		if offset == oversizedOffset+1 {
			require.Zero(t, len(decoded[0]), "empty row must survive at the chunk boundary")
			require.Equal(t, len(want), end, "late key must be in the final row of the chunk")
		}
		chunks = append(chunks, chunk)
		snapshots = append(snapshots, wire)
	}
	require.Equal(t, len(want), state.HistoryLineNum)

	for _, req := range requests {
		filestream.MergeForTest(state, buffer, req)
	}
	for i, chunk := range chunks {
		wire, _, _ := roundTripHistoryChunk(t, typed, chunk)
		require.True(
			t,
			slices.Equal(snapshots[i], wire),
			"previously popped chunk %d changed after appending",
			i,
		)
	}
}

func roundTripHistoryChunk(
	t *testing.T,
	typed bool,
	chunk *filestream.FileStreamRequestJSON,
) ([]byte, int, []map[string]any) {
	t.Helper()
	if typed {
		wire, err := proto.Marshal(filestream.HistoryUploadProtoForTest(chunk))
		require.NoError(t, err)
		var decoded filestreamv1.FileStreamUpload
		require.NoError(t, proto.Unmarshal(wire, &decoded))
		require.NotNil(t, decoded.History)
		return wire, int(decoded.History.Offset), decodeHistoryBatch(t, decoded.History)
	}
	wire, err := json.Marshal(chunk)
	require.NoError(t, err)
	var decoded filestream.FileStreamRequestJSON
	require.NoError(t, json.Unmarshal(wire, &decoded))
	history := decoded.Files[filestream.HistoryFileName]
	return wire, history.Offset, decodeHistoryLines(t, history.Content)
}

func collectHistoryUploads(
	t *testing.T,
	typed bool,
	offsets filestream.FileStreamOffsetMap,
	rows []*runhistory.RunHistory,
	accepted []map[string]any,
) []map[string]any {
	t.Helper()
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") },
	))
	defer server.Close()
	baseURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	ctx := historyUpdateContext()
	factory := filestream.FileStreamFactory{
		BaseURL:         baseURL,
		FeatureProvider: featurechecker.NewPreloaded(nil),
		Logger:          ctx.Logger,
		Printer:         ctx.Printer,
		Settings:        ctx.Settings,
	}
	client := retryablehttp.NewClient()
	client.Logger = nil
	send := filestream.HistorySenderForTest(factory.New(client, t.Context(), time.Hour, nil), typed)

	requests := make(chan *filestream.FileStreamRequest, len(rows))
	for _, update := range historyRequests(t, typed, rows) {
		requests <- update
	}
	close(requests)
	state := &filestream.FileStreamState{
		MaxRequestSizeBytes: historyRequestLimit,
		HistoryLineNum:      offsets[filestream.HistoryChunk],
	}
	transmissions := filestream.CollectLoop{
		Logger:            ctx.Logger,
		Printer:           ctx.Printer,
		TransmitRateLimit: rate.NewLimiter(rate.Inf, 1),
	}.Start(state, requests)
	for chunk, ok := transmissions.NextRequest(nil); ok; chunk, ok = transmissions.NextRequest(nil) {
		feedback := make(chan map[string]any, 1)
		require.True(t, send(chunk, feedback) == nil, "could not send history chunk")
	}

	start := len(accepted)
	chunks := 0
	for _, request := range server.Requests() {
		var offset int
		var decoded []map[string]any
		if typed {
			upload := filestream.DecodeProtobufRequestForTest(t, request, false)
			for _, file := range upload.Files {
				require.False(
					t,
					file.Name == filestream.HistoryFileName,
					"typed upload contains JSONL history",
				)
			}
			if upload.History == nil {
				continue
			}
			offset = int(upload.History.Offset)
			decoded = decodeHistoryBatch(t, upload.History)
		} else {
			require.Equal(t, "application/json", request.Header.Get("Content-Type"))
			var upload filestream.FileStreamRequestJSON
			require.NoError(t, json.Unmarshal(request.Body, &upload))
			chunk, ok := upload.Files[filestream.HistoryFileName]
			if !ok {
				continue
			}
			offset = chunk.Offset
			decoded = decodeHistoryLines(t, chunk.Content)
		}
		require.NotEmpty(t, decoded)
		require.Equal(t, len(accepted), offset, "history chunk does not start at the next row")
		accepted = append(accepted, decoded...)
		chunks++
	}
	require.Greater(t, chunks, 1, "fixture must span multiple history chunks")
	require.Equal(t, len(accepted), state.HistoryLineNum)
	requireHistoryRows(t, jsonHistoryRows(t, rows), accepted[start:])
	return accepted
}

func historyUpdateContext() filestream.UpdateContext {
	return filestream.UpdateContext{
		Settings: settings.From(&spb.Settings{}),
		Logger:   observability.NewNoOpLogger(),
		Printer:  observability.NewPrinter(0),
	}
}

func historyRequests(
	t *testing.T,
	typed bool,
	rows []*runhistory.RunHistory,
) []*filestream.FileStreamRequest {
	t.Helper()
	requests := make([]*filestream.FileStreamRequest, 0, len(rows))
	ctx := historyUpdateContext()
	ctx.MakeRequest = func(req *filestream.FileStreamRequest) { requests = append(requests, req) }
	for _, row := range rows {
		update := &filestream.HistoryUpdate{Row: row}
		require.True(
			t,
			filestream.ApplyHistoryForTest(update, ctx, typed) == nil,
			"applying history failed",
		)
	}
	return requests
}

func parityHistoryRows(t *testing.T) []*runhistory.RunHistory {
	t.Helper()
	var rows []*runhistory.RunHistory
	for group := range slices.Chunk(testfixtures.Fixtures, 6) {
		row := runhistory.New()
		row.SetInt(pathtree.PathOf("_step"), int64(len(rows)))
		for i, fixture := range group {
			item := proto.Clone(fixture.Item).(*spb.HistoryItem)
			item.Key = strconv.Itoa(i)
			require.True(t, row.SetFromRecord(item) == nil, "could not build history fixture")
		}
		rows = append(rows, row)
	}
	return append(rows, boundaryHistoryRows()...)
}

func boundaryHistoryRows() []*runhistory.RunHistory {
	oversized := runhistory.New()
	oversized.SetString(pathtree.PathOf("wide"), strings.Repeat("x", 2*historyRequestLimit))
	late := runhistory.New()
	late.SetString(pathtree.PathOf("late"), "new key")
	return []*runhistory.RunHistory{oversized, runhistory.New(), late, oversized}
}

func jsonHistoryRows(t *testing.T, rows []*runhistory.RunHistory) []map[string]any {
	t.Helper()
	lines := make([]string, len(rows))
	for i, row := range rows {
		line, err := row.ToExtendedJSON()
		require.True(t, err == nil, "could not encode history fixture")
		lines[i] = string(line)
	}
	return decodeHistoryLines(t, lines)
}

func decodeHistoryLines(t *testing.T, lines []string) []map[string]any {
	t.Helper()
	rows := make([]map[string]any, len(lines))
	for i, line := range lines {
		row, err := simplejsonext.UnmarshalObjectString(line)
		require.True(t, err == nil, "could not decode history row at chunk index %d", i)
		rows[i] = row
	}
	return rows
}

func decodeHistoryBatch(t *testing.T, chunk *filestreamv1.MetricsBatchChunk) []map[string]any {
	t.Helper()
	const stepKey = "_step"
	batch := chunk.Batch
	require.NotNil(t, batch)
	require.True(t, batch.SeqKey == stepKey, "wrong sequence column")
	require.EqualValues(t, len(batch.RowEnds), chunk.RowCount)
	require.Len(t, batch.CellKeys, len(batch.CellKinds))
	if len(batch.HasSeq) != 0 || len(batch.Seqs) != 0 {
		require.Len(t, batch.HasSeq, len(batch.RowEnds))
		require.Len(t, batch.Seqs, len(batch.RowEnds))
	}

	payloads := historyPayloads{batch.Floats, batch.Ints, batch.Bools, batch.Strings, batch.Jsons}
	rows := make([]map[string]any, len(batch.RowEnds))
	var start uint32
	for i, end := range batch.RowEnds {
		require.GreaterOrEqual(t, end, start)
		require.LessOrEqual(t, int(end), len(batch.CellKeys))
		row := make(map[string]any)
		if len(batch.HasSeq) != 0 && batch.HasSeq[i] {
			row[stepKey] = batch.Seqs[i]
		}
		for j := start; j < end; j++ {
			id := batch.CellKeys[j]
			require.Less(t, int(id), len(batch.Keys))
			key := batch.Keys[id]
			_, duplicate := row[key]
			require.False(t, duplicate || key == "" || key == stepKey, "invalid cell key")
			row[key] = payloads.take(t, batch.CellKinds[j])
		}
		rows[i], start = row, end
	}
	require.EqualValues(t, len(batch.CellKeys), start)
	unused := len(payloads.floats) + len(payloads.ints) + len(payloads.bools) +
		len(payloads.texts) + len(payloads.jsons)
	require.Zero(t, unused, "unused history cell payloads")
	return rows
}

type historyPayloads struct {
	floats       []float64
	ints         []int64
	bools        []bool
	texts, jsons []string
}

func (p *historyPayloads) take(t *testing.T, kind filestreamv1.MetricsBatch_Kind) any {
	t.Helper()
	switch kind {
	case filestreamv1.MetricsBatch_KIND_NULL:
		return nil
	case filestreamv1.MetricsBatch_KIND_FLOAT:
		return takeHistoryCell(t, &p.floats)
	case filestreamv1.MetricsBatch_KIND_INT:
		return takeHistoryCell(t, &p.ints)
	case filestreamv1.MetricsBatch_KIND_BOOL:
		return takeHistoryCell(t, &p.bools)
	case filestreamv1.MetricsBatch_KIND_STRING:
		return takeHistoryCell(t, &p.texts)
	case filestreamv1.MetricsBatch_KIND_JSON:
		value, err := simplejsonext.UnmarshalString(takeHistoryCell(t, &p.jsons))
		require.True(t, err == nil, "could not decode nested history cell")
		return value
	default:
		t.Fatal("unknown history cell kind")
		return nil
	}
}

func takeHistoryCell[T any](t *testing.T, column *[]T) T {
	t.Helper()
	require.Positive(t, len(*column), "missing history cell payload")
	value := (*column)[0]
	*column = (*column)[1:]
	return value
}

func requireHistoryRows(t *testing.T, want, got []map[string]any) {
	t.Helper()
	require.Len(t, got, len(want))
	for i := range want {
		require.True(
			t,
			maps.EqualFunc(want[i], got[i], sameHistoryValue),
			"history row %d differs",
			i,
		)
	}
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
