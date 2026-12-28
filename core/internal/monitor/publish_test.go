package monitor

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/runworktest"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/systemmetrics"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// By default the typed sample accompanies the legacy items when x_stats_typed is on.
func TestPublish_AddsTypedSample(t *testing.T) {
	for _, typed := range []bool{false, true} {
		work := runworktest.New()
		sm := (&SystemMonitorFactory{
			Logger: observabilitytest.NewTestLogger(t),
			Settings: settings.From(&spb.Settings{
				XStatsTyped: wrapperspb.Bool(typed),
			}),
			SymonResourceManager: NewSymonResourceManager(false),
			WriterID:             "writer-1",
		}).New(work)
		t.Cleanup(sm.Finish)

		sm.publish(context.Background(), &spb.SubscribeResponse{
			Sample: &spb.SystemMetricsSample{Host: &spb.HostMetrics{
				Network: &spb.NetworkMetrics{SentBytes: proto.Uint64(7)},
			}},
		})

		records := work.AllRecords()
		require.Len(t, records, 1, typed)
		stats := records[0].GetStats()
		require.Len(t, stats.GetItem(), 1, typed)
		assert.Equal(t, "network.sent", stats.GetItem()[0].GetKey())
		assert.Equal(t, "7", stats.GetItem()[0].GetValueJson())
		if typed {
			assert.Equal(t, "writer-1", stats.GetSample().GetWriter().GetId())
			assert.EqualValues(t, 7,
				stats.GetSample().GetHost().GetNetwork().GetSentBytes())
			assert.EqualValues(t, 1, stats.GetSample().GetSequence())

			// Two dropped samples leave a gap of two in the sequence.
			sm.publish(context.Background(), &spb.SubscribeResponse{
				Sample: &spb.SystemMetricsSample{
					DroppedSamples: 2,
					Host:           &spb.HostMetrics{UptimeS: proto.Float64(1)},
				},
			})
			records = work.AllRecords()
			require.Len(t, records, 2)
			assert.EqualValues(t, 4, records[1].GetStats().GetSample().GetSequence())
		} else {
			assert.Nil(t, stats.GetSample())
		}
	}
}

func TestPublish_FilteredSamples(t *testing.T) {
	filter, err := systemmetrics.NewFilter([]string{"process.cpu_limit", "process.cpu_ratio"}, nil)
	require.NoError(t, err)
	work := runworktest.New()
	sm := (&SystemMonitorFactory{
		Logger: observabilitytest.NewTestLogger(t),
		Settings: settings.From(&spb.Settings{
			XStatsBufferSize: wrapperspb.Int32(1),
			XStatsTyped:      wrapperspb.Bool(true),
		}),
		SymonResourceManager: NewSymonResourceManager(false),
		Filter:               filter,
	}).New(work)
	t.Cleanup(sm.Finish)

	// Two sidecar drops and a filtered delivery leave the next sample at 4.
	sm.publish(t.Context(), &spb.SubscribeResponse{Sample: &spb.SystemMetricsSample{
		DroppedSamples: 2,
		Process:        &spb.ProcessMetrics{RssBytes: proto.Uint64(100)},
	}})
	require.Empty(t, work.AllRecords())

	// The CPU limit has no legacy key, but it still belongs in the log.
	ts := timestamppb.Now()
	sm.publish(t.Context(), &spb.SubscribeResponse{Sample: &spb.SystemMetricsSample{
		Timestamp: ts,
		Process:   &spb.ProcessMetrics{CpuLimit: proto.Float64(2)},
	}})
	records := work.AllRecords()
	require.Len(t, records, 1)
	stats := records[0].GetStats()
	assert.Empty(t, stats.GetItem())
	assert.Equal(t, ts, stats.GetTimestamp())
	assert.EqualValues(t, 4, stats.GetSample().GetSequence())
	assert.Equal(t, 2.0, stats.GetSample().GetProcess().GetCpuLimit())
	assert.Empty(t, sm.GetBuffer())

	sm.publish(t.Context(), &spb.SubscribeResponse{Sample: &spb.SystemMetricsSample{
		Process: &spb.ProcessMetrics{CpuRatio: proto.Float64(0), RssBytes: proto.Uint64(100)},
	}})
	records = work.AllRecords()
	require.Len(t, records, 2)
	stats = records[1].GetStats()
	require.Len(t, stats.GetItem(), 1)
	assert.Equal(t, "cpu", stats.Item[0].Key)
	assert.Nil(t, stats.GetSample().GetProcess().RssBytes)
	assert.Len(t, sm.GetBuffer(), 1)
	assert.Contains(t, sm.GetBuffer(), "cpu")
}
