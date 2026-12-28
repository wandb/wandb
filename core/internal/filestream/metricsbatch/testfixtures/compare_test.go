package testfixtures

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSameHistoryValue(t *testing.T) {
	assert.False(t, SameValue(int64(1), float64(1)))
	assert.True(t, SameHistoryValue(int64(1), float64(1)))
	assert.False(t, SameHistoryValue(float64(1), int64(1)))
	assert.False(t, SameHistoryValue(int64(1<<53+1), float64(1<<53)))
	assert.False(t, SameHistoryValue([]any{int64(1)}, []any{float64(1)}))
}
