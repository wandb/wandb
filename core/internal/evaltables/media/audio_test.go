package media_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvert_Audio(t *testing.T) {
	// W&B media JSON, as from Python's Audio.to_json.
	audio := `{` +
		`"_type":"audio-file",` +
		`"artifact_path":"wandb-artifact://_id/def/meow.wav",` +
		`"_latest_artifact_path":"wandb-artifact://entity/project/sounds:latest/meow.wav",` +
		`"sha256":"ddd",` +
		`"size":2048,` +
		`"caption":"meow"` +
		`}`

	value, err := convert(t, audio, "audio-file")

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"extension_type": "wandb-audio",
		"schema_version": 1,
		"wb_media_type": "audio-file",
		"sha256": "ddd",
		"size": 2048,
		"uri": "wandb-artifact://_id/def/meow.wav",
		"caption": "meow"
	}`, value)
}
