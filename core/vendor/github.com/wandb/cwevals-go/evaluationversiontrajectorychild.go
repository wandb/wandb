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

// EvaluationVersionTrajectoryChildService contains methods and other services that
// help with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationVersionTrajectoryChildService] method instead.
type EvaluationVersionTrajectoryChildService struct {
	Options []option.RequestOption
}

// NewEvaluationVersionTrajectoryChildService generates a new service that applies
// the given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewEvaluationVersionTrajectoryChildService(
	opts ...option.RequestOption,
) (r *EvaluationVersionTrajectoryChildService) {
	r = &EvaluationVersionTrajectoryChildService{}
	r.Options = opts
	return
}

// Returns direct child trajectories nested under a trajectory from the evaluation
// version's frozen dataset version, ordered by creation commit and trajectory ID.
// The evaluation version's `primary_target_kind` must be `trajectory`, and the
// parent trajectory must belong to the evaluation version's dataset version.
//
// Supply `root_case_id` to restrict results to direct child trajectories started
// from one turn case.
//
// Pass the returned `next_cursor` as `cursor` on the same route with the same
// `root_case_id` to read the next page. The last page has no `next_cursor`.
func (r *EvaluationVersionTrajectoryChildService) List(
	ctx context.Context,
	evaluationVersionID string,
	trajectoryID string,
	params EvaluationVersionTrajectoryChildListParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionTrajectoryChildListResponse, err error) {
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
	if evaluationVersionID == "" {
		err = errors.New("missing required evaluation_version_id parameter")
		return nil, err
	}
	if trajectoryID == "" {
		err = errors.New("missing required trajectory_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/trajectories/%s/children",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
		trajectoryID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

type EvaluationVersionTrajectoryChildListResponse struct {
	Trajectories []EvaluationVersionTrajectoryChildListResponseTrajectory `json:"trajectories" api:"required"`
	NextCursor   string                                                   `json:"next_cursor"`
	JSON         evaluationVersionTrajectoryChildListResponseJSON         `json:"-"`
}

// evaluationVersionTrajectoryChildListResponseJSON contains the JSON metadata for
// the struct [EvaluationVersionTrajectoryChildListResponse]
type evaluationVersionTrajectoryChildListResponseJSON struct {
	Trajectories apijson.Field
	NextCursor   apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryChildListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryChildListResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryChildListResponseTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                                 `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                                 `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                                 `json:"variant"         api:"required,nullable"`
	JSON           evaluationVersionTrajectoryChildListResponseTrajectoryJSON             `json:"-"`
}

// evaluationVersionTrajectoryChildListResponseTrajectoryJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryChildListResponseTrajectory]
type evaluationVersionTrajectoryChildListResponseTrajectoryJSON struct {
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

func (r *EvaluationVersionTrajectoryChildListResponseTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryChildListResponseTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                                     `json:"client_record_key" api:"required"`
	Role            EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRef `json:"trace_ref"`
	JSON     evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextJSON     `json:"-"`
}

// evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContext]
type evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContext) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole string

const (
	EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleEvaluatedRollout EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole = "evaluated_rollout"
	EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleChildAgent       EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole = "child_agent"
	EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleJudge            EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole = "judge"
)

func (r EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRole) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleEvaluatedRollout,
		EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleChildAgent,
		EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRef struct {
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
	TrainingStep int64                                                                                  `json:"training_step" api:"nullable"`
	JSON         evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRefJSON `json:"-"`
}

// evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRef]
type evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                             `json:"entity" api:"required"`
	Kind   EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                             `json:"project" api:"required"`
	JSON    evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefJSON `json:"-"`
}

// evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRef]
type evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKind string

const (
	EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKindWeaveCall EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKind = "weave_call"
)

func (r EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryChildListResponseTrajectoriesRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type EvaluationVersionTrajectoryChildListParams struct {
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
	// Optional turn case ID to restrict results to direct child trajectories started
	// from that turn.
	RootCaseID param.Field[string] `query:"root_case_id" format:"uuid"`
}

// URLQuery serializes [EvaluationVersionTrajectoryChildListParams]'s query
// parameters as `url.Values`.
func (r EvaluationVersionTrajectoryChildListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}
