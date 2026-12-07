package monitor

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriterInfo_RanksAndSchedulerJob(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires /proc/<pid>/environ")
	}
	t.Setenv("RANK", "0")
	t.Setenv("WORLD_SIZE", "16")
	t.Setenv("SLURM_STEP_ID", "0")

	cmd := exec.Command("sleep", "60")
	cmd.Env = []string{"RANK=3", "SLURM_JOB_ID=7", "SLURM_STEP_ID="}
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	writer := writerInfo("writer-id", "", int32(cmd.Process.Pid))
	assert.EqualValues(t, 3, writer.GetRank())
	assert.EqualValues(t, 16, writer.GetWorldSize())
	assert.Equal(t, "slurm:7", writer.GetSchedulerJob())
}

func TestSchedulerJob_Kubernetes(t *testing.T) {
	// The namespace comes from the pod's service account, if this is one.
	env := func(name string) (string, bool) {
		return "", name == "KUBERNETES_SERVICE_HOST"
	}
	job := schedulerJob(env, "pod-0")
	assert.True(t, strings.HasPrefix(job, "k8s:") && strings.HasSuffix(job, "/pod-0"), job)
}
