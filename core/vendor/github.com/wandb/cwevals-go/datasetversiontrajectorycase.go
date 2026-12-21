// File generated from our OpenAPI spec by Stainless.

package cwevals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/wandb/cwevals-go/internal/apijson"
	"github.com/wandb/cwevals-go/internal/apiquery"
	"github.com/wandb/cwevals-go/internal/param"
	"github.com/wandb/cwevals-go/internal/requestconfig"
	"github.com/wandb/cwevals-go/option"
)

// DatasetVersionTrajectoryCaseService contains methods and other services that
// help with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewDatasetVersionTrajectoryCaseService] method instead.
type DatasetVersionTrajectoryCaseService struct {
	Options []option.RequestOption
}

// NewDatasetVersionTrajectoryCaseService generates a new service that applies the
// given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewDatasetVersionTrajectoryCaseService(opts ...option.RequestOption) (r *DatasetVersionTrajectoryCaseService) {
	r = &DatasetVersionTrajectoryCaseService{}
	r.Options = opts
	return
}

// Returns the trajectory's cases as list-trajectory-cases does, read at the
// dataset version's cutoff, so cases and child trajectories published after the
// version was cut are not listed. Cases removed from the dataset by the cutoff are
// left out, so a page can hold fewer cases than `limit`, or none, while
// `next_cursor` continues. A trajectory the version does not hold returns 404.
//
//   - A published version uses its recorded publication cutoff.
//   - A pending version uses the scope's latest published commit on each request.
//     Later pages can include newly published cases.
//
// Pass the returned `next_cursor` as `cursor` to read the next page. The last page
// has no `next_cursor`.
func (r *DatasetVersionTrajectoryCaseService) List(
	ctx context.Context,
	datasetVersionID string,
	trajectoryID string,
	params DatasetVersionTrajectoryCaseListParams,
	opts ...option.RequestOption,
) (res *DatasetVersionTrajectoryCaseListResponse, err error) {
	opts = slices.Concat(r.Options, opts)
	precfg, err := requestconfig.PreRequestOptions(opts...)
	if err != nil {
		return nil, err
	}
	requestconfig.UseDefaultParam(&params.Namespace, precfg.Namespace)
	requestconfig.UseDefaultParam(&params.ScopeID, precfg.ScopeID)
	if params.Namespace.Value == "" {
		err = errors.New("missing required namespace parameter")
		return nil, err
	}
	if params.ScopeID.Value == "" {
		err = errors.New("missing required scope_id parameter")
		return nil, err
	}
	if datasetVersionID == "" {
		err = errors.New("missing required dataset_version_id parameter")
		return nil, err
	}
	if trajectoryID == "" {
		err = errors.New("missing required trajectory_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/dataset-versions/%s/trajectories/%s/cases",
		params.Namespace,
		params.ScopeID,
		datasetVersionID,
		trajectoryID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

type DatasetVersionTrajectoryCaseListResponse struct {
	Cases      []DatasetVersionTrajectoryCaseListResponseCase `json:"cases"       api:"required"`
	NextCursor string                                         `json:"next_cursor"`
	JSON       datasetVersionTrajectoryCaseListResponseJSON   `json:"-"`
}

// datasetVersionTrajectoryCaseListResponseJSON contains the JSON metadata for the
// struct [DatasetVersionTrajectoryCaseListResponse]
type datasetVersionTrajectoryCaseListResponseJSON struct {
	Cases       apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryCaseListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryCaseListResponseJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryCaseListResponseCase struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CaseID     string                 `json:"case_id"    api:"required" format:"uuid"`
	// Trajectories nested under this trajectory whose root is this case, in the order
	// they were created. Empty when there are none.
	ChildTrajectoryIDs []string    `json:"child_trajectory_ids" api:"required"          format:"uuid"`
	CommitID           int64       `json:"commit_id"            api:"required"`
	ExampleKey         string      `json:"example_key"          api:"required,nullable"`
	Input              interface{} `json:"input"                api:"required"`
	Output             interface{} `json:"output"               api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                         `json:"tags"    api:"required"`
	Variant string                                           `json:"variant" api:"required,nullable"`
	JSON    datasetVersionTrajectoryCaseListResponseCaseJSON `json:"-"`
}

// datasetVersionTrajectoryCaseListResponseCaseJSON contains the JSON metadata for
// the struct [DatasetVersionTrajectoryCaseListResponseCase]
type datasetVersionTrajectoryCaseListResponseCaseJSON struct {
	Attributes         apijson.Field
	CaseID             apijson.Field
	ChildTrajectoryIDs apijson.Field
	CommitID           apijson.Field
	ExampleKey         apijson.Field
	Input              apijson.Field
	Output             apijson.Field
	Tags               apijson.Field
	Variant            apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryCaseListResponseCase) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryCaseListResponseCaseJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryCaseListParams struct {
	// Namespace that assigned the scope reference.
	//
	// Defaults to "wandb" if not set.
	Namespace param.Field[string] `path:"namespace" api:"required"`
	// Project reference assigned by the namespace. For wandb, use the internal W&B
	// project ID, not the project name or entity/project path.
	//
	// Percent-encode reserved characters so the reference occupies one URL path
	// segment. Only printable ASCII is accepted. References are compared exactly,
	// without parsing.
	//
	// Use [option.WithScopeID] on the client to set a global default for this field.
	ScopeID param.Field[string] `path:"scope_id" api:"required"`
	// The previous response's next_cursor value. Omit for the first page.
	Cursor param.Field[string] `query:"cursor"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `query:"limit"`
}

// URLQuery serializes [DatasetVersionTrajectoryCaseListParams]'s query parameters
// as `url.Values`.
func (r DatasetVersionTrajectoryCaseListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}
