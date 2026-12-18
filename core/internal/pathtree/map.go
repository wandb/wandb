package pathtree

import "iter"

// Map transforms a tree iterator to apply the given function to all leaves.
func Map[T, S any](tree Iter[T], fn func(T) S) Iter[S] {
	return FilterMap(tree, func(t T) (S, bool) {
		return fn(t), true
	})
}

// FilterMap applies the function to all leaves of the tree and keeps only
// those leaves where the function's second return value is true.
func FilterMap[T, S any](tree Iter[T], fn func(T) (S, bool)) Iter[S] {
	return mapTree[T, S]{inner: tree, fn: fn}
}

type mapTree[T, S any] struct {
	inner Iter[T]
	fn    func(T) (S, bool)
}

func (t mapTree[T, S]) Children() iter.Seq2[string, IterNode[S]] {
	return func(yield func(string, IterNode[S]) bool) {
		for key, node := range t.inner.Children() {
			keepGoing := true

			if !node.IsLeaf() {
				keepGoing = yield(key, InnerNode(mapTree[T, S]{
					inner: node.Subtree(),
					fn:    t.fn,
				}))
			} else if value, ok := t.fn(node.leaf); ok {
				keepGoing = yield(key, LeafNode(value))
			}

			if !keepGoing {
				return
			}
		}
	}
}
