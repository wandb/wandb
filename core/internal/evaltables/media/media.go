// Package media converts W&B media JSON to CES EvalTable extension values.
package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	ces "github.com/wandb/cwevals-go"

	"github.com/wandb/wandb/core/internal/runbranch"
)

// SchemaVersion is the schema version of the CES extension values that
// Converter produces.
const SchemaVersion = 1

const clickhouseSingleRowInsertBytesLimit = 3_500_000 // 3.5 MB

// mediaType is a W&B media type that EvalTables support.
type mediaType struct {
	extensionType ces.EvalTableColumnNewParamsDatasetFieldsExtensionType

	// value returns the CES extension value of the media, whose file has
	// the given URI.
	value func(c *Converter, media *wandbMedia, uri string) (any, error)
}

// mediaTypes maps the "_type" of each W&B media type that EvalTables support
// to how to convert it.
var mediaTypes = map[string]mediaType{
	imageType: {
		extensionType: ces.EvalTableColumnNewParamsDatasetFieldsExtensionTypeWandbImage,
		value:         (*Converter).imageValue,
	},
	audioType: {
		extensionType: ces.EvalTableColumnNewParamsDatasetFieldsExtensionTypeWandbAudio,
		value:         (*Converter).audioValue,
	},
	videoType: {
		extensionType: ces.EvalTableColumnNewParamsDatasetFieldsExtensionTypeWandbVideo,
		value:         (*Converter).videoValue,
	},
}

// ExtensionType returns the CES extension type of a W&B media type, and
// whether EvalTables support it.
func ExtensionType(
	wandbType string,
) (ces.EvalTableColumnNewParamsDatasetFieldsExtensionType, bool) {
	t, ok := mediaTypes[wandbType]
	return t.extensionType, ok
}

// Converter converts W&B media JSON to CES extension values.
type Converter struct {
	// RunPath is the run whose files relative media paths are in.
	RunPath runbranch.RunPath
}

// wandbFile is the part of W&B media JSON that identifies its file.
type wandbFile struct {
	Type         string `json:"_type"`
	Path         string `json:"path"`
	ArtifactPath string `json:"artifact_path"`
	Sha256       string `json:"sha256"`
	Size         int64  `json:"size"`
}

// wandbMedia is the W&B media JSON of any supported media type.
//
// Each type uses only some of the optional fields.
type wandbMedia struct {
	wandbFile
	Caption *string              `json:"caption"`
	Width   *int64               `json:"width"`
	Height  *int64               `json:"height"`
	Format  string               `json:"format"`
	Boxes   map[string]wandbFile `json:"boxes"`
	Masks   map[string]wandbFile `json:"masks"`
}

// Convert returns the CES extension value of W&B media JSON, as produced by
// its Python class's `to_json`.
func (c *Converter) Convert(
	mediaJSON json.RawMessage,
	wandbType string,
) (json.RawMessage, error) {
	t, ok := mediaTypes[wandbType]
	if !ok {
		return nil, fmt.Errorf("unknown media type %q", wandbType)
	}

	var media wandbMedia
	if err := json.Unmarshal(mediaJSON, &media); err != nil {
		return nil, fmt.Errorf("invalid media: %v", err)
	}
	if media.Type != wandbType {
		return nil, fmt.Errorf("expected %s media, got %q", wandbType, media.Type)
	}

	uri, err := c.uri(media.wandbFile)
	if err != nil {
		return nil, err
	}

	value, err := t.value(c, &media, uri)
	if err != nil {
		return nil, err
	}

	converted, err := marshalJSON(value)
	if err != nil {
		return nil, err
	}
	if len(converted) >= clickhouseSingleRowInsertBytesLimit {
		return nil, fmt.Errorf(
			"media value is %d bytes, must be under 3.5 MB",
			len(converted))
	}
	return converted, nil
}

// uri returns the CES URI of a media file: its artifact URI if it's in an
// artifact, and otherwise its run file URI.
func (c *Converter) uri(file wandbFile) (string, error) {
	if strings.HasPrefix(file.ArtifactPath, "wandb-artifact://") {
		return file.ArtifactPath, nil
	}

	if file.Path == "" {
		return "", errors.New("media has no path or artifact path")
	}

	components := []string{c.RunPath.Entity, c.RunPath.Project, c.RunPath.RunID}
	for component := range strings.SplitSeq(file.Path, "/") {
		if component != "" && component != "." {
			components = append(components, component)
		}
	}
	for i, component := range components {
		// PathEscape escapes "/", so a component can't add a path segment.
		components[i] = url.PathEscape(component)
	}

	return "wandb-run-file://" + strings.Join(components, "/"), nil
}

// marshalJSON returns v as JSON with HTML escaping disabled, like the rest
// of an EvalTable row.
func marshalJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
