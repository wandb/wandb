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
}

// IterNode is a node in a PathTree iterator.
type IterNode[T any] struct {
	subtree Iter[T]
	leaf    T
}

// LeafNode creates a leaf IterNode.
func LeafNode[T any](value T) IterNode[T] {
	return IterNode[T]{leaf: value}
}

// InnerNode creates a non-leaf IterNode.
//
// The subtree must not be nil.
func InnerNode[T any](subtree Iter[T]) IterNode[T] {
	return IterNode[T]{subtree: subtree}
}

// IsLeaf returns whether this is a leaf node.
func (n IterNode[T]) IsLeaf() bool {
	return n.subtree == nil
}

// Leaf returns this node's value if it's a leaf node.
//
// Returns the default value if it's not an inner node.
func (n IterNode[T]) Leaf() T {
	return n.leaf
}

// Subtree returns this node's subtree, or nil if it's a leaf node.
func (n IterNode[T]) Subtree() Iter[T] {
	return n.subtree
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
