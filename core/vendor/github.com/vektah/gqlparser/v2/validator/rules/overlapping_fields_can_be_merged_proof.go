package rules

import (
	"slices"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
)

// fieldMergeProver proves that a selection set has no fields that cannot be merged, in time
// roughly linear in the document, so that OverlappingFieldsCanBeMergedRule only has to run
// its pairwise comparison, which is quadratic, on documents it cannot prove.
//
// It adapts the algorithm XING published as "GraphQL Overlapping Fields Can Be Merged Fast",
// which Sangria implements. Instead of comparing every pair of fields that share a response
// name, it merges them into one group and compares each with a representative. That is
// enough because each condition the pairwise rule checks is an equivalence:
//
//   - Every field in a group must have the same shape: the same list and non-null wrappers
//     around either the same leaf type or a composite type. Their merged subfields must too.
//   - Fields that could apply to the same object must also have the same name and the same
//     arguments, and so must their merged subfields. Two fields can never apply to the same
//     object when their parents are different object types, and that carries down to their
//     subfields, so a group is split into one partition per object type: the fields under
//     it, plus every field under an interface or union.
//
// It only ever proves: false means "not proven", and covers documents it does not handle,
// such as fields the walker could not resolve and fragment cycles, as well as real
// conflicts. The pairwise rule decides those and writes their errors.
type fieldMergeProver struct {
	schema *ast.Schema
	// ids numbers the selection sets the prover has seen, so that a set of them has a
	// short key that does not depend on order.
	ids map[selectionSetKey]int
	// shapes and merges hold, per set of selection sets merged together, the result of
	// sameShape and canMerge. Without them, a fragment reached through two aliased fields
	// in each of n nested fragments is checked 2^n times.
	shapes map[string]proofState
	merges map[string]proofState
}

// proofState is how far proving a set of selection sets has got. The zero value means it
// has not been started.
type proofState int

const (
	proofInProgress proofState = iota + 1
	proofHolds
	proofFails
)

func newFieldMergeProver(schema *ast.Schema) *fieldMergeProver {
	return &fieldMergeProver{
		schema: schema,
		ids:    make(map[selectionSetKey]int),
		shapes: make(map[string]proofState),
		merges: make(map[string]proofState),
	}
}

// provesNoConflicts reports whether it can prove that the fields within root, and within
// every selection set nested in it or in the fragments it spreads, can all be merged.
//
// Requires: the walker has annotated root and the fragments it reaches.
// Ensures:  returns true only if the pairwise rule finds no conflict within root or within
// any selection set nested in it.
func (p *fieldMergeProver) provesNoConflicts(root ast.SelectionSet) bool {
	sets := []ast.SelectionSet{root}
	return p.canMerge(sets) && p.sameShape(sets)
}

// sameShape reports whether every group of fields merged from sets, and every group merged
// from their subfields, has one shape.
func (p *fieldMergeProver) sameShape(sets []ast.SelectionSet) bool {
	return p.memo(p.shapes, sets, func() bool {
		for _, group := range collectFieldGroups(sets) {
			if !p.resolved(group) {
				return false
			}
			first := group[0].Definition.Type
			for _, field := range group[1:] {
				if doTypesConflict(p.schema, first, field.Definition.Type) {
					return false
				}
			}
			if children := subSelectionSets(group); children != nil && !p.sameShape(children) {
				return false
			}
		}
		return true
	})
}

// canMerge reports whether, in every group of fields merged from sets, the fields that
// could apply to the same object have the same name and arguments, and whether their
// merged subfields can be merged in turn.
func (p *fieldMergeProver) canMerge(sets []ast.SelectionSet) bool {
	return p.memo(p.merges, sets, func() bool {
		for _, group := range collectFieldGroups(sets) {
			if !p.resolved(group) {
				return false
			}
			for _, partition := range partitionByParent(group) {
				first := partition[0]
				for _, field := range partition[1:] {
					if field.Name != first.Name ||
						!sameArguments(field.Arguments, first.Arguments) {
						return false
					}
				}
				if children := subSelectionSets(partition); children != nil &&
					!p.canMerge(children) {
					return false
				}
			}
		}
		return true
	})
}

// memo returns the cached result of prove for sets, computing it the first time. Meeting
// sets again while proving them means a fragment cycle, which is answered as not proven:
// NoFragmentCyclesRule reports it, and the pairwise rule decides the rest.
func (p *fieldMergeProver) memo(
	cache map[string]proofState,
	sets []ast.SelectionSet,
	prove func() bool,
) bool {
	key := p.key(sets)
	switch cache[key] {
	case proofHolds:
		return true
	case proofFails, proofInProgress:
		return false
	}
	cache[key] = proofInProgress
	holds := prove()
	cache[key] = proofFails
	if holds {
		cache[key] = proofHolds
	}
	return holds
}

// key identifies a set of selection sets regardless of order or repetition: merging a
// selection set in twice changes nothing, since a field never conflicts with itself.
// Empty selection sets hold no fields and are left out.
func (p *fieldMergeProver) key(sets []ast.SelectionSet) string {
	ids := make([]int, 0, len(sets))
	for _, set := range sets {
		if len(set) == 0 {
			continue
		}
		setKey := selectionSetKey{first: &set[0], n: len(set)}
		id, ok := p.ids[setKey]
		if !ok {
			id = len(p.ids)
			p.ids[setKey] = id
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	key := make([]byte, 0, len(ids)*4)
	for _, id := range ids {
		key = strconv.AppendInt(key, int64(id), 10)
		key = append(key, ',')
	}
	return string(key)
}

// resolved reports whether the walker resolved every field in group and its type. The
// pairwise rule treats unresolved fields specially, so the prover leaves them to it.
func (p *fieldMergeProver) resolved(group []*ast.Field) bool {
	for _, field := range group {
		if field.ObjectDefinition == nil || field.Definition == nil ||
			p.schema.Types[field.Definition.Type.Name()] == nil {
			return false
		}
	}
	return true
}

// partitionByParent splits group into the fields that could apply to the same object: one
// partition per object type, holding the fields under it and every field under an
// interface or union. With no field under an object type, the fields under interfaces and
// unions form the one partition. This matches the pairwise rule, which treats two fields as
// never applying together only when their parents are both object types and differ.
func partitionByParent(group []*ast.Field) [][]*ast.Field {
	var abstract []*ast.Field
	var partitions [][]*ast.Field
	index := make(map[string]int)
	for _, field := range group {
		if field.ObjectDefinition.Kind != ast.Object {
			abstract = append(abstract, field)
			continue
		}
		i, ok := index[field.ObjectDefinition.Name]
		if !ok {
			i = len(partitions)
			index[field.ObjectDefinition.Name] = i
			partitions = append(partitions, nil)
		}
		partitions[i] = append(partitions[i], field)
	}
	if len(partitions) == 0 {
		return [][]*ast.Field{abstract}
	}
	for i := range partitions {
		partitions[i] = append(partitions[i], abstract...)
	}
	return partitions
}

// subSelectionSets returns the non-empty selection sets of fields, or nil if there are
// none.
func subSelectionSets(fields []*ast.Field) []ast.SelectionSet {
	var sets []ast.SelectionSet
	for _, field := range fields {
		if len(field.SelectionSet) > 0 {
			sets = append(sets, field.SelectionSet)
		}
	}
	return sets
}
