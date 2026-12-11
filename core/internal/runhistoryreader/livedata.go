package runhistoryreader

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"

	"github.com/Khan/genqlient/graphql"
	"github.com/wandb/simplejsonext"

	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/runhistoryreader/parquet"
)

// LiveDataReader reads unexported run history directly from the W&B backend.
type LiveDataReader struct {
	graphqlClient graphql.Client
	entity        string
	project       string
	runId         string
	keys          []string
}

// NewLiveDataReader returns a reader for unexported run history.
func NewLiveDataReader(
	entity string,
	project string,
	runId string,
	graphqlClient graphql.Client,
	keys []string,
) *LiveDataReader {
	return &LiveDataReader{
		graphqlClient: graphqlClient,
		entity:        entity,
		project:       project,
		runId:         runId,
		keys:          slices.Clone(keys),
	}
}

// GetHistorySteps gets live history rows in the given step range.
func (r *LiveDataReader) GetHistorySteps(
	ctx context.Context,
	minStep int64,
	maxStep int64,
) ([]parquet.KeyValueList, error) {
	if len(r.keys) == 0 {
		return r.getLiveDataForAllKeys(ctx, minStep, maxStep)
	}
	return r.getLiveDataForSpecificKeys(ctx, minStep, maxStep)
}

// Release implements the history reader interface.
func (r *LiveDataReader) Release() {}

// GetLiveData gets live data from the W&B backend for a run
// which hasn't been written to parquet files yet.
func (h *HistoryReader) getLiveData(
	ctx context.Context,
	minStep int64,
	maxStep int64,
) ([]parquet.KeyValueList, error) {
	// A page must be served from the live endpoints when it extends past the
	// boundary where exported parquet data ends. The fallback case covers runs
	// whose history exists but the backend reported neither a live-step boundary
	// nor any exported parquet files: the data is then only reachable live, so
	// query it instead of silently returning no rows.
	hasLiveRangeBoundary := h.minLiveStep != math.MaxInt64
	hasExportedData := len(h.parquetReaders) > 0
	requireLiveDataQuery := maxStep > h.minLiveStep ||
		(!hasLiveRangeBoundary && !hasExportedData)
	if !requireLiveDataQuery {
		return []parquet.KeyValueList{}, nil
	}

	if hasExportedData {
		// Exported steps can still be present in live storage until cleanup.
		minStep = max(minStep, h.minLiveStep)
	}

	return h.liveDataReader.GetHistorySteps(ctx, minStep, maxStep)
}

func (r *LiveDataReader) getLiveDataForAllKeys(
	ctx context.Context,
	minStep int64,
	maxStep int64,
) ([]parquet.KeyValueList, error) {
	pageSize := maxStep - minStep
	response, err := gql.HistoryPage(
		ctx,
		r.graphqlClient,
		r.entity,
		r.project,
		r.runId,
		minStep,
		maxStep,
		int(pageSize),
	)
	if err != nil {
		return nil, err
	}

	if response.GetProject() == nil || response.GetProject().GetRun() == nil {
		return nil, fmt.Errorf("no history found for run %s", r.runId)
	}

	history := response.GetProject().GetRun().GetHistory()
	results := make([]parquet.KeyValueList, 0, len(history))
	for _, historyRow := range history {
		historyRowObject, err := simplejsonext.UnmarshalObjectString(historyRow)
		if err != nil {
			return nil, err
		}
		results = append(results, convertHistoryRowToKeyValueList(historyRowObject))
	}

	return results, nil
}

func (r *LiveDataReader) getLiveDataForSpecificKeys(
	ctx context.Context,
	minStep int64,
	maxStep int64,
) ([]parquet.KeyValueList, error) {
	keys := append(slices.Clone(r.keys), parquet.StepKey)

	spec := map[string]any{
		"keys":    keys,
		"minStep": minStep,
		"samples": maxStep - minStep,

		// SampledHistory marks the max step as inclusive,
		// This affects the sample window size, causing 1 data point to be dropped.
		// To keep this inline with the HistoryPage query,
		// we subtract 1 from the max step to make it exclusive.
		"maxStep": maxStep - 1,
	}
	specJSON, err := simplejsonext.MarshalToString(spec)
	if err != nil {
		slog.Error("failed to marshal spec", "error", err)
		return nil, err
	}

	response, err := gql.SampledHistoryPage(
		ctx,
		r.graphqlClient,
		r.entity,
		r.project,
		r.runId,
		specJSON,
	)
	if err != nil {
		slog.Error("failed to get sampled history page", "error", err)
		return nil, err
	}

	if response.GetProject() == nil || response.GetProject().GetRun() == nil {
		return nil, fmt.Errorf("no history found for run %s", r.runId)
	}

	results := make(
		[]parquet.KeyValueList,
		0,
		len(response.GetProject().GetRun().GetSampledHistory()),
	)
	for _, sampledHistory := range response.GetProject().GetRun().GetSampledHistory() {
		sampledHistoryList, ok := sampledHistory.([]any)
		if !ok {
			return nil, fmt.Errorf(
				"failed to parse history: unexpected type %T",
				sampledHistory,
			)
		}

		for _, sampledHistoryItem := range sampledHistoryList {
			sampledHistoryItemMap, ok := sampledHistoryItem.(map[string]any)
			if !ok {
				return nil, fmt.Errorf(
					"failed to parse history item: unexpected type %T",
					sampledHistoryItem,
				)
			}
			results = append(
				results,
				convertHistoryRowToKeyValueList(sampledHistoryItemMap),
			)
		}
	}

	return results, nil
}

func convertHistoryRowToKeyValueList(
	historyRowObject map[string]any,
) parquet.KeyValueList {
	kvList := make(parquet.KeyValueList, 0, len(historyRowObject))
	for key, value := range historyRowObject {
		val := value

		// In some cases the backend returns the step as a float64,
		// so we need to convert it to an int64.
		if key == parquet.StepKey {
			if valAsFloat, ok := val.(float64); ok {
				val = int64(valAsFloat)
			}
		}
		kvList = append(kvList, parquet.KeyValuePair{Key: key, Value: val})
	}
	return kvList
}
