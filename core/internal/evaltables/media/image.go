package media

import (
	"encoding/json"
	"fmt"

	ces "github.com/wandb/cwevals-go"
)

const imageType = "image-file"

// wandbImage is the W&B media JSON of a wandb.Image.
type wandbImage struct {
	wandbFile
	Format  string               `json:"format"`
	Caption *string              `json:"caption"`
	Width   *int64               `json:"width"`
	Height  *int64               `json:"height"`
	Boxes   map[string]wandbFile `json:"boxes"`
	Masks   map[string]wandbFile `json:"masks"`
}

func (c *Converter) imageValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var image wandbImage
	if err := json.Unmarshal(mediaJSON, &image); err != nil {
		return nil, invalidMediaError(err)
	}

	value := ces.WandbImageV1Param{
		ExtensionType: ces.F(ces.WandbImageV1ExtensionTypeWandbImage),
		Format:        ces.F(image.Format),
		SchemaVersion: ces.F(ces.WandbImageV1SchemaVersion1),
		Sha256:        ces.F(image.Sha256),
		Size:          ces.F(image.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbImageV1WbMediaTypeImageFile),
	}
	if image.Caption != nil {
		value.Caption = ces.F(*image.Caption)
	}
	if image.Width != nil {
		value.Width = ces.F(*image.Width)
	}
	if image.Height != nil {
		value.Height = ces.F(*image.Height)
	}

	if image.Boxes != nil {
		boxes := make(map[string]ces.WandbImageBoxesV1Param, len(image.Boxes))
		for key, box := range image.Boxes {
			uri, err := c.uri(box)
			if err != nil {
				return nil, fmt.Errorf("boxes %q: %v", key, err)
			}
			boxes[key] = ces.WandbImageBoxesV1Param{
				Sha256: ces.F(box.Sha256),
				Size:   ces.F(box.Size),
				Uri:    ces.F(uri),
				Type:   ces.F(ces.WandbImageBoxesV1_Type(box.Type)),
			}
		}
		value.Boxes = ces.F(boxes)
	}

	if image.Masks != nil {
		masks := make(map[string]ces.WandbImageMaskV1Param, len(image.Masks))
		for key, mask := range image.Masks {
			uri, err := c.uri(mask)
			if err != nil {
				return nil, fmt.Errorf("masks %q: %v", key, err)
			}
			masks[key] = ces.WandbImageMaskV1Param{
				Sha256: ces.F(mask.Sha256),
				Size:   ces.F(mask.Size),
				Uri:    ces.F(uri),
				Type:   ces.F(ces.WandbImageMaskV1_Type(mask.Type)),
			}
		}
		value.Masks = ces.F(masks)
	}

	return value, nil
}
