package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const htmlType = "html-file"

func (c *Converter) htmlValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var file wandbFile
	if err := json.Unmarshal(mediaJSON, &file); err != nil {
		return nil, invalidMediaError(err)
	}
	return ces.WandbHTMLV1Param{
		ExtensionType: ces.F(ces.WandbHTMLV1ExtensionTypeWandbHTML),
		SchemaVersion: ces.F(ces.WandbHTMLV1SchemaVersion1),
		Sha256:        ces.F(file.Sha256),
		Size:          ces.F(file.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbHTMLV1WbMediaTypeHTMLFile),
	}, nil
}
