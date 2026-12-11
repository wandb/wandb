package media_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/evaltables/media"
)

const imageListTestItem = `{"_type":"image-file","path":"cat.png","format":"png",` +
	`"sha256":"cat","size":1}`

func TestConvert_ImageList(t *testing.T) {
	second := `{"_type":"image-file","artifact_path":"wandb-artifact://abc/media/dog.png",
        "format":"png","sha256":"dog","size":2,
        "masks":{"ground_truth":{"_type":"mask","path":"dog.mask.png","sha256":"mask","size":4}}}`
	originals := []string{imageListTestItem, second, imageListTestItem}

	converted, err := convert(
		t,
		imageList(imageListTestItem+","+second+","+imageListTestItem),
		"image-list",
	)

	require.NoError(t, err)
	var list struct {
		ExtensionType string            `json:"extension_type"`
		SchemaVersion int               `json:"schema_version"`
		Items         []json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(converted), &list))
	assert.Equal(t, "wandb-image-list", list.ExtensionType)
	assert.Equal(t, 1, list.SchemaVersion)
	require.Len(t, list.Items, len(originals))
	for i, original := range originals {
		singleImage, err := convert(t, original, "image-file")
		require.NoError(t, err)
		assert.JSONEq(t, singleImage, string(list.Items[i]))
	}
}

func TestConvert_EmptyImageListIsNotNull(t *testing.T) {
	converted, err := convert(t, imageList(""), "image-list")

	require.NoError(t, err)
	assert.JSONEq(t,
		`{"extension_type":"wandb-image-list","schema_version":1,"items":[]}`,
		converted)
}

func TestConvert_ImageListRejectsNestedList(t *testing.T) {
	_, err := convert(
		t, imageList(imageListTestItem+","+imageList(imageListTestItem)), "image-list")
	require.ErrorContains(t, err, "image list item 2: expected image-file")
}

func TestConvert_RejectsOversizedImageList(t *testing.T) {
	caption := strings.Repeat("a", media.ClickhouseSingleRowInsertBytesLimit/2)
	image := `{"_type":"image-file","path":"cat.png","format":"png","caption":"` +
		caption + `"}`
	_, err := convert(t, image, "image-file")
	require.NoError(t, err)

	_, err = convert(t, imageList(image+","+image), "image-list")
	require.ErrorContains(t, err, "must be under 3500000")
}

func imageList(items string) string {
	return `{"_type":"image-list","items":[` + items + `]}`
}
