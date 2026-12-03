package media_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvert_ImageList(t *testing.T) {
	first := `{"_type":"image-file","path":"cat.png","format":"png","sha256":"cat","size":1,
        "boxes":{"predictions":{"_type":"boxes2D","path":"cat.boxes2D.json","sha256":"boxes","size":3}}}`
	second := `{"_type":"image-file","artifact_path":"wandb-artifact://abc/media/dog.png",
        "format":"png","sha256":"dog","size":2,
        "masks":{"ground_truth":{"_type":"mask","path":"dog.mask.png","sha256":"mask","size":4}}}`

	converted, err := convert(t, imageList(first+","+second+","+first), "image-list")

	require.NoError(t, err)
	var list struct {
		ExtensionType string            `json:"extension_type"`
		SchemaVersion int               `json:"schema_version"`
		Items         []json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(converted), &list))
	assert.Equal(t, "wandb-image-list", list.ExtensionType)
	assert.Equal(t, 1, list.SchemaVersion)
	require.Len(t, list.Items, 3)
	for i, original := range []string{first, second, first} {
		singleImage, err := convert(t, original, "image-file")
		require.NoError(t, err)
		assert.JSONEq(t, singleImage, string(list.Items[i]))
	}
}

const imageListTestItem = `{"_type":"image-file","path":"cat.png","format":"png",` +
	`"sha256":"cat","size":1}`

func TestConvert_ImageListValidatesItems(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantError string
	}{
		{"missing items", `{"_type":"image-list"}`, "must contain an items array"},
		{"null items", `{"_type":"image-list","items":null}`, "must contain an items array"},
		{
			"null child",
			imageList(imageListTestItem + ",null"),
			"image list item 2: expected image-file",
		},
		{
			"mixed media",
			imageList(imageListTestItem + `,{"_type":"video-file","path":"clip.mp4"}`),
			"image list item 2: expected image-file",
		},
		{
			"nested list",
			imageList(imageList(imageListTestItem)),
			"image list item 1: expected image-file",
		},
		{
			"129 images",
			imageList(strings.Repeat(imageListTestItem+",", 128) + imageListTestItem),
			"must have at most 128",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := convert(t, test.input, "image-list")
			require.ErrorContains(t, err, test.wantError)
		})
	}
}

func TestConvert_ImageListAcceptsMaxItems(t *testing.T) {
	const itemCount = 128
	items := strings.Repeat(imageListTestItem+",", itemCount-1) + imageListTestItem

	converted, err := convert(t, imageList(items), "image-list")

	require.NoError(t, err)
	assert.Equal(t, itemCount, strings.Count(converted, `"wb_media_type":"image-file"`))
}

func TestConvert_ImageListEnforcesWholeCellSizeLimit(t *testing.T) {
	const captionBytes = 1_800_000
	image := `{"_type":"image-file","path":"cat.png","format":"png","sha256":"cat",` +
		`"size":1,"caption":"` + strings.Repeat("a", captionBytes) + `"}`
	_, err := convert(t, image, "image-file")
	require.NoError(t, err)

	_, err = convert(t, imageList(image+","+image), "image-list")

	require.ErrorContains(t, err, "must be under 3500000")
}

func imageList(items string) string {
	return `{"_type":"image-list","items":[` + items + `]}`
}
