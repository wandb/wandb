package pathtree_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wandb/wandb/core/internal/pathtree"
)

func Test_ToNestedMaps(t *testing.T) {
	tree := pathtree.New[int]()
	tree.Set(pathtree.PathOf("a"), 1)
	tree.Set(pathtree.PathOf("b", "c"), 2)
	tree.Set(pathtree.PathOf("b", "d", "e"), 3)
	tree.Set(pathtree.PathOf("b", "d", "f"), 4)

	result := pathtree.ToNestedMaps(tree.Iter())

	assert.Equal(t, map[string]any{
		"a": 1,
		"b": map[string]any{
			"c": 2,
			"d": map[string]any{
				"e": 3,
				"f": 4,
			},
		},
	}, result)
}
