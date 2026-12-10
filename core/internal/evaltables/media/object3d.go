package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const object3dType = "object3D-file"

func (c *Converter) object3dValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var file captionedWandbFile
	if err := json.Unmarshal(mediaJSON, &file); err != nil {
		return nil, invalidMediaError(err)
	}
	value := ces.WandbObject3dV1Param{
		ExtensionType: ces.F(ces.WandbObject3dV1ExtensionTypeWandbObject3d),
		SchemaVersion: ces.F(ces.WandbObject3dV1SchemaVersion1),
		Sha256:        ces.F(file.Sha256),
		Size:          ces.F(file.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbObject3dV1WbMediaTypeObject3DFile),
	}
	if file.Caption != nil {
		value.Caption = ces.F(*file.Caption)
	}
	return value, nil
}
