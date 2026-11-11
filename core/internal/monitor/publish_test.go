package monitor

import (
	"context"
	"strings"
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

// TestPublish_SampleFollowsHistoryEncoding checks that a stats record holds
// the legacy items, the typed sample or both, as history values do.
func TestPublish_SampleFollowsHistoryEncoding(t *testing.T) {
	for _, encoding := range []string{"json", "json,typed", "typed"} {
		work := runworktest.New()
		sm := (&SystemMonitorFactory{
			Logger: observabilitytest.NewTestLogger(t),
			Settings: settings.From(&spb.Settings{
				XDisableStats:         wrapperspb.Bool(true),
				XHistoryValueEncoding: wrapperspb.String(encoding),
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
		require.Len(t, records, 1, encoding)
		stats := records[0].GetStats()
		if strings.Contains(encoding, "json") {
			require.Len(t, stats.GetItem(), 1, encoding)
			assert.Equal(t, "network.sent", stats.GetItem()[0].GetKey())
			assert.Equal(t, "7", stats.GetItem()[0].GetValueJson())
		} else {
			assert.Empty(t, stats.GetItem(), encoding)
		}
		if strings.Contains(encoding, "typed") {
			assert.Equal(t, "writer-1", stats.GetSample().GetWriter().GetId(), encoding)
			assert.EqualValues(t, 7,
				stats.GetSample().GetHost().GetNetwork().GetSentBytes(), encoding)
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
			assert.Nil(t, stats.GetSample(), encoding)
		}
	}
}
