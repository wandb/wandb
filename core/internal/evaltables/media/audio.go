package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const audioType = "audio-file"

// wandbAudio is the W&B media JSON of a wandb.Audio.
type wandbAudio struct {
	wandbFile
	Caption *string `json:"caption"`
}

func (c *Converter) audioValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var audio wandbAudio
	if err := json.Unmarshal(mediaJSON, &audio); err != nil {
		return nil, invalidMediaError(err)
	}

	value := ces.WandbAudioV1Param{
		ExtensionType: ces.F(ces.WandbAudioV1ExtensionTypeWandbAudio),
		SchemaVersion: ces.F(ces.WandbAudioV1SchemaVersion1),
		Sha256:        ces.F(audio.Sha256),
		Size:          ces.F(audio.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbAudioV1WbMediaTypeAudioFile),
	}
	if audio.Caption != nil {
		value.Caption = ces.F(*audio.Caption)
	}
	return value, nil
}
