package pathtree_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wandb/wandb/core/internal/pathtree"
)

func Test_Exclude(t *testing.T) {
	t1 := pathtree.New[int]()
	t1.Set(pathtree.PathOf("a", "x"), 1)
	t1.Set(pathtree.PathOf("a", "b"), 2)
	t1.Set(pathtree.PathOf("c", "x", "d"), 3)
	t1.Set(pathtree.PathOf("c", "x", "e"), 4)
	t1.Set(pathtree.PathOf("f", "g"), 5)

	t2 := pathtree.New[any]()
	t2.Set(pathtree.PathOf("a", "x"), nil)
	t2.Set(pathtree.PathOf("c", "x"), nil)

	result := pathtree.Exclude(t1.Iter(), pathtree.KeysOnly(t2.Iter()))

	// Removed leaves and subtrees should not appear at all in the output.
	assert.Nil(t, result.Child("a").Subtree().Child("x"))
	assert.Nil(t, result.Child("c").Subtree().Child("x"))

	// Non-removed nodes should remain.
	assert.NotNil(t, result.Child("a").Subtree().Child("b"))
	assert.NotNil(t, result.Child("f").Subtree().Child("g"))

	assert.Equal(t, map[string]any{
		"a": map[string]any{"b": 2},
		"f": map[string]any{"g": 5},
	}, pathtree.ToNestedMaps(result))
}
