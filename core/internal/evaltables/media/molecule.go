package media

import (
	"encoding/json"

	ces "github.com/wandb/cwevals-go"
)

const moleculeType = "molecule-file"

func (c *Converter) moleculeValue(
	mediaJSON json.RawMessage,
	uri string,
) (any, error) {
	var file captionedWandbFile
	if err := json.Unmarshal(mediaJSON, &file); err != nil {
		return nil, invalidMediaError(err)
	}
	value := ces.WandbMoleculeV1Param{
		ExtensionType: ces.F(ces.WandbMoleculeV1ExtensionTypeWandbMolecule),
		SchemaVersion: ces.F(ces.WandbMoleculeV1SchemaVersion1),
		Sha256:        ces.F(file.Sha256),
		Size:          ces.F(file.Size),
		Uri:           ces.F(uri),
		WbMediaType:   ces.F(ces.WandbMoleculeV1WbMediaTypeMoleculeFile),
	}
	if file.Caption != nil {
		value.Caption = ces.F(*file.Caption)
	}
	return value, nil
}
