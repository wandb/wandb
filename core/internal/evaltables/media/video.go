package media

import (
	ces "github.com/wandb/cwevals-go"
)

const videoType = "video-file"

func (c *Converter) videoValue(video *wandbMedia, uri string) (any, error) {

	value := ces.WandbVideoV1Param{
		ExtensionType: ces.F(ces.WandbVideoV1ExtensionTypeWandbVideo),
		SchemaVersion: ces.F(ces.WandbVideoV1SchemaVersion1),
		Sha256:        ces.F(video.Sha256),
		Size:          ces.F(video.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbVideoV1WbMediaTypeVideoFile),
	}
	if video.Caption != nil {
		value.Caption = ces.F(*video.Caption)
	}
	if video.Width != nil {
		value.Width = ces.F(*video.Width)
	}
	if video.Height != nil {
		value.Height = ces.F(*video.Height)
	}
	return value, nil
}
