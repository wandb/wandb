package media_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ces "github.com/wandb/cwevals-go"

	"github.com/wandb/wandb/core/internal/evaltables/media"
	"github.com/wandb/wandb/core/internal/runbranch"
)

// convert returns the CES extension value of W&B media JSON in a test run.
func convert(t *testing.T, mediaJSON, wandbType string) (string, error) {
	t.Helper()
	converter := &media.Converter{RunPath: runbranch.RunPath{
		Entity:  "test-entity",
		Project: "test-project",
		RunID:   "test-run",
	}}
	value, err := converter.Convert(json.RawMessage(mediaJSON), wandbType)
	return string(value), err
}

func TestExtensionType(t *testing.T) {
	testCases := []struct {
		wandbType string
		want      ces.EvalTableColumnNewParamsDatasetFieldsExtensionType
		wantOK    bool
	}{
		{"image-file", "wandb-image", true},
		{"image-list", "wandb-image-list", true},
		{"audio-file", "wandb-audio", true},
		{"video-file", "wandb-video", true},
		{"html-file", "wandb-html", true},
		{"bokeh-file", "wandb-bokeh", true},
		{"object3D-file", "wandb-object3d", true},
		{"molecule-file", "wandb-molecule", true},
		{"histogram", "", false},
	}

	for _, tc := range testCases {
		t.Run(tc.wandbType, func(t *testing.T) {
			got, ok := media.ExtensionType(tc.wandbType)

			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantOK, ok)
		})
	}
}

func TestConvert_RunFileURI(t *testing.T) {
	testCases := []struct {
		name    string
		path    string
		wantURI string
	}{
		{
			name:    "plain",
			path:    "media/a.wav",
			wantURI: "wandb-run-file://test-entity/test-project/test-run/media/a.wav",
		},
		{
			name:    "escaped",
			path:    "media/eval tables/cat#1.wav",
			wantURI: "wandb-run-file://test-entity/test-project/test-run/media/eval%20tables/cat%231.wav",
		},
		{
			name:    "empty and dot components",
			path:    "./media//a.wav",
			wantURI: "wandb-run-file://test-entity/test-project/test-run/media/a.wav",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			pathJSON, err := json.Marshal(tc.path)
			require.NoError(t, err)

			value, err := convert(t,
				`{"_type":"audio-file","path":`+string(pathJSON)+`,"sha256":"a","size":1}`,
				"audio-file")

			require.NoError(t, err)
			var got struct{ URI string }
			require.NoError(t, json.Unmarshal([]byte(value), &got))
			assert.Equal(t, tc.wantURI, got.URI)
		})
	}
}

func TestConvert_RejectsOversizedValue(t *testing.T) {
	imageJSON := func(caption string) string {
		return `{"_type":"image-file","path":"a.png","format":"png",` +
			`"sha256":"a","size":1,"caption":"` + caption + `"}`
	}

	// The size of the CES value of an image with an empty caption.
	empty, err := convert(t, imageJSON(""), "image-file")
	require.NoError(t, err)

	testCases := []struct {
		name    string
		size    int
		wantErr string
	}{
		{name: "under the limit", size: media.ClickhouseSingleRowInsertBytesLimit - 1},
		{
			name: "at the limit",
			size: media.ClickhouseSingleRowInsertBytesLimit,
			wantErr: "media value is 3500000 bytes, " +
				"must be under 3500000",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			caption := strings.Repeat("a", tc.size-len(empty))

			_, err := convert(t, imageJSON(caption), "image-file")

			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tc.wantErr)
		})
	}
}

func TestConvert_RejectsInvalidMedia(t *testing.T) {
	testCases := []struct {
		name      string
		wandbType string
		media     string
		wantErr   string
	}{
		{
			name:      "unknown media type",
			wandbType: "histogram",
			media:     `{"_type":"histogram"}`,
			wantErr:   `unknown media type "histogram"`,
		},
		{
			name:      "mismatched media type",
			wandbType: "image-file",
			media:     `{"_type":"audio-file","path":"a.wav","sha256":"a","size":1}`,
			wantErr:   `expected image-file media, got "audio-file"`,
		},
		{
			name:      "no file",
			wandbType: "audio-file",
			media:     `{"_type":"audio-file","sha256":"a","size":1}`,
			wantErr:   "media has no path or artifact path",
		},
		{
			name:      "invalid JSON",
			wandbType: "image-file",
			media:     `{"_type":`,
			wantErr:   "invalid media",
		},
		{
			name:      "invalid type-specific field",
			wandbType: "video-file",
			media:     `{"_type":"video-file","path":"a.mp4","width":"wide"}`,
			wantErr:   "invalid media",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := convert(t, tc.media, tc.wandbType)

			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestConvert_RichFileMedia(t *testing.T) {
	const caption = `,"caption":"sample"`
	testCases := []struct {
		wandbType   string
		extension   string
		file        string
		captionJSON string
	}{
		{"html-file", "wandb-html", "page.html", ""},
		{"bokeh-file", "wandb-bokeh", "plot.bokeh.json", ""},
		{"object3D-file", "wandb-object3d", "scene.pts.json", caption},
		{"molecule-file", "wandb-molecule", "sample.cif", caption},
	}
	for _, tc := range testCases {
		t.Run(tc.wandbType, func(t *testing.T) {
			uri := "wandb-artifact://abc123/media/100% ready/" + tc.file
			input := fmt.Sprintf(
				`{"_type":%q,"artifact_path":%q,"sha256":"abc","size":123%s}`,
				tc.wandbType,
				uri,
				tc.captionJSON,
			)

			value, err := convert(t, input, tc.wandbType)

			require.NoError(t, err)
			want := fmt.Sprintf(
				`{"extension_type":%q,"schema_version":1,"wb_media_type":%q,`+
					`"uri":%q,"sha256":"abc","size":123%s}`,
				tc.extension,
				tc.wandbType,
				uri,
				tc.captionJSON,
			)
			assert.JSONEq(t, want, value)
		})
	}
}
