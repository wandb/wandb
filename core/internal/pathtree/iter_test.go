package pathtree_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wandb/wandb/core/internal/pathtree"
)

func Test_Leaves(t *testing.T) {
	tree := pathtree.New[int]()
	tree.Set(pathtree.PathOf("a"), 1)
	tree.Set(pathtree.PathOf("b", "c"), 2)
	tree.Set(pathtree.PathOf("b", "d"), 3)

	leaves := make(map[string]int)
	for path, value := range pathtree.Leaves(tree.Iter()) {
		key := strings.Join(path.Labels(), ".")
		leaves[key] = value
	}

	assert.Equal(t, map[string]int{
		"a":   1,
		"b.c": 2,
		"b.d": 3,
	}, leaves)
}

func Test_IsEmpty_NotEmpty(t *testing.T) {
	tree := pathtree.New[int]()
	tree.Set(pathtree.PathOf("a", "b", "c"), 1)
	assert.False(t, pathtree.IsEmpty(tree.Iter()))
}

func Test_IsEmpty_NoNodes(t *testing.T) {
	tree := pathtree.New[int]()
	assert.True(t, pathtree.IsEmpty(tree.Iter()))
}

func Test_IsEmpty_NoLeaves(t *testing.T) {
	tree := pathtree.New[int]()
	tree.Set(pathtree.PathOf("a", "b", "c"), 1)

	mappedTree := pathtree.FilterMap[int, int](tree.Iter(),
		func(i int) (int, bool) {
			return 0, false
		})

	assert.True(t, pathtree.IsEmpty(mappedTree))
}
