package pathtree

import (
	"iter"
)

// Iter is an iterator over a PathTree.
//
// An iterator may be used any number of times. It should be consumed quickly.
// The behavior is undefined if the data is modified.
//
// Iterators are not concurrency-aware and may only be used in one goroutine.
type Iter[T any] interface {
	// Children iterates over all children of the tree.
	Children() iter.Seq2[string, IterNode[T]]

	// Child returns the node with the given key.
	//
	// Returns nil if there's no node for the key.
	Child(key string) IterNode[T]
}

// IterNode is a node in a PathTree iterator.
type IterNode[T any] interface {
	// IsLeaf reports whether this is a leaf node.
	IsLeaf() bool

	// Leaf is the node's value, if it's a leaf node.
	Leaf() T

	// Subtree is the node's subtree iterator, if it's a non-leaf node.
	Subtree() Iter[T]
}

// IsEmpty reports whether the tree has no leaf values.
func IsEmpty[T any](tree Iter[T]) bool {
	for range Leaves(tree) {
		return false
	}

	return true
}

// Leaves returns an iterator over a tree's leaf nodes.
func Leaves[T any](tree Iter[T]) iter.Seq2[TreePath, T] {
	return func(yield func(TreePath, T) bool) {
		_ = leaves(nil, tree, yield)
	}
}

func leaves[T any](
	prefix []string,
	tree Iter[T],
	yield func(TreePath, T) bool,
) bool {
	keyIdx := len(prefix)

	// Avoid unnecessary allocations by reusing the prefix slice while
	// visiting children. The function PathwithPrefix always copies the
	// slice.
	nodePath := prefix
	nodePath = append(nodePath, "")

	for key, node := range tree.Children() {
		nodePath[keyIdx] = key

		var keepGoing bool
		if node.IsLeaf() {
			keepGoing = yield(PathWithPrefix(prefix, key), node.Leaf())
		} else {
			keepGoing = leaves(nodePath, node.Subtree(), yield)
		}

		if !keepGoing {
			return false
		}
	}

	return true
}
