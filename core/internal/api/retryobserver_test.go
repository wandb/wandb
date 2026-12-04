package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetryObserver(t *testing.T) {
	ctx := withRetryObserver(context.Background())

	setLastRetriedError(ctx, "some error", 429)

	assert.Equal(t, "some error", lastRetriedError(ctx))
	assert.Equal(t, 429, lastRetriedStatusCode(ctx))
}

func TestNoRetryObserver(t *testing.T) {
	ctx := context.Background()

	assert.NotPanics(t, func() { setLastRetriedError(ctx, "some error", 429) })
	assert.Empty(t, lastRetriedError(ctx))
	assert.Zero(t, lastRetriedStatusCode(ctx))
}
