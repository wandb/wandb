package pathtree

import "iter"

// KeyIter is an iterator over a PathTree's labels ignoring its leaf values.
type KeyIter interface {
	Child(key string) KeyIterNode
	Children() iter.Seq2[string, KeyIterNode]
}

// KeyIterNode is a node in a key-only PathTree iterator.
type KeyIterNode interface {
	// IsLeaf reports whether this is a leaf node.
	IsLeaf() bool

	// Subtree is the node's subtree iterator, if it's a non-leaf node.
	Subtree() KeyIter
}

// KeysOnly turns an Iter[T] into a KeyIter.
func KeysOnly[T any](tree Iter[T]) KeyIter {
	return keyTree[T]{inner: tree}
}

type keyTree[T any] struct{ inner Iter[T] }
type keyNode[T any] struct{ inner IterNode[T] }

func (t keyTree[T]) Child(key string) KeyIterNode {
	if child := t.inner.Child(key); child != nil {
		return keyNode[T]{inner: child}
	} else {
		return nil
	}
}

func (t keyTree[T]) Children() iter.Seq2[string, KeyIterNode] {
	return func(yield func(string, KeyIterNode) bool) {
		for key, node := range t.inner.Children() {
			if !yield(key, keyNode[T]{inner: node}) {
				return
			}
		}
	}
}

func (n keyNode[T]) IsLeaf() bool {
	return n.inner.IsLeaf()
}

func (n keyNode[T]) Subtree() KeyIter {
	return keyTree[T]{inner: n.inner.Subtree()}
}
