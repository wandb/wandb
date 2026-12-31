package leet_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/leet"
)

func TestMatchMetricDef_BasicFamilies(t *testing.T) {
	cases := []struct {
		name     string
		metric   string
		wantName string
		wantUnit string
	}{
		{"CPU core %", "cpu.0.cpu_percent", "CPU Core", "%"},
		{"GPU temp", "gpu.1.temp", "GPU Temp", "°C"},
		{"Disk per-device I/O", "disk.disk4.in", "Disk I/O Total", "B"},
		{"Disk write total", "disk.out", "Disk Write Total", "B"},
		{"RAM used MB", "memory.used", "RAM Used", "B"},
		{"System memory %", "memory_percent", "System Memory", "%"},
		{"Network rx bytes", "network.recv", "Network Rx", "B"},
		{"Process GPU mem bytes", "gpu.process.3.memoryAllocatedBytes", "Process GPU Memory", "B"},
		{"TPU runtime HBM util", "tpu.0.runtimeHbmUtilization", "TPU Runtime HBM Utilization", "%"},
		{"TPU tensorcore idle duration", "tpu.1.tensorcoreIdleDuration",
			"TPU Tensorcore Idle Duration", ""},
		{"Process CPU throttled", "proc.cpu.throttledPercent", "Process CPU Throttled", "%"},
		{"Process OOM kills", "proc.memory.oomKills", "Process OOM Kills", ""},
		{"Network TCP retransmits", "network.tcpRetransmits", "Network TCP Retransmits", ""},
		{"W&B CPU", "wandb.cpu", "W&B CPU", "%"},
		{"W&B memory", "wandb.memory.rssMB", "W&B Memory", "B"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := leet.MatchMetricDef(tc.metric)
			wantTitle := tc.wantName
			if tc.wantUnit != "" {
				wantTitle = fmt.Sprintf("%s (%s)", tc.wantName, tc.wantUnit)
			}
			require.Equal(t, wantTitle, def.Title(), "metric: %s", tc.metric)
		})
	}
}

func TestMatchMetricDef_ByteRatesAndSizesAreUnscaled(t *testing.T) {
	// symon reports these in bytes (per second); the chart must not rescale them.
	require.Equal(t, "7.67GB/s", leet.MatchMetricDef("gpu.0.nvlinkRxBytes").Unit.Format(7.67e9))
	trn := leet.MatchMetricDef("trn.host_total_memory_usage")
	require.Equal(t, "582MiB", trn.Unit.Format(610705408))
}

func TestExtractBaseKey(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"gpu.0.temp", "gpu.temp"},
		{"gpu.0.temp/l:0:GPU0", "gpu.temp"},
		{"gpu.process.2.temp", "gpu.process.temp"},
		{"disk.disk4.out", "disk.io_per_device"},
		{"disk.disk4.readBps", "disk.io_rate_per_device"},
		{"cpu.0.cpu_percent", "cpu.cpu_percent"},
		{"memory.used", "memory.used"},
	}
	for _, tc := range cases {
		got := leet.ExtractBaseKey(tc.in)
		require.Equal(t, tc.want, got, "input: %s", tc.in)
	}
}

func TestExtractSeriesName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, want string
	}{
		{"gpu.3.temp", "GPU 3"},
		{"gpu.process.2.temp", "GPU Process 2"},
		{"cpu.2.cpu_percent", "CPU 2"},
		{"disk.disk4.in", "disk4 read"},
		{"disk.disk4.out", "disk4 write"},
		{"disk.disk4.writeBps", "disk4 write"},
		{"memory.used", "Default"},
	}
	for _, tc := range cases {
		got := leet.ExtractSeriesName(tc.in)
		require.Equal(t, tc.want, got, "input: %s", tc.in)
	}
}

func TestUnitFormat(t *testing.T) {
	cases := []struct {
		val  float64
		unit leet.UnitFormatter
		want string
	}{
		{0, leet.UnitPercent, "0"},
		{9.99, leet.UnitPercent, "9.99%"},
		{100, leet.UnitPercent, "100%"},
		{950, leet.UnitMHz, "950MHz"},
		{2500, leet.UnitMHz, "2.5GHz"},
		{1024, leet.UnitBytes, "1KiB"},
		{1536, leet.UnitBytes, "1.5KiB"},
		{512, leet.UnitMiB, "512MiB"},
		{1536, leet.UnitMiB, "1.5GiB"},
		{1048576, leet.UnitMiB, "1TiB"},
		{256, leet.UnitGiB, "256GiB"},
		{1536, leet.UnitGiB, "1.5TiB"},
		{7.67e9, leet.UnitBps, "7.67GB/s"},
		{750, leet.UnitJoule, "750J"},
		{1500, leet.UnitJoule, "1.5kJ"},
		{2.5e6, leet.UnitJoule, "2.5MJ"},
		{0.005, leet.UnitScalar, "0.005"},
		{0.5, leet.UnitScalar, "0.5"},
		{3.14, leet.UnitScalar, "3.14"},
		{-3.14, leet.UnitScalar, "-3.14"},
		{0.0000031415, leet.UnitScalar, "3.14e-06"},
		{1200, leet.UnitScalar, "1.2e+03"},
		{1200000, leet.UnitScalar, "1.2e+06"},
	}
	for _, tc := range cases {
		got := tc.unit.Format(tc.val)
		require.Equal(t, tc.want, got, "val: %.6g, unit: %q", tc.val, tc.unit)
	}
}

func BenchmarkMatchMetricDef(b *testing.B) {
	keys := []string{
		"cpu",
		"proc.cpu.threads",
		"gpu.0.memoryAllocatedBytes",
		"gpu.process.2.temp/l:rank1",
		"disk.nvme0n1.writeBps",
		"tpu.hloExecTiming.tensor_core_0.meanUs",
		"trn.12.neuroncore_memory_usage.constants",
		"unknown",
	}
	for i := 0; b.Loop(); i++ {
		leet.MatchMetricDef(keys[i%len(keys)])
	}
}

func TestMatchMetricDefLabelsAndDeviceIDs(t *testing.T) {
	require.Same(
		t,
		leet.MatchMetricDef("gpu.1.temp"),
		leet.MatchMetricDef("/gpu.01.temp/l:worker.0"),
	)
	require.Equal(
		t,
		"TPU HLO Exec Timing",
		leet.MatchMetricDef("tpu.hloExecTiming.tensor_core_0.meanUs").Name,
	)
	require.Equal(t, "Disk I/O Total", leet.MatchMetricDef("disk.nvme0n1.in/l:node").Name)

	for _, key := range []string{
		"gpu.temp",
		"gpu..temp",
		"gpu.-1.temp",
		"gpu.0.temp/l:",
		"disk..out",
		"disk.sda.readBps/l:node",
		"tpu.hloExecTiming.",
	} {
		require.Nil(t, leet.MatchMetricDef(key), key)
	}
}
