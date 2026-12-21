package media_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvert_Video(t *testing.T) {
	// W&B media JSON, as from Python's Video.to_json.
	video := `{` +
		`"_type":"video-file",` +
		`"path":"media/videos/cat.mp4",` +
		`"sha256":"eee",` +
		`"size":4096,` +
		`"width":64,` +
		`"height":48` +
		`}`

	value, err := convert(t, video, "video-file")

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"extension_type": "wandb-video",
		"schema_version": 1,
		"wb_media_type": "video-file",
		"sha256": "eee",
		"size": 4096,
		"uri": "wandb-run-file://test-entity/test-project/test-run/media/videos/cat.mp4",
		"width": 64,
		"height": 48
	}`, value)
}
