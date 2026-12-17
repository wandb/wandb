package pathtree

import (
	"iter"
	"maps"
)

// ToNestedMaps turns any tree into a map-of-maps representation.
//
// Every value is either a leaf value (of type T) or a map-of-maps
// representation of a subtree.
func ToNestedMaps[T any](tree Iter[T]) map[string]any {
	return maps.Collect(TopLevelKeys(tree))
}

// TopLevelKeys iterates over the top-level keys of the PathTree.
//
// Every value is either a leaf value (of type T) or a map-of-maps
// representation of a subtree. Iteration order is not guaranteed.
func TopLevelKeys[T any](tree Iter[T]) iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for key, child := range tree.Children() {
			keepGoing := true

			if child.IsLeaf() {
				keepGoing = yield(key, child.Leaf())
			} else if subtree := ToNestedMaps(child.Subtree()); len(subtree) > 0 {
				// The subtree may be empty if all its leaves were filtered out.
				keepGoing = yield(key, subtree)
			}

			if !keepGoing {
				return
			}
		}
	}
}
