package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const videoType = "video-file"

// wandbVideo is the W&B media JSON of a wandb.Video.
type wandbVideo struct {
	wandbFile
	Caption *string `json:"caption"`
	Width   *int64  `json:"width"`
	Height  *int64  `json:"height"`
}

func (c *Converter) videoValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var video wandbVideo
	if err := json.Unmarshal(mediaJSON, &video); err != nil {
		return nil, invalidMediaError(err)
	}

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
