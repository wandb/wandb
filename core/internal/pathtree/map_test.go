package pathtree_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wandb/wandb/core/internal/pathtree"
)

func Test_FilterMap(t *testing.T) {
	tree := pathtree.New[int]()
	tree.Set(pathtree.PathOf("a"), 1)
	tree.Set(pathtree.PathOf("b", "c"), 2)
	tree.Set(pathtree.PathOf("b", "d", "e"), 3)
	tree.Set(pathtree.PathOf("b", "d", "f"), 4)

	oddHalves := pathtree.FilterMap(tree.Iter(),
		func(i int) (float64, bool) {
			if i%2 == 1 {
				return float64(i) / 2.0, true
			} else {
				return 0, false
			}
		})

	assert.Equal(t, map[string]any{
		"a": float64(0.5),
		"b": map[string]any{
			"d": map[string]any{
				"e": float64(1.5),
			},
		},
	}, pathtree.ToNestedMaps(oddHalves))
}
