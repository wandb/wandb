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

func (c *Converter) imageValue(mediaJSON json.RawMessage, uri string) (any, error) {
	return c.imageExtensionValue(mediaJSON, uri)
}

func (c *Converter) imageExtensionValue(
	mediaJSON json.RawMessage,
	uri string,
) (ces.WandbImageV1Param, error) {
	var image wandbImage
	if err := json.Unmarshal(mediaJSON, &image); err != nil {
		return ces.WandbImageV1Param{}, invalidMediaError(err)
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
		boxes, err := overlayValues(c, "boxes", image.Boxes,
			func(box wandbFile, uri string) ces.WandbImageBoxesV1Param {
				return ces.WandbImageBoxesV1Param{
					Sha256: ces.F(box.Sha256),
					Size:   ces.F(box.Size),
					Uri:    ces.F(uri),
					Type:   ces.F(ces.WandbImageBoxesV1_Type(box.Type)),
				}
			})
		if err != nil {
			return ces.WandbImageV1Param{}, err
		}
		value.Boxes = ces.F(boxes)
	}

	if image.Masks != nil {
		masks, err := overlayValues(c, "masks", image.Masks,
			func(mask wandbFile, uri string) ces.WandbImageMaskV1Param {
				return ces.WandbImageMaskV1Param{
					Sha256: ces.F(mask.Sha256),
					Size:   ces.F(mask.Size),
					Uri:    ces.F(uri),
					Type:   ces.F(ces.WandbImageMaskV1_Type(mask.Type)),
				}
			})
		if err != nil {
			return ces.WandbImageV1Param{}, err
		}
		value.Masks = ces.F(masks)
	}

	return value, nil
}

// overlayValues returns the CES values of an image's box or mask files.
func overlayValues[T any](
	c *Converter,
	kind string,
	files map[string]wandbFile,
	value func(file wandbFile, uri string) T,
) (map[string]T, error) {
	values := make(map[string]T, len(files))
	for key, file := range files {
		uri, err := c.uri(file)
		if err != nil {
			return nil, fmt.Errorf("%s %q: %v", kind, key, err)
		}
		values[key] = value(file, uri)
	}
	return values, nil
}
