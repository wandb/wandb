package testfixtures

import (
	"maps"
	"math"
	"slices"
)

// SameValue compares decoded values without converting integers or floats.
// Floats compare by bits, except that NaNs are equal.
func SameValue(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && (math.Float64bits(x) == math.Float64bits(y) ||
			math.IsNaN(x) && math.IsNaN(y))
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, SameValue)
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && maps.EqualFunc(x, y, SameValue)
	default:
		return a == b
	}
}

// SameHistoryValue also accepts a top-level JSONL integer in place of an equal
// typed float. Nested values use SameValue because both encodings carry JSON.
func SameHistoryValue(jsonl, typed any) bool {
	if x, ok := jsonl.(int64); ok {
		if y, ok := typed.(float64); ok {
			return y >= math.MinInt64 && y < -float64(math.MinInt64) && math.Trunc(y) == y &&
				int64(y) == x
		}
	}
	return SameValue(jsonl, typed)
}
