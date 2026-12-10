package media

import (
	"encoding/json"
	"fmt"

	ces "github.com/wandb/cwevals-go"
)

const (
	imageListType = "image-list"

	imageListExtensionType ces.EvalTableColumnNewParamsDatasetFieldsExtensionType = "wandb-image-list"
)

// imageListV1 models the schema absent from the vendored CES client.
type imageListV1 struct {
	ExtensionType ces.EvalTableColumnNewParamsDatasetFieldsExtensionType `json:"extension_type"`
	SchemaVersion int                                                    `json:"schema_version"`
	Items         []ces.WandbImageV1Param                                `json:"items"`
}

func (c *Converter) imageListValue(
	mediaJSON json.RawMessage,
	_ string,
) (any, error) {
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(mediaJSON, &list); err != nil {
		return nil, invalidMediaError(err)
	}

	// CES distinguishes an empty image list from a null cell.
	items := make([]ces.WandbImageV1Param, len(list.Items))
	for i, item := range list.Items {
		var image wandbImage
		if err := json.Unmarshal(item, &image); err != nil {
			return nil, fmt.Errorf("image list item %d: invalid media: %v", i+1, err)
		}
		if image.Type != imageType {
			return nil, fmt.Errorf(
				"image list item %d: expected %s media, got %q",
				i+1, imageType, image.Type)
		}
		uri, err := c.uri(image.wandbFile)
		if err != nil {
			return nil, fmt.Errorf("image list item %d: %v", i+1, err)
		}
		items[i], err = c.encodeImage(image, uri)
		if err != nil {
			return nil, fmt.Errorf("image list item %d: %v", i+1, err)
		}
	}
	return imageListV1{
		ExtensionType: imageListExtensionType,
		SchemaVersion: SchemaVersion,
		Items:         items,
	}, nil
}
