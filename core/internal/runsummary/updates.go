package runsummary

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wandb/simplejsonext"

	"github.com/wandb/wandb/core/internal/pathtree"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// Updates is a collection of updates to a run's summary.
//
// A nil value acts like no updates but cannot be mutated with Merge/Set/Remove.
type Updates struct {
	// update contains values to add to or change in the summary.
	update *pathtree.PathTree[metricValue]

	// remove contains paths to remove from the summary.
	//
	// None of the paths appear in 'update'.
	remove *pathtree.PathTree[struct{}]
}

type metricValue struct {
	// Value is a value that can be marshaled with simplejsonext.
	Value any

	// FromHistory is whether Value is simply the metric's latest history value.
	//
	// This is false when a metric is set explicitly or when it uses a
	// special format configured by `define_metric()`.
	FromHistory bool
}

// IsEmpty returns whether the Updates instance contains any changes.
//
// Returns true given nil.
func (u *Updates) IsEmpty() bool {
	return u == nil || (u.update.IsEmpty() && u.remove.IsEmpty())
}

// NoUpdates returns a mutable Updates instance that makes no changes.
func NoUpdates() *Updates {
	return &Updates{
		update: pathtree.New[metricValue](),
		remove: pathtree.New[struct{}](),
	}
}

// FromProto makes Updates from a SummaryRecord.
//
// Always returns a mutable, non-nil `Updates` instance, even on error.
// A partial success is possible if some values' JSON strings cannot be
// unmarshaled.
func FromProto(record *spb.SummaryRecord) (*Updates, error) {
	var errs []error
	u := NoUpdates()

	for _, item := range record.GetUpdate() {
		path := keyPath(item)

		value, err := simplejsonext.UnmarshalString(item.GetValueJson())
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", toDottedPath(path), err))
			continue
		}

		if item.GetLatestFromHistory() {
			u.SetFromHistory(path, value)
		} else {
			u.Set(path, value)
		}
	}

	for _, item := range record.GetRemove() {
		u.Remove(keyPath(item))
	}

	return u, errors.Join(errs...)
}

// ToProto creates a SummaryRecord equivalent to this Updates instance.
//
// A partial success if possible if some values cannot be marshaled to JSON.
func (u *Updates) ToProto() (*spb.SummaryRecord, error) {
	var errs []error
	record := &spb.SummaryRecord{}

	for path, value := range pathtree.Leaves(u.update.Iter()) {
		valueJSON, err := simplejsonext.MarshalToString(value.Value)

		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", toDottedPath(path), err))
			continue
		}

		record.Update = append(record.Update,
			&spb.SummaryItem{
				NestedKey:         path.Labels(),
				ValueJson:         valueJSON,
				LatestFromHistory: value.FromHistory,
			})
	}

	for path := range pathtree.Leaves(u.remove.Iter()) {
		record.Remove = append(record.Remove,
			&spb.SummaryItem{
				NestedKey: path.Labels(),
			})
	}

	return record, errors.Join(errs...)
}

// Ignore makes this instance neither remove nor update a path.
//
// Returns self for a fluent API.
func (u *Updates) Ignore(path pathtree.TreePath) *Updates {
	if u == nil {
		return nil
	}

	u.update.Remove(path)
	u.remove.Remove(path)
	return u
}

// Set makes this instance update the given summary path to the given value.
//
// Returns self for a fluent API.
func (u *Updates) Set(path pathtree.TreePath, value any) *Updates {
	u.remove.Remove(path)
	u.update.Set(path, metricValue{Value: value, FromHistory: false})
	return u
}

// SetFromHistory is like Set for a value that is the path's latest history
// value.
//
// Returns self for a fluent API.
func (u *Updates) SetFromHistory(path pathtree.TreePath, value any) *Updates {
	u.remove.Remove(path)
	u.update.Set(path, metricValue{Value: value, FromHistory: true})
	return u
}

// Remove makes this instance remove the given path from a run summary.
//
// Returns self for a fluent API.
func (u *Updates) Remove(path pathtree.TreePath) *Updates {
	u.remove.Set(path, struct{}{})
	u.update.Remove(path)
	return u
}

// Merge merges the given Updates into this Updates instance,
// so that `u1.Apply(rs); u2.Apply(rs)` has the same effect on `rs` as
// `u1.Merge(u2); u1.Apply(rs)`.
func (u *Updates) Merge(newUpdates *Updates) {
	if newUpdates == nil {
		return
	}

	for path, value := range pathtree.Leaves(newUpdates.update.Iter()) {
		u.update.Set(path, value)
		u.remove.Remove(path)
	}

	for path := range pathtree.Leaves(newUpdates.remove.Iter()) {
		u.remove.Set(path, struct{}{})
		u.update.Remove(path)
	}
}

// Apply modifies the summary with these updates.
func (u *Updates) Apply(rs *RunSummary) {
	u.apply(rs, false)
}

// ApplyWithoutHistory modifies a summary that leaves out latest history
// values.
//
// It is like Apply, except that a path updated to its latest history value
// is removed from the summary.
func (u *Updates) ApplyWithoutHistory(rs *RunSummary) {
	u.apply(rs, true)
}

func (u *Updates) apply(rs *RunSummary, withoutHistory bool) {
	if u == nil {
		return
	}

	for path, value := range pathtree.Leaves(u.update.Iter()) {
		if withoutHistory && value.FromHistory {
			rs.Remove(path)
		} else {
			rs.Set(path, value.Value)
		}
	}

	for path := range pathtree.Leaves(u.remove.Iter()) {
		rs.Remove(path)
	}
}

// toDottedPath escapes dots in the path components and concatenates them
// using dots.
func toDottedPath(path pathtree.TreePath) string {
	var escapedLabels []string

	for _, label := range path.Labels() {
		escapedLabels = append(escapedLabels,
			strings.ReplaceAll(label, ".", "\\."))
	}

	return strings.Join(escapedLabels, ".")
}

// keyPath returns the key on the summary item as a path.
func keyPath(item *spb.SummaryItem) pathtree.TreePath {
	if len(item.GetNestedKey()) > 0 {
		return pathtree.PathOf(
			item.GetNestedKey()[0],
			item.GetNestedKey()[1:]...,
		)
	}
	return pathtree.PathOf(item.GetKey())
}
