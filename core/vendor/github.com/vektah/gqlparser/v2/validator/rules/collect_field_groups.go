package rules

import "github.com/vektah/gqlparser/v2/ast"

// collectFieldGroups merges the fields of sets, including those of inline fragments and
// spread fragments, into groups that share a response name, in the order the names first
// appear. Each fragment is merged once, which also ends a fragment that spreads itself.
// An undefined fragment is skipped and collection carries on past it.
//
// Two rules depend on exactly this: fieldMergeProver, which must collect every field the
// pairwise comparison would see or it proves documents with conflicts, and
// SingleFieldSubscriptionsRule, which counts the groups at a subscription's root. A change
// here changes both.
func collectFieldGroups(sets []ast.SelectionSet) [][]*ast.Field {
	var groups [][]*ast.Field
	index := make(map[string]int)
	merged := make(map[string]bool)

	var collect func(set ast.SelectionSet)
	collect = func(set ast.SelectionSet) {
		for _, selection := range set {
			switch selection := selection.(type) {
			case *ast.Field:
				responseName := selection.Name
				if selection.Alias != "" {
					responseName = selection.Alias
				}
				i, ok := index[responseName]
				if !ok {
					i = len(groups)
					index[responseName] = i
					groups = append(groups, nil)
				}
				groups[i] = append(groups[i], selection)

			case *ast.InlineFragment:
				collect(selection.SelectionSet)

			case *ast.FragmentSpread:
				if selection.Definition == nil || merged[selection.Name] {
					continue
				}
				merged[selection.Name] = true
				collect(selection.Definition.SelectionSet)
			}
		}
	}
	for _, set := range sets {
		collect(set)
	}
	return groups
}
