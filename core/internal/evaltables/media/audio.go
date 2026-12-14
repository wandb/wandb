package media

import (
	ces "github.com/wandb/cwevals-go"
)

const audioType = "audio-file"

func (c *Converter) audioValue(audio *wandbMedia, uri string) (any, error) {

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
