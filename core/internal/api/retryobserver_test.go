package api

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRetryObserver(t *testing.T) {
	ctx := withRetryObserver(context.Background())

	setLastRetriedError(ctx, "some error", 503)

	assert.Equal(t, "some error", lastRetriedError(ctx))
	assert.Equal(t, 503, lastRetriedHTTPStatus(ctx))

	setLastRetriedError(ctx, "connection error", 0)
	assert.Zero(t, lastRetriedHTTPStatus(ctx))
}

func TestNoRetryObserver(t *testing.T) {
	ctx := context.Background()

	assert.NotPanics(t, func() { setLastRetriedError(ctx, "some error", 503) })
	assert.Empty(t, lastRetriedError(ctx))
	assert.Zero(t, lastRetriedHTTPStatus(ctx))
}
