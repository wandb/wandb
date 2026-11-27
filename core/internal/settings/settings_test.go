package settings_test

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestHistoryValueEncoding(t *testing.T) {
	for _, test := range []struct {
		name                       string
		json, typed                *wrapperspb.BoolValue
		wantJSON, wantTyped, valid bool
	}{
		{"default", nil, nil, true, false, true},
		{"json", wrapperspb.Bool(true), wrapperspb.Bool(false), true, false, true},
		{"typed", wrapperspb.Bool(false), wrapperspb.Bool(true), false, true, true},
		{"dual", wrapperspb.Bool(true), wrapperspb.Bool(true), true, true, true},
		{"typed with omitted json", nil, wrapperspb.Bool(true), true, true, true},
		{"disabled", wrapperspb.Bool(false), wrapperspb.Bool(false), false, false, false},
		{"disabled with omitted typed", wrapperspb.Bool(false), nil, false, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := settings.From(&spb.Settings{
				XHistoryValueEncodingJson:  test.json,
				XHistoryValueEncodingTyped: test.typed,
			})
			assert.Equal(t, test.wantJSON, s.IsHistoryValueEncodingJSON())
			assert.Equal(t, test.wantTyped, s.IsHistoryValueEncodingTyped())
			if test.valid {
				assert.NoError(t, s.ValidateHistoryValueEncoding())
			} else {
				assert.ErrorContains(t, s.ValidateHistoryValueEncoding(), "at least one")
			}
		})
	}
}

func TestFileStreamHistoryEncoding(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value *wrapperspb.StringValue
		want  string
		warn  bool
	}{
		{name: "unset", want: "jsonl"},
		{name: "jsonl", value: wrapperspb.String("jsonl"), want: "jsonl"},
		{name: "proto", value: wrapperspb.String(" Proto+V1 "), want: "proto+v1"},
		{name: "invalid", value: wrapperspb.String("cbor"), want: "jsonl", warn: true},
		{name: "empty", value: wrapperspb.String(""), want: "jsonl", warn: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			s := settings.From(&spb.Settings{XFileStreamHistoryEncoding: tt.value})

			assert.Equal(t, tt.want, s.FileStreamHistoryEncoding(logger))
			if tt.warn {
				assert.Contains(
					t, logs.String(), "Ignoring unsupported x_file_stream_history_encoding",
				)
			} else {
				assert.Empty(t, logs.String())
			}
		})
	}
}
