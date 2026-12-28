package rules

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	//nolint:staticcheck // Validator rules each use dot imports for convenience.
	. "github.com/vektah/gqlparser/v2/validator/core"
)

// OverlappingFieldsCanBeMergedRule reports fields that share a response name but cannot
// be merged into one. It uses the default OverlappingFieldsCanBeMergedLimits.
//
// It first tries to prove each operation and fragment definition in about linear time, and
// only compares the fields of one it cannot prove in pairs, as graphql-js does, to find
// and report the conflicts. Its errors are the ones comparing in pairs always gave.
var OverlappingFieldsCanBeMergedRule = NewOverlappingFieldsCanBeMergedRule(
	OverlappingFieldsCanBeMergedLimits{},
)

const (
	// defaultMaxOverlapComparisons is the default for
	// OverlappingFieldsCanBeMergedLimits.MaxComparisons. Only definitions the prover
	// cannot prove are compared in pairs, and those already fail validation, so this only
	// decides how much work goes into finding their conflicts. The conflicting documents
	// BenchmarkOverlappingFieldsCanBeMergedLargeDocuments measures reach it in 75 to
	// 135 ms on an Apple M1 Pro.
	defaultMaxOverlapComparisons = 1_000_000
	// defaultMaxOverlapConflicts is the default for
	// OverlappingFieldsCanBeMergedLimits.MaxConflicts. It matches the 100 errors at which
	// graphql-js stops validating a document.
	defaultMaxOverlapConflicts = 100
)

// OverlappingFieldsCanBeMergedLimits bounds the work OverlappingFieldsCanBeMergedRule does
// comparing fields in pairs, which it does for the operations and fragment definitions it
// cannot prove. Those are ones with a conflict, or with a field, type or fragment cycle
// that other rules reject. Definitions too small to be worth proving are compared in pairs
// too, at a cost of at most a few thousand comparisons, so the default limits never reject
// a valid document; a MaxComparisons below a few thousand could. Comparing in pairs costs
// the square of the document, and without limits a document of a few tens of kilobytes
// with one conflict can take seconds to check and produce millions of errors.
//
// A zero field takes its default, so the zero value gives the default limits. A negative
// field means no limit.
//
// When either limit is reached, the rule stops checking the document and reports one
// error saying so, after any conflicts it found first.
type OverlappingFieldsCanBeMergedLimits struct {
	// MaxComparisons bounds the comparisons made while checking one document. One pair
	// of fields compared, one pair of fragments or of fields and a fragment considered,
	// and one response name looked up while comparing two sets of fields each count as
	// one. Defaults to 1,000,000.
	MaxComparisons int
	// MaxConflicts bounds the conflicts reported for one document. A conflict between
	// subfields counts the same as one between fields. Defaults to 100.
	MaxConflicts int
}

// NewOverlappingFieldsCanBeMergedRule returns OverlappingFieldsCanBeMergedRule with the
// given limits. Its name is the same, so it can replace that rule with
// Rules.ReplaceRule.
func NewOverlappingFieldsCanBeMergedRule(limits OverlappingFieldsCanBeMergedLimits) Rule {
	return newOverlappingFieldsCanBeMergedRule(limits, proofStrategy{
		newProver: func(schema *ast.Schema) rootProver {
			return newFieldMergeProver(schema).provesNoConflicts
		},
		minSelections: minSelectionsToProve,
	})
}

// minSelectionsToProve is how many selections a definition needs before the rule tries to
// prove it. The prover's cost is linear but has a fixed part that, for a definition of a few
// dozen selections, is more than comparing them in pairs, which is at most a few thousand
// comparisons below this size. Selections are fields, inline fragments and fragment spreads
// the walker visits for the definition: counting fragment spreads matters, since spreading
// many fragments together is quadratic in pairs even when they hold few fields.
const minSelectionsToProve = 64

// proofStrategy is how the rule decides whether to prove a definition before comparing its
// fields in pairs.
type proofStrategy struct {
	// newProver makes the prover for a document.
	newProver func(schema *ast.Schema) rootProver
	// minSelections is how many selections a definition needs before it is proved rather
	// than compared in pairs straight away.
	minSelections int
}

// rootProver reports whether it can prove that the fields within an operation or fragment
// definition, and within every selection set nested in it, can all be merged.
type rootProver func(root ast.SelectionSet) bool

// newOverlappingFieldsCanBeMergedRule returns the rule with the given limits, proving each
// large enough operation and fragment definition as strategy says before falling back to
// comparing its fields in pairs.
func newOverlappingFieldsCanBeMergedRule(
	limits OverlappingFieldsCanBeMergedLimits,
	strategy proofStrategy,
) Rule {
	limits.MaxComparisons = limitOrDefault(limits.MaxComparisons, defaultMaxOverlapComparisons)
	limits.MaxConflicts = limitOrDefault(limits.MaxConflicts, defaultMaxOverlapConflicts)
	return Rule{
		Name: "OverlappingFieldsCanBeMerged",
		RuleFunc: func(observers *Events, addError AddErrFunc) {
			ruleFuncOverlappingFieldsCanBeMerged(observers, addError, limits, strategy)
		},
	}
}

func ruleFuncOverlappingFieldsCanBeMerged(
	observers *Events,
	addError AddErrFunc,
	limits OverlappingFieldsCanBeMergedLimits,
	strategy proofStrategy,
) {
	/**
	 * Algorithm:
	 *
	 * Conflicts occur when two fields exist in a query which will produce the same
	 * response name, but represent differing values, thus creating a conflict.
	 * The algorithm below finds all conflicts via making a series of comparisons
	 * between fields. In order to compare as few fields as possible, this makes
	 * a series of comparisons "within" sets of fields and "between" sets of fields.
	 *
	 * Given any selection set, a collection produces both a set of fields by
	 * also including all inline fragments, as well as a list of fragments
	 * referenced by fragment spreads.
	 *
	 * A) Each selection set represented in the document first compares "within" its
	 * collected set of fields, finding any conflicts between every pair of
	 * overlapping fields.
	 * Note: This is the *only time* that a the fields "within" a set are compared
	 * to each other. After this only fields "between" sets are compared.
	 *
	 * B) Also, if any fragment is referenced in a selection set, then a
	 * comparison is made "between" the original set of fields and the
	 * referenced fragment.
	 *
	 * C) Also, if multiple fragments are referenced, then comparisons
	 * are made "between" each referenced fragment.
	 *
	 * D) When comparing "between" a set of fields and a referenced fragment, first
	 * a comparison is made between each field in the original set of fields and
	 * each field in the referenced set of fields.
	 *
	 * E) Also, if any fragment is referenced in the referenced selection set,
	 * then a comparison is made "between" the original set of fields and the
	 * referenced fragment (recursively referring to step D).
	 *
	 * F) When comparing "between" two fragments, first a comparison is made between
	 * each field in the first referenced set of fields and each field in the the
	 * second referenced set of fields.
	 *
	 * G) Also, any fragments referenced by the first must be compared to the
	 * second, and any fragments referenced by the second must be compared to the
	 * first (recursively referring to step F).
	 *
	 * H) When comparing two fields, if both have selection sets, then a comparison
	 * is made "between" both selection sets, first comparing the set of fields in
	 * the first selection set with the set of fields in the second.
	 *
	 * I) Also, if any fragment is referenced in either selection set, then a
	 * comparison is made "between" the other set of fields and the
	 * referenced fragment.
	 *
	 * J) Also, if two fragments are referenced in both selection sets, then a
	 * comparison is made "between" the two fragments.
	 *
	 */

	m := &overlappingFieldsCanBeMergedManager{
		maxComparisons:                 limits.MaxComparisons,
		maxConflicts:                   limits.MaxConflicts,
		strategy:                       strategy,
		comparedFieldsAndFragmentPairs: newOrderedPairSet[*sequentialFieldsMap, string](),
		comparedFragmentPairs:          pairSet{pairs: newOrderedPairSet[string, string]()},
		cachedFieldsAndFragmentNames: make(
			map[selectionSetKey]*fieldsAndFragmentNames,
		),
	}

	observers.OnOperation(func(walker *Walker, operation *ast.OperationDefinition) {
		m.checkDefinition(walker, addError, operation.SelectionSet, operation.Position)
	})
	observers.OnField(func(walker *Walker, field *ast.Field) {
		m.selections++
		if walker.CurrentOperation == nil {
			// When checking both Operation and Fragment, errors are duplicated when
			// processing FragmentDefinition referenced from Operation
			return
		}
		m.check(walker, addError, field.SelectionSet, field.Position)
	})
	observers.OnInlineFragment(func(walker *Walker, inlineFragment *ast.InlineFragment) {
		m.selections++
		m.check(walker, addError, inlineFragment.SelectionSet, inlineFragment.Position)
	})
	observers.OnFragmentSpread(func(*Walker, *ast.FragmentSpread) {
		m.selections++
	})
	observers.OnFragment(func(walker *Walker, fragment *ast.FragmentDefinition) {
		m.checkDefinition(walker, addError, fragment.SelectionSet, fragment.Position)
	})
}

// queuedSelectionSet is a selection set waiting for its operation or fragment definition
// to be proved, and the position its errors are reported at.
type queuedSelectionSet struct {
	selectionSet ast.SelectionSet
	position     *ast.Position
}

// limitOrDefault returns limit, or def when limit is zero.
func limitOrDefault(limit, def int) int {
	if limit == 0 {
		return def
	}
	return limit
}

// orderedPairSet records pairs of things already compared for conflicts, along with
// whether each pair was compared as mutually exclusive. Comparisons are made many
// times over, so memoizing them keeps this rule from re-walking the same fragments.
// The order of a pair matters here; pairSet wraps this for pairs where it does not.
// graphql-js keeps the same two structures.
type orderedPairSet[A comparable, B comparable] struct {
	data map[A]map[B]bool
}

func newOrderedPairSet[A comparable, B comparable]() orderedPairSet[A, B] {
	return orderedPairSet[A, B]{data: make(map[A]map[B]bool)}
}

func (set *orderedPairSet[A, B]) Add(a A, b B, areMutuallyExclusive bool) {
	bs := set.data[a]
	if bs == nil {
		bs = make(map[B]bool)
		set.data[a] = bs
	}
	bs[b] = areMutuallyExclusive
}

func (set *orderedPairSet[A, B]) Has(a A, b B, areMutuallyExclusive bool) bool {
	bs, ok := set.data[a]
	if !ok {
		return false
	}
	result, ok := bs[b]
	if !ok {
		return false
	}

	// areMutuallyExclusive being false is a superset of being true,
	// hence if we want to know if this PairSet "has" these two with no
	// exclusivity, we have to ensure it was added as such.
	if !areMutuallyExclusive {
		return !result
	}

	return true
}

// pairSet records pairs of fragments already compared for conflicts, by name, for
// which the order of the pair does not matter.
type pairSet struct {
	pairs orderedPairSet[string, string]
}

func (pairSet *pairSet) Add(
	a *ast.FragmentSpread,
	b *ast.FragmentSpread,
	areMutuallyExclusive bool,
) {
	pairSet.pairs.Add(a.Name, b.Name, areMutuallyExclusive)
	pairSet.pairs.Add(b.Name, a.Name, areMutuallyExclusive)
}

func (pairSet *pairSet) Has(
	a *ast.FragmentSpread,
	b *ast.FragmentSpread,
	areMutuallyExclusive bool,
) bool {
	return pairSet.pairs.Has(a.Name, b.Name, areMutuallyExclusive)
}

// fieldsAndFragmentNames is one selection set's collected fields and fragment spreads,
// cached so that every lookup of that selection set yields the same
// *sequentialFieldsMap. graphql-js caches the same thing, and the identity it gives is
// what makes the memos above terminate on a fragment cycle.
type fieldsAndFragmentNames struct {
	fieldsMap       *sequentialFieldsMap
	fragmentSpreads []*ast.FragmentSpread
}

// selectionSetKey identifies a selection set for that cache. ast.SelectionSet is a
// slice, so it cannot be a map key itself, and unlike graphql-js's SelectionSetNode
// there is no node wrapping it to key on instead. Two slices that share a first
// element and a length are the same view of the same memory, so they cannot disagree
// about their contents. Every empty selection set collects to the same empty result
// and so shares the zero key: that makes distinct empty selection sets compare equal
// below, which only ever skips comparing an empty set of fields against something,
// and such a comparison reports nothing whether it is made or skipped.
type selectionSetKey struct {
	first *ast.Selection
	n     int
}

type sequentialFieldsMap struct {
	// We can't use map[string][]*ast.Field. because map is not stable...
	seq  []string
	data map[string][]*ast.Field
}

func (m *sequentialFieldsMap) Push(responseName string, field *ast.Field) {
	fields, ok := m.data[responseName]
	if !ok {
		m.seq = append(m.seq, responseName)
	}
	fields = append(fields, field)
	m.data[responseName] = fields
}

func (m *sequentialFieldsMap) Get(responseName string) ([]*ast.Field, bool) {
	fields, ok := m.data[responseName]
	return fields, ok
}

type conflictMessageContainer struct {
	Conflicts []*ConflictMessage
}

type ConflictMessage struct {
	Message      string
	ResponseName string
	Names        []string
	SubMessage   []*ConflictMessage
	Position     *ast.Position
}

func (m *ConflictMessage) String(buf *bytes.Buffer) {
	if len(m.SubMessage) == 0 {
		buf.WriteString(m.Message)
		return
	}

	for idx, subMessage := range m.SubMessage {
		buf.WriteString(`subfields "`)
		buf.WriteString(subMessage.ResponseName)
		buf.WriteString(`" conflict because `)
		subMessage.String(buf)
		if idx != len(m.SubMessage)-1 {
			buf.WriteString(" and ")
		}
	}
}

func (m *ConflictMessage) addFieldsConflictMessage(addError AddErrFunc) {
	var buf bytes.Buffer
	m.String(&buf)
	addError(
		Message(
			`Fields "%s" conflict because %s. Use different aliases on the fields to fetch both if this was intentional.`,
			m.ResponseName,
			buf.String(),
		),
		At(m.Position),
	)
}

type overlappingFieldsCanBeMergedManager struct {
	walker *Walker

	// maxComparisons and maxConflicts are OverlappingFieldsCanBeMergedLimits with the
	// defaults applied; a negative value means no bound. maxConflicts matters because a
	// document of n copies of one field with alternating arguments has n²/4 conflicts,
	// so 52 KB of query would otherwise produce millions of errors.
	maxComparisons int
	comparisons    int
	maxConflicts   int
	conflicts      int
	// stop says why the rule stopped checking the document, and is empty while it is
	// still checking. Once it is set, every comparison returns without doing anything.
	stop string

	// strategy says when to prove a definition, and prove is the document's prover, made
	// when the first definition large enough to prove is visited, since the schema is only
	// known once the walk has started. One prover serves every definition, so its caches
	// do too.
	strategy proofStrategy
	prove    rootProver
	// selections counts what the walker has visited since the last definition, which is
	// what belongs to the next one, since the walk is post-order.
	selections int
	// queued holds, in the order they were visited, the selection sets of a definition
	// that has grown large enough to prove, until the definition is visited.
	queued []queuedSelectionSet

	// per walker.
	//
	// comparedFieldsAndFragmentPairs is keyed on the set of fields as well as the
	// fragment name because a fragment reached again while comparing a *different*
	// set of fields is a comparison that still has to happen: nested reuse of one
	// fragment is legal, and memoizing on the fragment name alone drops the
	// comparison that finds a conflict inside the reused fragment. Sets of fields are
	// compared by identity, so that is a memo rather than an unbounded traversal of a
	// fragment cycle only because they come from getFieldsAndFragmentNames.
	comparedFieldsAndFragmentPairs orderedPairSet[*sequentialFieldsMap, string]
	comparedFragmentPairs          pairSet
	cachedFieldsAndFragmentNames   map[selectionSetKey]*fieldsAndFragmentNames
}

// check compares the fields within selectionSet in pairs straight away while its definition
// is still smaller than strategy.minSelections, as the rule always did, and otherwise queues
// it until the definition can be proved. The walk is post-order, so everything selectionSet
// reaches has been visited and counted by now: checking straight away costs no more than
// comparing a small definition in pairs, and a small definition never allocates a queue.
func (m *overlappingFieldsCanBeMergedManager) check(
	walker *Walker,
	addError AddErrFunc,
	selectionSet ast.SelectionSet,
	position *ast.Position,
) {
	if m.selections < m.strategy.minSelections {
		m.report(walker, addError, selectionSet, position)
		return
	}
	if len(selectionSet) > 0 {
		m.queued = append(m.queued, queuedSelectionSet{selectionSet, position})
	}
}

// checkDefinition checks an operation or fragment definition, whose fields and inline
// fragments have all been visited by now. A small one is compared in pairs. A larger one is
// proved; if the prover cannot prove it, its queued selection sets and then its own are
// compared in pairs, in the order they were visited. Either way the errors, and their
// order, are the ones comparing in pairs always gave: a selection set checked before the
// definition grew large has no conflict if the definition is proved.
func (m *overlappingFieldsCanBeMergedManager) checkDefinition(
	walker *Walker,
	addError AddErrFunc,
	selectionSet ast.SelectionSet,
	position *ast.Position,
) {
	small := m.selections < m.strategy.minSelections
	m.selections = 0
	if small {
		m.report(walker, addError, selectionSet, position)
		return
	}

	if m.prove == nil {
		m.prove = m.strategy.newProver(walker.Schema)
	}
	if !m.prove(selectionSet) {
		for _, q := range m.queued {
			m.report(walker, addError, q.selectionSet, q.position)
		}
		m.report(walker, addError, selectionSet, position)
	}
	m.queued = m.queued[:0]
}

// report adds an error for each conflict within selectionSet. If the rule stops while
// checking it, report also adds one error at position saying why, so a document the rule
// did not finish checking never passes. Once the rule has stopped, report does nothing:
// the reason has been reported, and the rest of the document is not checked.
func (m *overlappingFieldsCanBeMergedManager) report(
	walker *Walker,
	addError AddErrFunc,
	selectionSet ast.SelectionSet,
	position *ast.Position,
) {
	if m.stopped() {
		return
	}
	m.walker = walker
	for _, conflict := range m.findConflictsWithinSelectionSet(selectionSet) {
		conflict.addFieldsConflictMessage(addError)
	}
	if m.stopped() {
		addError(Message("%s", m.stop), At(position))
	}
}

// spend charges n comparisons, as OverlappingFieldsCanBeMergedLimits.MaxComparisons
// defines them, against the budget. Counting only pairs of fields compared is not
// enough: many distinct fragments spread together cost quadratic time without comparing
// a single pair of fields.
//
// Requires: n >= 0.
// Ensures:  returns true while the work done so far is within the budget. Otherwise it
// stops the rule and returns false, now and on every later call.
func (m *overlappingFieldsCanBeMergedManager) spend(n int) bool {
	if m.stopped() {
		return false
	}
	if m.maxComparisons < 0 {
		return true
	}
	// Compared with what is left rather than summed first, so a budget near
	// math.MaxInt cannot overflow into a negative count that never stops.
	if n > m.maxComparisons-m.comparisons {
		m.halt(fmt.Sprintf(
			"Validation of overlapping fields stopped: the document exceeds the comparison limit of %d.",
			m.maxComparisons,
		))
		return false
	}
	m.comparisons += n
	return true
}

// countConflict counts a conflict between two fields against the conflict cap.
//
// Ensures: returns conflict while the cap allows one more. Otherwise it stops the rule
// and returns nil, so a document with exactly the maximum number of conflicts reports
// them all and is not stopped.
func (m *overlappingFieldsCanBeMergedManager) countConflict(
	conflict *ConflictMessage,
) *ConflictMessage {
	if m.maxConflicts >= 0 && m.conflicts >= m.maxConflicts {
		m.halt(fmt.Sprintf(
			"Validation of overlapping fields stopped: the document exceeds the conflict limit of %d.",
			m.maxConflicts,
		))
		return nil
	}
	m.conflicts++
	return conflict
}

// halt stops the rule for the given reason. It is the only place stop is set, and the
// first reason is kept, so the error names the limit that was reached first.
func (m *overlappingFieldsCanBeMergedManager) halt(reason string) {
	if !m.stopped() {
		m.stop = reason
	}
}

// stopped reports whether the rule has stopped checking the document.
func (m *overlappingFieldsCanBeMergedManager) stopped() bool {
	return m.stop != ""
}

func (m *overlappingFieldsCanBeMergedManager) findConflictsWithinSelectionSet(
	selectionSet ast.SelectionSet,
) []*ConflictMessage {
	if len(selectionSet) == 0 {
		return nil
	}

	fieldsMap, fragmentSpreads := m.getFieldsAndFragmentNames(selectionSet)

	var conflicts conflictMessageContainer

	// (A) Find find all conflicts "within" the fieldMap of this selection set.
	// Note: this is the *only place* `collectConflictsWithin` is called.
	m.collectConflictsWithin(&conflicts, fieldsMap)

	for idx, fragmentSpreadA := range fragmentSpreads {
		if m.stopped() {
			break
		}
		// (B) Then collect conflicts between these fieldMap and those represented by
		// each spread fragment name found.
		m.collectConflictsBetweenFieldsAndFragment(&conflicts, false, fieldsMap, fragmentSpreadA)

		for _, fragmentSpreadB := range fragmentSpreads[idx+1:] {
			if m.stopped() {
				break
			}
			// (C) Then compare this fragment with all other fragments found in this
			// selection set to collect conflicts between fragments spread together.
			// This compares each item in the list of fragment names to every other
			// item in that same list (except for itself).
			m.collectConflictsBetweenFragments(&conflicts, false, fragmentSpreadA, fragmentSpreadB)
		}
	}

	return conflicts.Conflicts
}

func (m *overlappingFieldsCanBeMergedManager) collectConflictsBetweenFieldsAndFragment(
	conflicts *conflictMessageContainer,
	areMutuallyExclusive bool,
	fieldsMap *sequentialFieldsMap,
	fragmentSpread *ast.FragmentSpread,
) {
	if !m.spend(1) {
		return
	}
	// Memoize so a set of fields and a fragment are not compared more than once.
	if m.comparedFieldsAndFragmentPairs.Has(
		fieldsMap,
		fragmentSpread.Name,
		areMutuallyExclusive,
	) {
		return
	}
	m.comparedFieldsAndFragmentPairs.Add(fieldsMap, fragmentSpread.Name, areMutuallyExclusive)

	if fragmentSpread.Definition == nil {
		return
	}

	fieldsMapB, fragmentSpreads := m.getFieldsAndFragmentNames(
		fragmentSpread.Definition.SelectionSet,
	)

	// Do not compare a fragment's fieldMap to itself.
	if fieldsMap == fieldsMapB {
		return
	}

	// (D) First collect any conflicts between the provided collection of fields
	// and the collection of fields represented by the given fragment.
	m.collectConflictsBetween(conflicts, areMutuallyExclusive, fieldsMap, fieldsMapB)

	// (E) Then collect any conflicts between the provided collection of fields
	// and any fragment names found in the given fragment. A fragment reached again
	// with this same collection of fields — a cycle, or this fragment spreading
	// itself — is refused by the memo above, so this recursion terminates.
	for _, fragmentSpread := range fragmentSpreads {
		m.collectConflictsBetweenFieldsAndFragment(
			conflicts,
			areMutuallyExclusive,
			fieldsMap,
			fragmentSpread,
		)
	}
}

func (m *overlappingFieldsCanBeMergedManager) collectConflictsBetweenFragments(
	conflicts *conflictMessageContainer,
	areMutuallyExclusive bool,
	fragmentSpreadA *ast.FragmentSpread,
	fragmentSpreadB *ast.FragmentSpread,
) {
	var check func(fragmentSpreadA *ast.FragmentSpread, fragmentSpreadB *ast.FragmentSpread)
	check = func(fragmentSpreadA *ast.FragmentSpread, fragmentSpreadB *ast.FragmentSpread) {
		if !m.spend(1) {
			return
		}
		if fragmentSpreadA.Name == fragmentSpreadB.Name {
			return
		}

		if m.comparedFragmentPairs.Has(fragmentSpreadA, fragmentSpreadB, areMutuallyExclusive) {
			return
		}
		m.comparedFragmentPairs.Add(fragmentSpreadA, fragmentSpreadB, areMutuallyExclusive)

		if fragmentSpreadA.Definition == nil {
			return
		}
		if fragmentSpreadB.Definition == nil {
			return
		}

		fieldsMapA, fragmentSpreadsA := m.getFieldsAndFragmentNames(
			fragmentSpreadA.Definition.SelectionSet,
		)
		fieldsMapB, fragmentSpreadsB := m.getFieldsAndFragmentNames(
			fragmentSpreadB.Definition.SelectionSet,
		)

		// (F) First, collect all conflicts between these two collections of fields
		// (not including any nested fragments).
		m.collectConflictsBetween(conflicts, areMutuallyExclusive, fieldsMapA, fieldsMapB)

		// (G) Then collect conflicts between the first fragment and any nested
		// fragments spread in the second fragment.
		for _, fragmentSpread := range fragmentSpreadsB {
			check(fragmentSpreadA, fragmentSpread)
		}
		// (G) Then collect conflicts between the second fragment and any nested
		// fragments spread in the first fragment.
		for _, fragmentSpread := range fragmentSpreadsA {
			check(fragmentSpread, fragmentSpreadB)
		}
	}

	check(fragmentSpreadA, fragmentSpreadB)
}

func (m *overlappingFieldsCanBeMergedManager) findConflictsBetweenSubSelectionSets(
	areMutuallyExclusive bool,
	selectionSetA ast.SelectionSet,
	selectionSetB ast.SelectionSet,
) *conflictMessageContainer {
	var conflicts conflictMessageContainer

	fieldsMapA, fragmentSpreadsA := m.getFieldsAndFragmentNames(selectionSetA)
	fieldsMapB, fragmentSpreadsB := m.getFieldsAndFragmentNames(selectionSetB)

	// (H) First, collect all conflicts between these two collections of field.
	m.collectConflictsBetween(&conflicts, areMutuallyExclusive, fieldsMapA, fieldsMapB)

	// (I) Then collect conflicts between the first collection of fields and
	// those referenced by each fragment name associated with the second.
	for _, fragmentSpread := range fragmentSpreadsB {
		m.collectConflictsBetweenFieldsAndFragment(
			&conflicts,
			areMutuallyExclusive,
			fieldsMapA,
			fragmentSpread,
		)
	}

	// (I) Then collect conflicts between the second collection of fields and
	// those referenced by each fragment name associated with the first.
	for _, fragmentSpread := range fragmentSpreadsA {
		m.collectConflictsBetweenFieldsAndFragment(
			&conflicts,
			areMutuallyExclusive,
			fieldsMapB,
			fragmentSpread,
		)
	}

	// (J) Also collect conflicts between any fragment names by the first and
	// fragment names by the second. This compares each item in the first set of
	// names to each item in the second set of names.
	for _, fragmentSpreadA := range fragmentSpreadsA {
		if m.stopped() {
			break
		}
		for _, fragmentSpreadB := range fragmentSpreadsB {
			if m.stopped() {
				break
			}
			m.collectConflictsBetweenFragments(
				&conflicts,
				areMutuallyExclusive,
				fragmentSpreadA,
				fragmentSpreadB,
			)
		}
	}

	if len(conflicts.Conflicts) == 0 {
		return nil
	}

	return &conflicts
}

func (m *overlappingFieldsCanBeMergedManager) collectConflictsWithin(
	conflicts *conflictMessageContainer,
	fieldsMap *sequentialFieldsMap,
) {
	for _, responseName := range fieldsMap.seq {
		fields := fieldsMap.data[responseName]
		for idx, fieldA := range fields {
			for _, fieldB := range fields[idx+1:] {
				if !m.spend(1) {
					return
				}
				conflict := m.findConflict(false, fieldA, fieldB)
				if conflict != nil {
					conflicts.Conflicts = append(conflicts.Conflicts, conflict)
				}
			}
		}
	}
}

func (m *overlappingFieldsCanBeMergedManager) collectConflictsBetween(
	conflicts *conflictMessageContainer,
	parentFieldsAreMutuallyExclusive bool,
	fieldsMapA *sequentialFieldsMap,
	fieldsMapB *sequentialFieldsMap,
) {
	if !m.spend(len(fieldsMapA.seq)) {
		return
	}
	for _, responseName := range fieldsMapA.seq {
		fieldsA := fieldsMapA.data[responseName]
		fieldsB, ok := fieldsMapB.Get(responseName)
		if !ok {
			continue
		}
		for _, fieldA := range fieldsA {
			for _, fieldB := range fieldsB {
				if !m.spend(1) {
					return
				}
				conflict := m.findConflict(parentFieldsAreMutuallyExclusive, fieldA, fieldB)
				if conflict != nil {
					conflicts.Conflicts = append(conflicts.Conflicts, conflict)
				}
			}
		}
	}
}

func (m *overlappingFieldsCanBeMergedManager) findConflict(
	parentFieldsAreMutuallyExclusive bool,
	fieldA *ast.Field,
	fieldB *ast.Field,
) *ConflictMessage {
	if fieldA.ObjectDefinition == nil || fieldB.ObjectDefinition == nil {
		return nil
	}

	areMutuallyExclusive := parentFieldsAreMutuallyExclusive
	if !areMutuallyExclusive {
		tmp := fieldA.ObjectDefinition.Name != fieldB.ObjectDefinition.Name
		tmp = tmp && fieldA.ObjectDefinition.Kind == ast.Object
		tmp = tmp && fieldB.ObjectDefinition.Kind == ast.Object
		tmp = tmp && fieldA.Definition != nil && fieldB.Definition != nil
		areMutuallyExclusive = tmp
	}

	fieldNameA := fieldA.Name
	if fieldA.Alias != "" {
		fieldNameA = fieldA.Alias
	}

	if !areMutuallyExclusive {
		// Two aliases must refer to the same field.
		if fieldA.Name != fieldB.Name {
			return m.countConflict(&ConflictMessage{
				ResponseName: fieldNameA,
				Message: fmt.Sprintf(
					`"%s" and "%s" are different fields`,
					fieldA.Name,
					fieldB.Name,
				),
				Position: fieldB.Position,
			})
		}

		// Two field calls must have the same arguments.
		if !sameArguments(fieldA.Arguments, fieldB.Arguments) {
			return m.countConflict(&ConflictMessage{
				ResponseName: fieldNameA,
				Message:      "they have differing arguments",
				Position:     fieldB.Position,
			})
		}
	}

	if fieldA.Definition != nil && fieldB.Definition != nil &&
		doTypesConflict(m.walker.Schema, fieldA.Definition.Type, fieldB.Definition.Type) {
		return m.countConflict(&ConflictMessage{
			ResponseName: fieldNameA,
			Message: fmt.Sprintf(
				`they return conflicting types "%s" and "%s"`,
				fieldA.Definition.Type.String(),
				fieldB.Definition.Type.String(),
			),
			Position: fieldB.Position,
		})
	}

	// Collect and compare sub-fields. Use the same "visited fragment names" list
	// for both collections so fields in a fragment reference are never
	// compared to themselves.
	conflicts := m.findConflictsBetweenSubSelectionSets(
		areMutuallyExclusive,
		fieldA.SelectionSet,
		fieldB.SelectionSet,
	)
	if conflicts == nil {
		return nil
	}
	return &ConflictMessage{
		ResponseName: fieldNameA,
		SubMessage:   conflicts.Conflicts,
		Position:     fieldB.Position,
	}
}

func sameArguments(args1, args2 []*ast.Argument) bool {
	if len(args1) != len(args2) {
		return false
	}
	for _, arg1 := range args1 {
		var matched bool
		for _, arg2 := range args2 {
			if arg1.Name == arg2.Name && sameValue(arg1.Value, arg2.Value) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// sameValue reports whether two argument values are identical. Input object fields
// are compared in name order because their order is not significant, list elements
// in the order written because theirs is. Both values must be non-nil.
func sameValue(value1, value2 *ast.Value) bool {
	if value1.Kind != value2.Kind {
		return false
	}
	if value1.Raw != value2.Raw {
		return false
	}
	// Objects and lists keep their contents in Children and leave Raw empty, so the
	// comparison above cannot tell two of them apart: without the walk below, every
	// object value looks equal to every other one and fields with differing composite
	// arguments are wrongly allowed to merge.
	if len(value1.Children) != len(value2.Children) {
		return false
	}

	children1, children2 := value1.Children, value2.Children
	if value1.Kind == ast.ObjectValue {
		children1, children2 = childrenSortedByName(children1), childrenSortedByName(children2)
	}
	for i, child1 := range children1 {
		child2 := children2[i]
		if child1.Name != child2.Name || !sameValue(child1.Value, child2.Value) {
			return false
		}
	}
	return true
}

// childrenSortedByName returns the children in name order. It sorts a copy because
// the argument is live AST shared with everything else looking at the query. List
// elements are unnamed, so only object values have anything to sort.
func childrenSortedByName(children ast.ChildValueList) ast.ChildValueList {
	sorted := slices.Clone(children)
	slices.SortStableFunc(sorted, func(child1, child2 *ast.ChildValue) int {
		return strings.Compare(child1.Name, child2.Name)
	})
	return sorted
}

// doTypesConflict reports whether two types could not both apply to a value at once.
// Two composite types are ignored, as their individual field types are compared later
// recursively. However, list and non-null wrappers must match.
func doTypesConflict(schema *ast.Schema, type1, type2 *ast.Type) bool {
	// A list's own non-null flag sits next to its Elem rather than wrapping it,
	// so both have to match before recursing into the item types.
	if type1.NonNull != type2.NonNull || (type1.Elem == nil) != (type2.Elem == nil) {
		return true
	}
	if type1.Elem != nil {
		return doTypesConflict(schema, type1.Elem, type2.Elem)
	}

	t1 := schema.Types[type1.NamedType]
	t2 := schema.Types[type2.NamedType]
	// A leaf has no subfields to compare later, so a mismatch involving one
	// has to be caught here, even when the other type is composite.
	if t1.IsLeafType() || t2.IsLeafType() {
		return t1.Name != t2.Name
	}

	return false
}

// getFieldsAndFragmentNames collects a selection set's fields and fragment spreads,
// returning the same values for every later lookup of that same selection set. Those
// values are shared, so callers must only read them. The rule's memos are keyed on
// what it returns, so collecting a selection set afresh each time would defeat them:
// a query that spreads a cyclic fragment in nested selection sets then recurses until
// the stack is gone.
func (m *overlappingFieldsCanBeMergedManager) getFieldsAndFragmentNames(
	selectionSet ast.SelectionSet,
) (*sequentialFieldsMap, []*ast.FragmentSpread) {
	key := selectionSetKey{n: len(selectionSet)}
	if key.n > 0 {
		key.first = &selectionSet[0]
	}
	if cached, ok := m.cachedFieldsAndFragmentNames[key]; ok {
		return cached.fieldsMap, cached.fragmentSpreads
	}

	fieldsMap, fragmentSpreads := collectFieldsAndFragmentNames(selectionSet)
	m.cachedFieldsAndFragmentNames[key] = &fieldsAndFragmentNames{
		fieldsMap:       fieldsMap,
		fragmentSpreads: fragmentSpreads,
	}
	return fieldsMap, fragmentSpreads
}

func collectFieldsAndFragmentNames(
	selectionSet ast.SelectionSet,
) (*sequentialFieldsMap, []*ast.FragmentSpread) {
	fieldsMap := sequentialFieldsMap{
		data: make(map[string][]*ast.Field),
	}
	var fragmentSpreads []*ast.FragmentSpread

	var walk func(selectionSet ast.SelectionSet)
	walk = func(selectionSet ast.SelectionSet) {
		for _, selection := range selectionSet {
			switch selection := selection.(type) {
			case *ast.Field:
				responseName := selection.Name
				if selection.Alias != "" {
					responseName = selection.Alias
				}
				fieldsMap.Push(responseName, selection)

			case *ast.InlineFragment:
				walk(selection.SelectionSet)

			case *ast.FragmentSpread:
				fragmentSpreads = append(fragmentSpreads, selection)
			}
		}
	}
	walk(selectionSet)

	return &fieldsMap, fragmentSpreads
}
