//go:build linux || darwin

package leet

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestSampleLiveRuns(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	path := filepath.Join(dir, "run-abc.wandb")
	writer, err := os.Create(path)
	require.NoError(t, err)
	defer writer.Close()

	// A LEET reader of another run must not make that run appear live.
	other := filepath.Join(dir, "run-other.wandb")
	require.NoError(t, os.WriteFile(other, nil, 0o600))
	reader, err := os.Open(other)
	require.NoError(t, err)
	defer reader.Close()

	pid := int32(os.Getpid())
	runs := sampleLiveRuns([]*spb.ProcessStats{
		{Pid: pid, ParentPid: pid + 1, Name: "wandb-core", CpuPercent: 5, RssBytes: 10},
		{Pid: pid + 1, Name: "python", CpuPercent: 100, RssBytes: 20},
		{Pid: pid + 2, ParentPid: pid + 1, Name: "worker", CpuPercent: 250, RssBytes: 30},
		{Pid: pid + 3, Name: "other", CpuPercent: 100, RssBytes: 40},
	})
	require.Len(t, runs, 1)
	require.Equal(t, path, runs[0].Path)
	require.Equal(t, 355.0, runs[0].CPUPercent)
	require.Equal(t, uint64(60), runs[0].RSS)
}
