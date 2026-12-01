package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const bokehType = "bokeh-file"

func (c *Converter) bokehValue(mediaJSON json.RawMessage, uri string) (any, error) {
	var file captionedWandbFile
	if err := json.Unmarshal(mediaJSON, &file); err != nil {
		return nil, invalidMediaError(err)
	}
	value := ces.WandbBokehV1Param{
		ExtensionType: ces.F(ces.WandbBokehV1ExtensionTypeWandbBokeh),
		SchemaVersion: ces.F(ces.WandbBokehV1SchemaVersion1),
		Sha256:        ces.F(file.Sha256),
		Size:          ces.F(file.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbBokehV1WbMediaTypeBokehFile),
	}
	if file.Caption != nil {
		value.Caption = ces.F(*file.Caption)
	}
	return value, nil
}
