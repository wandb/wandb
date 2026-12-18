//go:build wandb_no_cloud_references

package tensorboard_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/tensorboard"
)

func TestCloudBucketsUnavailable(t *testing.T) {
	path, err := tensorboard.ParseTBPath("gs://bucket/logdir")
	require.NoError(t, err)
	_, err = path.Bucket(t.Context())
	require.ErrorContains(t, err, "without TensorBoard support for gs")
}
