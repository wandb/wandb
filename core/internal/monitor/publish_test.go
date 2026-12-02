package monitor

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/runworktest"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// TestPublish_AddsTypedSample checks that a stats record always holds the
// legacy items, and the typed sample too when x_stats_typed is on.
func TestPublish_AddsTypedSample(t *testing.T) {
	for _, typed := range []bool{false, true} {
		work := runworktest.New()
		sm := (&SystemMonitorFactory{
			Logger: observabilitytest.NewTestLogger(t),
			Settings: settings.From(&spb.Settings{
				XDisableStats: wrapperspb.Bool(true),
				XStatsTyped:   wrapperspb.Bool(typed),
			}),
			SymonResourceManager: NewSymonResourceManager(false),
			WriterID:             "writer-1",
		}).New(work)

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
