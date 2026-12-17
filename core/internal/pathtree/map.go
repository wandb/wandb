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

type mapNode[T, S any] struct {
	inner IterNode[T]

	// fn is the function to apply.
	//
	// It is set to nil once it's used, and its result is stored.
	fn func(T) (S, bool)

	fnResult S
	fnOk     bool
}

func (t mapTree[T, S]) Children() iter.Seq2[string, IterNode[S]] {
	return func(yield func(string, IterNode[S]) bool) {
		for key, node := range t.inner.Children() {
			if !yield(key, &mapNode[T, S]{inner: node, fn: t.fn}) {
				return
			}
		}
	}
}

func (t mapTree[T, S]) Child(key string) IterNode[S] {
	if child := t.inner.Child(key); child != nil {
		return &mapNode[T, S]{inner: child, fn: t.fn}
	} else {
		return nil
	}
}

func (n *mapNode[T, S]) IsLeaf() bool {
	if !n.inner.IsLeaf() {
		return false
	}

	_, ok := n.leaf()
	return ok
}

func (n *mapNode[T, S]) Leaf() S {
	leaf, _ := n.leaf()
	return leaf
}

// leaf returns the cached result of applying fn.
func (n *mapNode[T, S]) leaf() (S, bool) {
	if n.fn != nil {
		n.fnResult, n.fnOk = n.fn(n.inner.Leaf())
		n.fn = nil
	}

	return n.fnResult, n.fnOk
}

func (n *mapNode[T, S]) Subtree() Iter[S] {
	if n.fn == nil {
		// In this case, this node is a rejected leaf. It should act like
		// an inner node with no children.
		return treeData[S](nil)
	}

	return mapTree[T, S]{
		inner: n.inner.Subtree(),
		fn:    n.fn,
	}
}
