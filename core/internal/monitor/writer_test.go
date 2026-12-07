package monitor

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriterInfo_RanksAndSchedulerJob(t *testing.T) {
	t.Setenv(t.Name(), "parent")
	value, _ := launcherEnv(int32(os.Getppid()))(t.Name())
	assert.Equal(t, "parent", value)
	_, ok := launcherEnv(-1)(t.Name())
	require.False(t, ok)

	if runtime.GOOS != "linux" {
		return
	}
	t.Setenv("RANK", "3")
	t.Setenv("WORLD_SIZE", "16")

	cmd := exec.Command("sleep", "60")
	cmd.Env = []string{"RANK=0", "SLURM_JOB_ID=7", "SLURM_STEP_ID="}
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	writer := writerInfo("writer-id", "", int32(cmd.Process.Pid))
	assert.NotNil(t, writer.Rank)
	assert.Zero(t, writer.GetRank())
	assert.Nil(t, writer.WorldSize)
	assert.Equal(t, "slurm:7", writer.GetSchedulerJob())
}
