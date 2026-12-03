package media

import (
	"encoding/json"
	"errors"
	"fmt"

	ces "github.com/wandb/cwevals-go"
)

const (
	imageListType     = "image-list"
	maxImageListItems = 128

	imageListExtensionType ces.EvalTableColumnNewParamsDatasetFieldsExtensionType = "wandb-image-list"
)

// imageListV1 models the schema absent from the vendored CES client.
type imageListV1 struct {
	ExtensionType ces.EvalTableColumnNewParamsDatasetFieldsExtensionType `json:"extension_type"`
	SchemaVersion int                                                    `json:"schema_version"`
	Items         []ces.WandbImageV1Param                                `json:"items"`
}

func (c *Converter) imageListValue(mediaJSON json.RawMessage) (any, error) {
	var list struct {
		Type  string            `json:"_type"`
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(mediaJSON, &list); err != nil {
		return nil, invalidMediaError(err)
	}
	if list.Type != imageListType {
		return nil, fmt.Errorf("expected %s media, got %q", imageListType, list.Type)
	}
	if list.Items == nil {
		return nil, errors.New("image list must contain an items array")
	}
	if len(list.Items) > maxImageListItems {
		return nil, fmt.Errorf(
			"image list has %d items, must have at most %d",
			len(list.Items), maxImageListItems,
		)
	}

	items := make([]ces.WandbImageV1Param, len(list.Items))
	for i, item := range list.Items {
		uri, err := c.fileURI(item, imageType)
		if err != nil {
			return nil, fmt.Errorf("image list item %d: %v", i+1, err)
		}
		items[i], err = c.imageValue(item, uri)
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
