package runsummary

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wandb/simplejsonext"

	"github.com/wandb/wandb/core/internal/pathtree"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// metricValue is the summary value of a metric.
type metricValue struct {
	// Value is a value that can be marshaled with simplejsonext.
	Value any

	// FromHistory is whether Value is simply the metric's latest history value.
	//
	// This is false when a metric is set explicitly or when it uses a
	// special format configured by `define_metric()`.
	FromHistory bool
}

// ToExtendedJSON encodes the value as JSON, supporting Infinity and NaN.
func (v metricValue) ToExtendedJSON() (string, error) {
	encoded, err := simplejsonext.MarshalToString(v.Value)

	if err != nil {
		return "", err
	}

	return encoded, nil
}

// toSummaryItems converts a tree of metricValues to a slice of SummaryItems.
//
// If any values cannot be marshaled, they are skipped and an error is returned.
// The returned slice contains any successfully marshaled values.
func toSummaryItems(
	summaries pathtree.Iter[metricValue],
) ([]*spb.SummaryItem, error) {
	var items []*spb.SummaryItem
	var errs []error
	errCount := 0

	for path, value := range pathtree.Leaves(summaries) {
		valueJSON, err := value.ToExtendedJSON()

		if err != nil {
			errCount++

			if len(errs) < 10 {
				debugKey := strings.Join(path.Labels(), ".")
				errs = append(errs, fmt.Errorf("%s: %v", debugKey, err))
			}

			continue
		}

		item := &spb.SummaryItem{
			ValueJson:         valueJSON,
			LatestFromHistory: value.FromHistory,
		}

		// This is needed because some legacy code in the client skips
		// nested keys. The summary printed in the footer appears to do this.
		if path.Len() > 1 {
			item.NestedKey = path.Labels()
		} else {
			item.Key = path.End()
		}

		items = append(items, item)
	}

	if errCount > 0 {
		return items, fmt.Errorf(
			"failed to serialize %d keys:\n%v",
			errCount,
			errors.Join(errs...),
		)
	}

	return items, nil
}
