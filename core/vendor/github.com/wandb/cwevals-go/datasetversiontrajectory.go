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

// DatasetVersionTrajectoryService contains methods and other services that help
// with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewDatasetVersionTrajectoryService] method instead.
type DatasetVersionTrajectoryService struct {
	Options []option.RequestOption
	Cases   *DatasetVersionTrajectoryCaseService
}

// NewDatasetVersionTrajectoryService generates a new service that applies the
// given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewDatasetVersionTrajectoryService(opts ...option.RequestOption) (r *DatasetVersionTrajectoryService) {
	r = &DatasetVersionTrajectoryService{}
	r.Options = opts
	r.Cases = NewDatasetVersionTrajectoryCaseService(opts...)
	return
}

// Returns the version's trajectories, top-level and nested, in the order they were
// created unless `order_by` is set.
//
//   - A published version uses its recorded publication cutoff. Trajectories added
//     later are not included.
//   - A pending version uses the scope's latest published commit on each request.
//     Later pages can include newly published trajectories. With `order_by`, a newly
//     published trajectory that sorts before the cursor is not returned.
//
// `filter` and `order_by` accept `name`, `depth`, `parent_trajectory_id`, and
// `trajectory_variant`. `parent_trajectory_id` is null for a top-level trajectory.
// `trajectory_variant` is the trajectory's own variant, not its root case's, and
// is null for a trajectory created without one. A null sorts last in either
// direction. Trajectories with equal sort values stay in creation order.
//
// Pass the returned `next_cursor` as `cursor` to read the next page, with the same
// `filter` and `order_by`. The last page has no `next_cursor`.
//
// The encoded request target (path and query string) must be at most 8000 bytes.
// Larger requests return 414 URI Too Long with error code `request_uri_too_long`.
// Retry the same parameters through the corresponding POST `/trajectories/search`
// operation.
func (r *DatasetVersionTrajectoryService) List(
	ctx context.Context,
	datasetVersionID string,
	params DatasetVersionTrajectoryListParams,
	opts ...option.RequestOption,
) (res *DatasetVersionTrajectoryListResponse, err error) {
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
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/dataset-versions/%s/trajectories",
		params.Namespace,
		params.ScopeID,
		datasetVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Returns one trajectory when the dataset version holds it, and 404 otherwise.
//
//   - A published version uses its recorded publication cutoff. A trajectory created
//     later returns 404.
//   - A pending version uses the scope's latest published commit.
func (r *DatasetVersionTrajectoryService) Get(
	ctx context.Context,
	datasetVersionID string,
	trajectoryID string,
	query DatasetVersionTrajectoryGetParams,
	opts ...option.RequestOption,
) (res *DatasetVersionTrajectoryGetResponse, err error) {
	opts = slices.Concat(r.Options, opts)
	precfg, err := requestconfig.PreRequestOptions(opts...)
	if err != nil {
		return nil, err
	}
	requestconfig.UseDefaultParam(&query.Namespace, precfg.Namespace)
	requestconfig.UseDefaultParam(&query.ScopeID, precfg.ScopeID)
	if query.Namespace.Value == "" {
		err = errors.New("missing required namespace parameter")
		return nil, err
	}
	if query.ScopeID.Value == "" {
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
		"v1/namespaces/%s/scopes/%s/dataset-versions/%s/trajectories/%s",
		query.Namespace,
		query.ScopeID,
		datasetVersionID,
		trajectoryID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, nil, &res, opts...)
	return res, err
}

// Returns the same trajectories as list-dataset-version-trajectories, with the
// filter, sort order, and pagination parameters supplied in a JSON body. Use this
// operation when the parameters are too large for a URL.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *DatasetVersionTrajectoryService) Search(
	ctx context.Context,
	datasetVersionID string,
	params DatasetVersionTrajectorySearchParams,
	opts ...option.RequestOption,
) (res *DatasetVersionTrajectorySearchResponse, err error) {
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
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/dataset-versions/%s/trajectories/search",
		params.Namespace,
		params.ScopeID,
		datasetVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

type DatasetVersionTrajectoryListResponse struct {
	Trajectories []DatasetVersionTrajectoryListResponseTrajectory `json:"trajectories" api:"required"`
	NextCursor   string                                           `json:"next_cursor"`
	JSON         datasetVersionTrajectoryListResponseJSON         `json:"-"`
}

// datasetVersionTrajectoryListResponseJSON contains the JSON metadata for the
// struct [DatasetVersionTrajectoryListResponse]
type datasetVersionTrajectoryListResponseJSON struct {
	Trajectories apijson.Field
	NextCursor   apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryListResponseJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryListResponseTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext DatasetVersionTrajectoryListResponseTrajectoriesRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                         `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                         `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                         `json:"variant"         api:"required,nullable"`
	JSON           datasetVersionTrajectoryListResponseTrajectoryJSON             `json:"-"`
}

// datasetVersionTrajectoryListResponseTrajectoryJSON contains the JSON metadata
// for the struct [DatasetVersionTrajectoryListResponseTrajectory]
type datasetVersionTrajectoryListResponseTrajectoryJSON struct {
	Attributes         apijson.Field
	CommitID           apijson.Field
	DatasetID          apijson.Field
	Depth              apijson.Field
	Name               apijson.Field
	ParentTrajectoryID apijson.Field
	RolloutContext     apijson.Field
	RootCaseID         apijson.Field
	TrajectoryID       apijson.Field
	Variant            apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryListResponseTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryListResponseTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type DatasetVersionTrajectoryListResponseTrajectoriesRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                             `json:"client_record_key" api:"required"`
	Role            DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRef `json:"trace_ref"`
	JSON     datasetVersionTrajectoryListResponseTrajectoriesRolloutContextJSON     `json:"-"`
}

// datasetVersionTrajectoryListResponseTrajectoriesRolloutContextJSON contains the
// JSON metadata for the struct
// [DatasetVersionTrajectoryListResponseTrajectoriesRolloutContext]
type datasetVersionTrajectoryListResponseTrajectoriesRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryListResponseTrajectoriesRolloutContext) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryListResponseTrajectoriesRolloutContextJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole string

const (
	DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleEvaluatedRollout DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole = "evaluated_rollout"
	DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleChildAgent       DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole = "child_agent"
	DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleJudge            DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole = "judge"
)

func (r DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRole) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleEvaluatedRollout,
		DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleChildAgent,
		DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRef struct {
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string `json:"entity" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string `json:"project" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	RunID string `json:"run_id" api:"required"`
	// Original nonnegative training step. Zero is a valid step. Absent when not
	// supplied.
	TrainingStep int64                                                                          `json:"training_step" api:"nullable"`
	JSON         datasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRefJSON `json:"-"`
}

// datasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRef]
type datasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryListResponseTrajectoriesRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                     `json:"entity" api:"required"`
	Kind   DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                     `json:"project" api:"required"`
	JSON    datasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefJSON `json:"-"`
}

// datasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRef]
type datasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKind string

const (
	DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKindWeaveCall DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKind = "weave_call"
)

func (r DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectoryListResponseTrajectoriesRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type DatasetVersionTrajectoryGetResponse struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Namespace that assigned the scope reference.
	Namespace DatasetVersionTrajectoryGetResponseNamespace `json:"namespace" api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext DatasetVersionTrajectoryGetResponseRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                            `json:"root_case_id"    api:"required"          format:"uuid"`
	ScopeRef       string                                            `json:"scope_ref"       api:"required"`
	TrajectoryID   string                                            `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                            `json:"variant"         api:"required,nullable"`
	JSON           datasetVersionTrajectoryGetResponseJSON           `json:"-"`
}

// datasetVersionTrajectoryGetResponseJSON contains the JSON metadata for the
// struct [DatasetVersionTrajectoryGetResponse]
type datasetVersionTrajectoryGetResponseJSON struct {
	Attributes         apijson.Field
	CommitID           apijson.Field
	DatasetID          apijson.Field
	Depth              apijson.Field
	Name               apijson.Field
	Namespace          apijson.Field
	ParentTrajectoryID apijson.Field
	RolloutContext     apijson.Field
	RootCaseID         apijson.Field
	ScopeRef           apijson.Field
	TrajectoryID       apijson.Field
	Variant            apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryGetResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryGetResponseJSON) RawJSON() string {
	return r.raw
}

// Namespace that assigned the scope reference.
type DatasetVersionTrajectoryGetResponseNamespace string

const (
	DatasetVersionTrajectoryGetResponseNamespaceWandb DatasetVersionTrajectoryGetResponseNamespace = "wandb"
)

func (r DatasetVersionTrajectoryGetResponseNamespace) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectoryGetResponseNamespaceWandb:
		return true
	}
	return false
}

// Null for an unclassified legacy trajectory.
type DatasetVersionTrajectoryGetResponseRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                `json:"client_record_key" api:"required"`
	Role            DatasetVersionTrajectoryGetResponseRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef DatasetVersionTrajectoryGetResponseRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef DatasetVersionTrajectoryGetResponseRolloutContextTraceRef `json:"trace_ref"`
	JSON     datasetVersionTrajectoryGetResponseRolloutContextJSON     `json:"-"`
}

// datasetVersionTrajectoryGetResponseRolloutContextJSON contains the JSON metadata
// for the struct [DatasetVersionTrajectoryGetResponseRolloutContext]
type datasetVersionTrajectoryGetResponseRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryGetResponseRolloutContext) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryGetResponseRolloutContextJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryGetResponseRolloutContextRole string

const (
	DatasetVersionTrajectoryGetResponseRolloutContextRoleEvaluatedRollout DatasetVersionTrajectoryGetResponseRolloutContextRole = "evaluated_rollout"
	DatasetVersionTrajectoryGetResponseRolloutContextRoleChildAgent       DatasetVersionTrajectoryGetResponseRolloutContextRole = "child_agent"
	DatasetVersionTrajectoryGetResponseRolloutContextRoleJudge            DatasetVersionTrajectoryGetResponseRolloutContextRole = "judge"
)

func (r DatasetVersionTrajectoryGetResponseRolloutContextRole) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectoryGetResponseRolloutContextRoleEvaluatedRollout,
		DatasetVersionTrajectoryGetResponseRolloutContextRoleChildAgent,
		DatasetVersionTrajectoryGetResponseRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type DatasetVersionTrajectoryGetResponseRolloutContextModelsRunRef struct {
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string `json:"entity" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string `json:"project" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	RunID string `json:"run_id" api:"required"`
	// Original nonnegative training step. Zero is a valid step. Absent when not
	// supplied.
	TrainingStep int64                                                             `json:"training_step" api:"nullable"`
	JSON         datasetVersionTrajectoryGetResponseRolloutContextModelsRunRefJSON `json:"-"`
}

// datasetVersionTrajectoryGetResponseRolloutContextModelsRunRefJSON contains the
// JSON metadata for the struct
// [DatasetVersionTrajectoryGetResponseRolloutContextModelsRunRef]
type datasetVersionTrajectoryGetResponseRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryGetResponseRolloutContextModelsRunRef) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryGetResponseRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type DatasetVersionTrajectoryGetResponseRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                        `json:"entity" api:"required"`
	Kind   DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                        `json:"project" api:"required"`
	JSON    datasetVersionTrajectoryGetResponseRolloutContextTraceRefJSON `json:"-"`
}

// datasetVersionTrajectoryGetResponseRolloutContextTraceRefJSON contains the JSON
// metadata for the struct
// [DatasetVersionTrajectoryGetResponseRolloutContextTraceRef]
type datasetVersionTrajectoryGetResponseRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *DatasetVersionTrajectoryGetResponseRolloutContextTraceRef) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectoryGetResponseRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKind string

const (
	DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKindWeaveCall DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKind = "weave_call"
)

func (r DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectoryGetResponseRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type DatasetVersionTrajectorySearchResponse struct {
	Trajectories []DatasetVersionTrajectorySearchResponseTrajectory `json:"trajectories" api:"required"`
	NextCursor   string                                             `json:"next_cursor"`
	JSON         datasetVersionTrajectorySearchResponseJSON         `json:"-"`
}

// datasetVersionTrajectorySearchResponseJSON contains the JSON metadata for the
// struct [DatasetVersionTrajectorySearchResponse]
type datasetVersionTrajectorySearchResponseJSON struct {
	Trajectories apijson.Field
	NextCursor   apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *DatasetVersionTrajectorySearchResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectorySearchResponseJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectorySearchResponseTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                           `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                           `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                           `json:"variant"         api:"required,nullable"`
	JSON           datasetVersionTrajectorySearchResponseTrajectoryJSON             `json:"-"`
}

// datasetVersionTrajectorySearchResponseTrajectoryJSON contains the JSON metadata
// for the struct [DatasetVersionTrajectorySearchResponseTrajectory]
type datasetVersionTrajectorySearchResponseTrajectoryJSON struct {
	Attributes         apijson.Field
	CommitID           apijson.Field
	DatasetID          apijson.Field
	Depth              apijson.Field
	Name               apijson.Field
	ParentTrajectoryID apijson.Field
	RolloutContext     apijson.Field
	RootCaseID         apijson.Field
	TrajectoryID       apijson.Field
	Variant            apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *DatasetVersionTrajectorySearchResponseTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectorySearchResponseTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                               `json:"client_record_key" api:"required"`
	Role            DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRef `json:"trace_ref"`
	JSON     datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextJSON     `json:"-"`
}

// datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextJSON contains
// the JSON metadata for the struct
// [DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContext]
type datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContext) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole string

const (
	DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleEvaluatedRollout DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole = "evaluated_rollout"
	DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleChildAgent       DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole = "child_agent"
	DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleJudge            DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole = "judge"
)

func (r DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRole) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleEvaluatedRollout,
		DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleChildAgent,
		DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRef struct {
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string `json:"entity" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string `json:"project" api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	RunID string `json:"run_id" api:"required"`
	// Original nonnegative training step. Zero is a valid step. Absent when not
	// supplied.
	TrainingStep int64                                                                            `json:"training_step" api:"nullable"`
	JSON         datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRefJSON `json:"-"`
}

// datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRef]
type datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                       `json:"entity" api:"required"`
	Kind   DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                       `json:"project" api:"required"`
	JSON    datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefJSON `json:"-"`
}

// datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRef]
type datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r datasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKind string

const (
	DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKindWeaveCall DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKind = "weave_call"
)

func (r DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case DatasetVersionTrajectorySearchResponseTrajectoriesRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type DatasetVersionTrajectoryListParams struct {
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
	// Selects trajectories using comparisons on name, depth, parent_trajectory_id, and
	// trajectory_variant joined with AND, OR, and NOT. A top-level trajectory's
	// parent_trajectory_id is null. trajectory_variant is the trajectory's own
	// variant, not its root case's, and is null for a trajectory created without one.
	// Compare parent_trajectory_id with null or a whole trajectory ID in either letter
	// case. Any other string, including a wildcard pattern, returns 400. Parentheses
	// group expressions. NOT and - bind tighter than AND and OR, and mixing AND and OR
	// at one level needs parentheses. Parentheses nest at most 32 deep.
	//
	// For name and trajectory_variant comparisons with = or !=, use these patterns:
	//
	//   - matches zero or more characters
	//
	// - matches a literal asterisk \\ matches a literal backslash
	//
	// A filter can contain at most 100 predicates and 65,536 bytes of normalized JSON
	// literals in total.
	//
	// Example:
	//
	//	depth = 0
	Filter param.Field[string] `query:"filter"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `query:"limit"`
	// name, depth, parent_trajectory_id, or trajectory_variant, optionally followed by
	// desc for descending order. Without desc, sorting is ascending. Omit to list
	// trajectories in the order they were created.
	OrderBy param.Field[string] `query:"order_by"`
}

// URLQuery serializes [DatasetVersionTrajectoryListParams]'s query parameters as
// `url.Values`.
func (r DatasetVersionTrajectoryListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

type DatasetVersionTrajectoryGetParams struct {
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
}

type DatasetVersionTrajectorySearchParams struct {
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
	Cursor param.Field[string] `json:"cursor"`
	// Selects trajectories using comparisons on name, depth, parent_trajectory_id, and
	// trajectory_variant joined with AND, OR, and NOT. A top-level trajectory's
	// parent_trajectory_id is null. trajectory_variant is the trajectory's own
	// variant, not its root case's, and is null for a trajectory created without one.
	// Compare parent_trajectory_id with null or a whole trajectory ID in either letter
	// case. Any other string, including a wildcard pattern, returns 400. Parentheses
	// group expressions. NOT and - bind tighter than AND and OR, and mixing AND and OR
	// at one level needs parentheses. Parentheses nest at most 32 deep.
	//
	// For name and trajectory_variant comparisons with = or !=, use these patterns:
	//
	//   - matches zero or more characters
	//
	// - matches a literal asterisk \\ matches a literal backslash
	//
	// A filter can contain at most 100 predicates and 65,536 bytes of normalized JSON
	// literals in total.
	//
	// Example:
	//
	//	depth = 0
	Filter param.Field[string] `json:"filter"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `json:"limit"`
	// name, depth, parent_trajectory_id, or trajectory_variant, optionally followed by
	// desc for descending order. Without desc, sorting is ascending. Omit to list
	// trajectories in the order they were created.
	OrderBy param.Field[string] `json:"order_by"`
}

func (r DatasetVersionTrajectorySearchParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}
