package settings_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestIsDeleteMediaAfterUpload(t *testing.T) {
	tests := []struct {
		name     string
		proto    *spb.Settings
		expected bool
	}{
		{"unset", &spb.Settings{}, false},
		{
			"enabled",
			&spb.Settings{
				DeleteMediaAfterUpload: wrapperspb.Bool(true),
			},
			true,
		},
		{
			"enabled but offline",
			&spb.Settings{
				DeleteMediaAfterUpload: wrapperspb.Bool(true),
				XOffline:               wrapperspb.Bool(true),
			},
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := settings.From(tt.proto)

			assert.Equal(t, tt.expected, s.IsDeleteMediaAfterUpload())
		})
	}
}
