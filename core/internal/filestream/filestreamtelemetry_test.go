package filestream_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/analyticstest"
	"github.com/wandb/wandb/core/internal/apitest"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestreamstats"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestHistoryEncodingTelemetry(t *testing.T) {
	const protoContentType = "application/vnd.wandb.filestream.proto+v1"

	for _, tc := range []struct {
		name          string
		setting       string
		advertised    bool
		reject        bool
		wantRequested string
		wantEncoding  string
		wantOutcome   string
	}{
		{
			name: "default", advertised: true,
			wantRequested: "jsonl", wantEncoding: "jsonl", wantOutcome: "jsonl",
		},
		{
			name: "typed", setting: "proto+v1", advertised: true,
			wantRequested: "proto_v1", wantEncoding: "proto_v1", wantOutcome: "proto_v1",
		},
		{
			name: "not advertised", setting: "proto+v1",
			wantRequested: "proto_v1", wantEncoding: "jsonl", wantOutcome: "not_advertised",
		},
		{
			name: "rejected", setting: "proto+v1", advertised: true, reject: true,
			wantRequested: "proto_v1", wantEncoding: "jsonl", wantOutcome: "downgraded",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					isProto := r.Header.Get("Content-Type") == protoContentType
					if tc.reject && isProto {
						w.WriteHeader(http.StatusUnsupportedMediaType)
						return
					}
					_, _ = w.Write([]byte("{}"))
				},
			))
			t.Cleanup(server.Close)
			baseURL, err := url.Parse(server.URL)
			require.NoError(t, err)
			logger, _ := observabilitytest.NewDebugRecordingTestLogger(t)
			proxy := analyticstest.NewOpenTelemetryProxyTest(t)
			stats, err := filestreamstats.New(
				analytics.NewTelemetryRecorder(
					proxy.OpenTelemetryProxy,
					analytics.NewTelemetryContext(),
				),
				filestreamstats.ValueEncodingJSON,
				filestreamstats.WireEncodingJSONL,
			)
			require.NoError(t, err)
			factory := filestream.FileStreamFactory{
				BaseURL: baseURL,
				FeatureProvider: featurechecker.NewPreloaded(map[spb.ServerFeature]bool{
					spb.ServerFeature_FILESTREAM_PROTO_V1: tc.advertised,
				}),
				Logger:  logger,
				Printer: observability.NewPrinter(0),
				Settings: settings.From(&spb.Settings{
					XFileStreamHistoryEncoding: wrapperspb.String(tc.setting),
				}),
				Stats: stats,
			}
			client := retryablehttp.NewClient()
			client.CheckRetry = clients.RetryMostFailures
			client.Logger = nil
			fs := factory.New(client, t.Context(), time.Hour, nil)
			fs.Start("entity", "project", "run", "", nil)
			fs.StreamUpdate(&filestream.HistoryUpdate{Row: runhistory.New()})
			fs.FinishWithExit(0)
			stats.RecordRun(t.Context())
			require.NoError(t, proxy.Shutdown(t.Context()))

			_, ok := proxy.FindMetricWith(filestreamstats.MetricRunCount, map[string]string{
				"wire_encoding":           tc.wantEncoding,
				"wire_encoding_requested": tc.wantRequested,
				"wire_encoding_outcome":   tc.wantOutcome,
			})
			assert.True(t, ok, "run outcome")
			for _, metric := range []string{
				filestreamstats.MetricEncodeDuration,
				filestreamstats.MetricEncodeDurationSum,
			} {
				_, ok := proxy.FindMetricWith(metric, map[string]string{
					"wire_encoding":         tc.wantEncoding,
					"wire_encoding_outcome": tc.wantOutcome,
				})
				assert.True(t, ok, metric)
			}
			for _, metric := range []string{
				filestreamstats.MetricCellCount,
				filestreamstats.MetricRequestSize,
			} {
				_, ok := proxy.FindMetricWith(metric, map[string]string{
					"wire_encoding": tc.wantEncoding,
				})
				assert.True(t, ok, metric)
			}

			downgrades := proxy.FindMetrics(filestreamstats.MetricDowngradeCount)
			if tc.reject {
				require.Len(t, downgrades, 1)
				assert.Equal(t, "415", downgrades[0].Attributes["rejection_status"])
				assert.Equal(t, int64(1), downgrades[0].Value)
				_, ok := proxy.FindMetricWith(filestreamstats.MetricRequestCount, map[string]string{
					"wire_encoding":  "proto_v1",
					"request_result": "error",
				})
				assert.True(t, ok, "rejected protobuf request")
			} else {
				assert.Empty(t, downgrades)
			}
		})
	}
}
