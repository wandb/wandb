package filestream

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestStatsUpdateSkipsTypedOnlySample(t *testing.T) {
	update := StatsUpdate{Record: &spb.StatsRecord{
		Timestamp: timestamppb.Now(),
		Sample:    &spb.SystemMetricsSample{},
	}}
	require.NoError(t, update.Apply(UpdateContext{
		Settings:    settings.New(),
		MakeRequest: func(*FileStreamRequest) { t.Fatal("unexpected empty event") },
	}))
}
