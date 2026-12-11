package media_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvert_Image(t *testing.T) {
	// W&B media JSON, as from Python's Image.to_json.
	image := `{` +
		`"_type":"image-file",` +
		`"path":"media/eval_tables/images/eval/cat.png",` +
		`"sha256":"aaa",` +
		`"size":1024,` +
		`"format":"png",` +
		`"width":32,` +
		`"height":24,` +
		`"caption":"a cat",` +
		`"grouping":1,` +
		`"boxes":{"predictions":{` +
		`"_type":"boxes2D",` +
		`"path":"media/eval_tables/boxes/eval/cat.boxes2D.json",` +
		`"sha256":"bbb",` +
		`"size":10` +
		`}},` +
		`"masks":{"truth":{` +
		`"_type":"mask",` +
		`"artifact_path":"wandb-artifact://_id/abc/mask.png",` +
		`"sha256":"ccc",` +
		`"size":20` +
		`}}` +
		`}`

	value, err := convert(t, image, "image-file")

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"extension_type": "wandb-image",
		"schema_version": 1,
		"wb_media_type": "image-file",
		"format": "png",
		"sha256": "aaa",
		"size": 1024,
		"uri": "wandb-run-file://test-entity/test-project/test-run/media/eval_tables/images/eval/cat.png",
		"width": 32,
		"height": 24,
		"caption": "a cat",
		"boxes": {"predictions": {
			"_type": "boxes2D",
			"sha256": "bbb",
			"size": 10,
			"uri": "wandb-run-file://test-entity/test-project/test-run/media/eval_tables/boxes/eval/cat.boxes2D.json"
		}},
		"masks": {"truth": {
			"_type": "mask",
			"sha256": "ccc",
			"size": 20,
			"uri": "wandb-artifact://_id/abc/mask.png"
		}}
	}`, value)
}

func TestConvert_RejectsImageOverlayWithoutFile(t *testing.T) {
	_, err := convert(t,
		`{"_type":"image-file","path":"a.png","format":"png",`+
			`"sha256":"a","size":1,"boxes":{"b":{"_type":"boxes2D"}}}`,
		"image-file")

	assert.EqualError(t, err, `boxes "b": media has no path or artifact path`)
}
