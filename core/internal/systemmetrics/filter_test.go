package systemmetrics_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/systemmetrics"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestNewFilter_ValidatesRedundantSelectors(t *testing.T) {
	_, err := systemmetrics.NewFilter([]string{"*", "com.nvida.*"}, nil)
	require.ErrorContains(t, err, "com.nvida.*")

	_, err = systemmetrics.NewFilter(nil, []string{"host.cpu.cores"})
	require.ErrorContains(t, err, "host.cpu.cores")
}

func TestFilter_PathAndName(t *testing.T) {
	sample := &spb.SystemMetricsSample{
		Host: &spb.HostMetrics{Network: &spb.NetworkMetrics{
			SentBytes: proto.Uint64(1), RecvBytes: proto.Uint64(0), TcpRetransmits: proto.Uint64(2),
		}},
	}
	filter, err := systemmetrics.NewFilter(
		[]string{"system.network.io"},
		[]string{"host.network.sent_bytes"},
	)
	require.NoError(t, err)
	require.True(t, filter.Apply(sample))
	assert.Equal(t, map[string]string{"network.recv": "0"}, itemMap(t, sample))

	filter, err = systemmetrics.NewFilter([]string{}, nil)
	require.NoError(t, err)
	assert.False(t, filter.Apply(sample))
	assert.Nil(t, sample.Host)
}

func TestFilter_DeviceNamesAndTopology(t *testing.T) {
	sample := &spb.SystemMetricsSample{Accelerators: []*spb.AcceleratorMetrics{
		{
			Type: spb.AcceleratorType_NVIDIA_GPU, Index: 3, Uuid: "GPU",
			Binding: spb.Binding_PROCESS, ProcessCount: proto.Uint32(1),
			MemoryActivityRatio: proto.Float64(0.5), UtilizationRatio: proto.Float64(0.3),
		},
		{Type: spb.AcceleratorType_AMD_GPU, MemoryActivityRatio: proto.Float64(0.4)},
		{
			Type: spb.AcceleratorType_NVIDIA_GPU, ParentUuid: "GPU",
			Share: proto.Float64(0.25), MemoryUsedBytes: proto.Uint64(1),
		},
	}}

	filter, err := systemmetrics.NewFilter([]string{"com.nvidia.*"}, nil)
	require.NoError(t, err)
	require.True(t, filter.Apply(sample))
	assert.Equal(t, map[string]string{
		"gpu.3.memory": "50", "gpu.process.3.memory": "50",
	}, itemMap(t, sample))
	require.Len(t, sample.Accelerators, 3)
	assert.Nil(t, sample.Accelerators[0].ProcessCount)
	assert.Nil(t, sample.Accelerators[1].MemoryActivityRatio)
	assert.Nil(t, sample.Accelerators[2].MemoryUsedBytes)
	assert.Equal(t, "GPU", sample.Accelerators[2].ParentUuid)
	assert.Equal(t, 0.25, sample.Accelerators[2].GetShare())

	filter, err = systemmetrics.NewFilter([]string{"accelerators"}, []string{"com.nvidia.*"})
	require.NoError(t, err)
	assert.False(t, filter.Apply(sample))
	assert.Empty(t, sample.Accelerators)
}

func TestFilter_TpuDistributions(t *testing.T) {
	sample := &spb.SystemMetricsSample{TpuRuntime: &spb.TpuRuntimeMetrics{
		Distributions: []*spb.TpuRuntimeMetrics_Distribution{
			{Kind: spb.TpuRuntimeMetrics_GRPC_TCP_DELIVERY_RATE, P50: proto.Float64(1)},
			{Kind: spb.TpuRuntimeMetrics_HLO_EXEC_TIMING, Label: "main",
				Mean: proto.Float64(1e-6), P99: proto.Float64(0)},
		},
		HloQueueSizes: []*spb.TpuRuntimeMetrics_QueueSize{{Label: "core", Size: proto.Float64(1)}},
	}}
	filter, err := systemmetrics.NewFilter(
		[]string{"tpu_runtime"},
		[]string{"com.google.tpu.grpc.*", "tpu_runtime.hlo_queue_sizes"},
	)
	require.NoError(t, err)
	require.True(t, filter.Apply(sample))
	assert.Equal(t, map[string]string{
		"tpu.hloExecTiming.main.meanUs": "1", "tpu.hloExecTiming.main.p99Us": "0",
	}, itemMap(t, sample))
}
