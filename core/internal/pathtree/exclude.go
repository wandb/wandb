package pathtree

import "iter"

// Exclude iterates over `source`, pruning nodes (leaves and subtrees)
// that correspond leaf nodes of `exclude`.
func Exclude[T any](
	source Iter[T],
	exclude KeyIter,
) Iter[T] {
	return excludeTree[T]{
		source:  source,
		exclude: exclude,
	}
}

type excludeTree[T any] struct {
	source  Iter[T]
	exclude KeyIter
}

type excludeNode[T any] struct {
	source  IterNode[T]
	exclude KeyIterNode
}

func (t excludeTree[T]) Child(key string) IterNode[T] {
	sourceChild := t.source.Child(key)
	excludeChild := t.exclude.Child(key)

	switch {
	case sourceChild == nil:
		return nil

	case excludeChild == nil:
		return sourceChild

	case excludeChild.IsLeaf():
		return nil

	default:
		return excludeNode[T]{
			source:  sourceChild,
			exclude: excludeChild,
		}
	}
}

func (t excludeTree[T]) Children() iter.Seq2[string, IterNode[T]] {
	return func(yield func(string, IterNode[T]) bool) {
		for key, node := range t.source.Children() {
			excludeChild := t.exclude.Child(key)

			switch {
			case excludeChild == nil:
				if !yield(key, node) {
					return
				}

			case excludeChild.IsLeaf():
				continue

			default:
				if !yield(key, excludeNode[T]{
					source:  node,
					exclude: excludeChild,
				}) {
					return
				}
			}
		}
	}
}

func (n excludeNode[T]) IsLeaf() bool {
	return n.source.IsLeaf()
}

func (n excludeNode[T]) Leaf() T {
	return n.source.Leaf()
}

func (n excludeNode[T]) Subtree() Iter[T] {
	return excludeTree[T]{
		source:  n.source.Subtree(),
		exclude: n.exclude.Subtree(),
	}
}
