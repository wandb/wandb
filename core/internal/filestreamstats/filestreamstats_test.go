package filestreamstats_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/analyticstest"
	"github.com/wandb/wandb/core/internal/filestreamstats"
)

func newStats(t *testing.T) (
	*filestreamstats.Stats,
	*analyticstest.OpenTelemetryProxyTest,
) {
	t.Helper()
	proxy := analyticstest.NewOpenTelemetryProxyTest(t)
	recorder := analytics.NewTelemetryRecorder(
		proxy.OpenTelemetryProxy,
		analytics.NewTelemetryContext(),
	)
	stats, err := filestreamstats.New(
		recorder,
		filestreamstats.ValueEncodingJSON,
		filestreamstats.WireEncodingJSONL,
	)
	require.NoError(t, err)
	return stats, proxy
}

func TestRecordRun_TotalEqualsSumOfSegments(t *testing.T) {
	stats, proxy := newStats(t)

	durations := map[string]time.Duration{
		filestreamstats.SegmentHandlerIngest:   30 * time.Millisecond,
		filestreamstats.SegmentHandlerEmit:     20 * time.Millisecond,
		filestreamstats.SegmentTxLogMarshal:    5 * time.Millisecond,
		filestreamstats.SegmentUploadIngest:    40 * time.Millisecond,
		filestreamstats.SegmentUploadRender:    50 * time.Millisecond,
		filestreamstats.SegmentRequestMarshal:  10 * time.Millisecond,
		filestreamstats.SegmentRequestCompress: 15 * time.Millisecond,
	}

	var want time.Duration
	for segment, duration := range durations {
		stats.RecordSegment(
			t.Context(),
			segment,
			filestreamstats.StreamHistory,
			duration,
		)
		want += duration
	}
	stats.AddRow(4)
	stats.RecordRun(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	total, ok := proxy.FindMetricWith(
		filestreamstats.MetricEncodeDurationSum,
		map[string]string{},
	)
	require.True(t, ok, "expected a per-run total")
	assert.InDelta(t, want.Microseconds(), total.HistogramSum, 0.0001)
	assert.NotContains(t, total.Attributes, "wire_encoding_outcome")
	run, ok := proxy.FindMetric(filestreamstats.MetricRunCount)
	require.True(t, ok)
	assert.NotContains(t, run.Attributes, "wire_encoding_requested")
	assert.NotContains(t, run.Attributes, "wire_encoding_outcome")

	var summed float64
	for segment := range durations {
		perSegment, ok := proxy.FindMetricWith(
			filestreamstats.MetricEncodeDuration,
			map[string]string{"segment": segment},
		)
		require.True(t, ok, "expected a per-run value for %s", segment)
		summed += perSegment.HistogramSum
	}
	assert.InDelta(t, total.HistogramSum, summed, 0.0001,
		"the total must be the sum of its segments")
}

func TestRecordRequest_ReportsBothBodySizes(t *testing.T) {
	stats, proxy := newStats(t)

	stats.RecordRequest(t.Context(), filestreamstats.RequestReport{
		UncompressedBytes: 8192,
		CompressedBytes:   1024,
		Compressed:        true,
		WireEncoding:      filestreamstats.WireEncodingJSONL,
		Result:            filestreamstats.RequestResultOK,
	})
	require.NoError(t, proxy.Shutdown(context.Background()))

	count, ok := proxy.FindMetricWith(
		filestreamstats.MetricRequestCount,
		map[string]string{"request_result": filestreamstats.RequestResultOK},
	)
	require.True(t, ok)
	assert.Equal(t, int64(1), count.Value)

	gzipped, ok := proxy.FindMetricWith(
		filestreamstats.MetricRequestSize,
		map[string]string{"content_encoding": filestreamstats.ContentEncodingGzip},
	)
	require.True(t, ok)
	assert.InDelta(t, 1024.0, gzipped.HistogramSum, 1)

	raw, ok := proxy.FindMetricWith(
		filestreamstats.MetricRequestSize,
		map[string]string{"content_encoding": filestreamstats.ContentEncodingRaw},
	)
	require.True(t, ok)
	assert.InDelta(t, 8192.0, raw.HistogramSum, 1)
}

func TestRecordRequest_FailureIsCountedWithoutSize(t *testing.T) {
	stats, proxy := newStats(t)

	stats.RecordRequest(t.Context(), filestreamstats.RequestReport{
		UncompressedBytes: 8192,
		CompressedBytes:   1024,
		Compressed:        true,
		WireEncoding:      filestreamstats.WireEncodingProtoV1,
		Result:            filestreamstats.RequestResultError,
	})
	require.NoError(t, proxy.Shutdown(context.Background()))

	count, ok := proxy.FindMetricWith(
		filestreamstats.MetricRequestCount,
		map[string]string{
			"request_result": filestreamstats.RequestResultError,
			"wire_encoding":  filestreamstats.WireEncodingProtoV1,
		},
	)
	require.True(t, ok)
	assert.Equal(t, int64(1), count.Value)
	assert.Empty(t, proxy.FindMetrics(filestreamstats.MetricRequestSize))
}

func TestRecordRun_NoDataReportsNothing(t *testing.T) {
	stats, proxy := newStats(t)

	stats.RecordRun(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	assert.Empty(t, proxy.FindMetrics(filestreamstats.MetricRunCount))
}

func TestRecordRun_StartedWithoutDataReportsEncoding(t *testing.T) {
	stats, proxy := newStats(t)
	stats.SetWireEncodingRequested(filestreamstats.WireEncodingJSONL)

	stats.RecordRun(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	run, ok := proxy.FindMetricWith(filestreamstats.MetricRunCount, map[string]string{
		"wire_encoding":           "jsonl",
		"wire_encoding_requested": "jsonl",
		"wire_encoding_outcome":   "jsonl",
	})
	require.True(t, ok)
	assert.Equal(t, int64(1), run.Value)
	assert.Empty(t, proxy.FindMetrics(filestreamstats.MetricCellCount))
}

func TestRecordDowngrade_RejectionStatus(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		wantStatus string
	}{
		{name: "bad request", status: http.StatusBadRequest, wantStatus: "400"},
		{name: "too large", status: http.StatusRequestEntityTooLarge, wantStatus: "413"},
		{name: "unsupported media type", status: http.StatusUnsupportedMediaType, wantStatus: "415"},
		{name: "unrecognized", status: http.StatusBadGateway, wantStatus: "other"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stats, proxy := newStats(t)
			stats.RecordDowngrade(t.Context(), tt.status)
			require.NoError(t, proxy.Shutdown(context.Background()))

			count, ok := proxy.FindMetric(filestreamstats.MetricDowngradeCount)
			require.True(t, ok)
			assert.Equal(t, int64(1), count.Value)
			assert.Equal(t, tt.wantStatus, count.Attributes["rejection_status"])
		})
	}
}

func TestRecordRun_SegmentTimeOnlyIsReported(t *testing.T) {
	stats, proxy := newStats(t)

	stats.RecordSegment(
		t.Context(),
		filestreamstats.SegmentHandlerIngest,
		filestreamstats.StreamSummary,
		time.Millisecond,
	)
	stats.RecordRun(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	metric, ok := proxy.FindMetricWith(
		filestreamstats.MetricEncodeDuration,
		map[string]string{"segment": filestreamstats.SegmentHandlerIngest},
	)
	require.True(t, ok, "a run with only segment time must report it")
	assert.InDelta(t, 1000.0, metric.HistogramSum, 0.0001)
}

func TestRecordFinish_TagsBytesSentAfterExit(t *testing.T) {
	stats, proxy := newStats(t)

	stats.RecordRequest(t.Context(), filestreamstats.RequestReport{
		CompressedBytes: 512 << 20,
		WireEncoding:    filestreamstats.WireEncodingJSONL,
		Result:          filestreamstats.RequestResultOK,
	})
	stats.StartFinish()
	stats.RecordRequest(t.Context(), filestreamstats.RequestReport{
		CompressedBytes: 2 << 20,
		WireEncoding:    filestreamstats.WireEncodingJSONL,
		Result:          filestreamstats.RequestResultOK,
	})
	// Rejected requests don't count toward the bytes uploaded.
	stats.RecordRequest(t.Context(), filestreamstats.RequestReport{
		CompressedBytes: 64 << 20,
		WireEncoding:    filestreamstats.WireEncodingProtoV1,
		Result:          filestreamstats.RequestResultError,
	})
	stats.RecordFinish(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	_, ok := proxy.FindMetricWith(
		filestreamstats.MetricFinishDuration,
		map[string]string{"finish_filestream_size": "lt_4mib"},
	)
	assert.True(t, ok)
}

func TestNilStats_IsNoop(t *testing.T) {
	var stats *filestreamstats.Stats

	assert.NotPanics(t, func() {
		stats.RecordSegment(
			context.Background(),
			filestreamstats.SegmentUploadRender,
			filestreamstats.StreamHistory,
			time.Millisecond,
		)
		stats.AddRow(1)
		stats.SetTxLogBytes(10)
		stats.RecordRequest(context.Background(), filestreamstats.RequestReport{})
		stats.RecordRun(context.Background())
		stats.StartFinish()
		stats.RecordFinish(context.Background())
		stats.SetWireEncoding(filestreamstats.WireEncodingJSONL)
		stats.SetWireEncodingRequested(filestreamstats.WireEncodingJSONL)
		stats.RecordDowngrade(context.Background(), http.StatusBadRequest)
	})
	assert.Empty(t, stats.WireEncoding())
}

func TestSetWireEncoding_AppliesToLaterRecords(t *testing.T) {
	stats, proxy := newStats(t)

	stats.SetWireEncoding(filestreamstats.WireEncodingProtoV1)
	stats.RecordSegment(
		t.Context(),
		filestreamstats.SegmentUploadRender,
		filestreamstats.StreamHistory,
		time.Millisecond,
	)
	stats.AddRow(1)
	stats.RecordRun(t.Context())
	require.NoError(t, proxy.Shutdown(context.Background()))

	metric, ok := proxy.FindMetricWith(
		filestreamstats.MetricEncodeDuration,
		map[string]string{"segment": filestreamstats.SegmentUploadRender},
	)
	require.True(t, ok)
	assert.Equal(t, filestreamstats.WireEncodingProtoV1,
		metric.Attributes["wire_encoding"])
}
