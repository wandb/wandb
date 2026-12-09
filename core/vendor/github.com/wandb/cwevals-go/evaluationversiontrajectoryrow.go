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

// EvaluationVersionTrajectoryRowService contains methods and other services that
// help with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationVersionTrajectoryRowService] method instead.
type EvaluationVersionTrajectoryRowService struct {
	Options []option.RequestOption
}

// NewEvaluationVersionTrajectoryRowService generates a new service that applies
// the given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewEvaluationVersionTrajectoryRowService(opts ...option.RequestOption) (r *EvaluationVersionTrajectoryRowService) {
	r = &EvaluationVersionTrajectoryRowService{}
	r.Options = opts
	return
}

// Returns trajectories, their root cases, and their selected scores from the
// frozen evaluation version. Child trajectories are rows too. The evaluation
// version's `primary_target_kind` must be `trajectory`.
//
// Use these column names in `filter` and `order_by`:
//
//   - `name`, `depth`, `parent_trajectory_id`, `rollout_role`, or
//     `evaluated_trajectory_id` for the trajectory's own fields.
//     `parent_trajectory_id` is null for a top-level trajectory, `rollout_role` is
//     null when the trajectory has no rollout context, and `evaluated_trajectory_id`
//     is null when not set. Compare `parent_trajectory_id` and
//     `evaluated_trajectory_id` with a whole trajectory ID in either letter case.
//     Any other string, including a wildcard pattern, returns 400. Exact
//     `rollout_role` comparisons accept `evaluated_rollout`, `child_agent`, `judge`,
//     or null. An unknown role returns 400. Wildcard filters still match role text.
//   - `variant`, `i.<name>`, or `o.<name>` for the root case's variant or one of its
//     input or output fields.
//   - `s.<name>` for the trajectory's score from a selected scorer.
//
// `input`, `output`, and `score` are also accepted as the longer forms of `i`,
// `o`, and `s`. Filtering and sorting happen before pagination.
//
// Pass the returned `next_cursor` as `cursor`, with the same `filter` and
// `order_by`, to read the next page. The last page has no `next_cursor`.
//
// Filtering or sorting by `rollout_role` or `evaluated_trajectory_id` returns 501
// until the ClickHouse rollout-context schema is installed.
//
// The encoded request target (path and query string) must be at most 8000 bytes.
// Larger requests return 414 URI Too Long with error code `request_uri_too_long`.
// Retry the same parameters through the corresponding POST
// `/trajectory-rows/search` operation.
func (r *EvaluationVersionTrajectoryRowService) List(
	ctx context.Context,
	evaluationVersionID string,
	params EvaluationVersionTrajectoryRowListParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionTrajectoryRowListResponse, err error) {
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
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/trajectory-rows",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Returns the trajectory's row from the frozen evaluation version. The trajectory
// must be in the evaluation version's dataset version. Child trajectories are rows
// too. Any other trajectory returns 404. The evaluation version's
// `primary_target_kind` must be `trajectory`.
func (r *EvaluationVersionTrajectoryRowService) Get(
	ctx context.Context,
	evaluationVersionID string,
	trajectoryID string,
	query EvaluationVersionTrajectoryRowGetParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionTrajectoryRowGetResponse, err error) {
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
	if evaluationVersionID == "" {
		err = errors.New("missing required evaluation_version_id parameter")
		return nil, err
	}
	if trajectoryID == "" {
		err = errors.New("missing required trajectory_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/trajectory-rows/%s",
		query.Namespace,
		query.ScopeID,
		evaluationVersionID,
		trajectoryID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, nil, &res, opts...)
	return res, err
}

// Reads the same frozen trajectory rows as
// list-evaluation-version-trajectory-rows, with `filter`, `order_by`, `limit`, and
// `cursor` in a JSON body. `filter` and `order_by` take the same columns, and a
// `next_cursor` from either operation continues on the other with the same
// `filter` and `order_by`. Filtering and sorting happen before pagination.
//
// Filtering or sorting by `rollout_role` or `evaluated_trajectory_id` returns 501
// until the ClickHouse rollout-context schema is installed.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *EvaluationVersionTrajectoryRowService) Search(
	ctx context.Context,
	evaluationVersionID string,
	params EvaluationVersionTrajectoryRowSearchParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionTrajectoryRowSearchResponse, err error) {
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
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/trajectory-rows/search",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

type EvaluationVersionTrajectoryRowListResponse struct {
	Rows       []EvaluationVersionTrajectoryRowListResponseRow `json:"rows"        api:"required"`
	NextCursor string                                          `json:"next_cursor"`
	JSON       evaluationVersionTrajectoryRowListResponseJSON  `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseJSON contains the JSON metadata for
// the struct [EvaluationVersionTrajectoryRowListResponse]
type evaluationVersionTrajectoryRowListResponseJSON struct {
	Rows        apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowListResponseRow struct {
	// The case the trajectory starts from.
	RootCase EvaluationVersionTrajectoryRowListResponseRowsRootCase `json:"root_case" api:"required"`
	// The newest score of each scorer the evaluation selects, in selection order. A
	// scorer with no score on this trajectory is left out.
	Scores     []EvaluationVersionTrajectoryRowListResponseRowsScore    `json:"scores"     api:"required"`
	Trajectory EvaluationVersionTrajectoryRowListResponseRowsTrajectory `json:"trajectory" api:"required"`
	JSON       evaluationVersionTrajectoryRowListResponseRowJSON        `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowJSON contains the JSON metadata for
// the struct [EvaluationVersionTrajectoryRowListResponseRow]
type evaluationVersionTrajectoryRowListResponseRowJSON struct {
	RootCase    apijson.Field
	Scores      apijson.Field
	Trajectory  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowJSON) RawJSON() string {
	return r.raw
}

// The case the trajectory starts from.
type EvaluationVersionTrajectoryRowListResponseRowsRootCase struct {
	Attributes map[string]interface{} `json:"attributes"  api:"required"`
	CaseID     string                 `json:"case_id"     api:"required"          format:"uuid"`
	CommitID   int64                  `json:"commit_id"   api:"required"`
	ExampleKey string                 `json:"example_key" api:"required,nullable"`
	Input      interface{}            `json:"input"       api:"required"`
	Output     interface{}            `json:"output"      api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                                   `json:"tags"    api:"required"`
	Variant string                                                     `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionTrajectoryRowListResponseRowsRootCaseJSON `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsRootCaseJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryRowListResponseRowsRootCase]
type evaluationVersionTrajectoryRowListResponseRowsRootCaseJSON struct {
	Attributes  apijson.Field
	CaseID      apijson.Field
	CommitID    apijson.Field
	ExampleKey  apijson.Field
	Input       apijson.Field
	Output      apijson.Field
	Tags        apijson.Field
	Variant     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRowsRootCase) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsRootCaseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowListResponseRowsScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                                  `json:"attributes"`
	JSON       evaluationVersionTrajectoryRowListResponseRowsScoreJSON `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsScoreJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryRowListResponseRowsScore]
type evaluationVersionTrajectoryRowListResponseRowsScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRowsScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsScoreJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowListResponseRowsTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                                 `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                                 `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                                 `json:"variant"         api:"required,nullable"`
	JSON           evaluationVersionTrajectoryRowListResponseRowsTrajectoryJSON           `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsTrajectoryJSON contains the JSON
// metadata for the struct
// [EvaluationVersionTrajectoryRowListResponseRowsTrajectory]
type evaluationVersionTrajectoryRowListResponseRowsTrajectoryJSON struct {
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

func (r *EvaluationVersionTrajectoryRowListResponseRowsTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                                     `json:"client_record_key" api:"required"`
	Role            EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRef `json:"trace_ref"`
	JSON     evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextJSON     `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContext]
type evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContext) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole string

const (
	EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleEvaluatedRollout EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole = "evaluated_rollout"
	EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleChildAgent       EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole = "child_agent"
	EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleJudge            EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole = "judge"
)

func (r EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRole) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleEvaluatedRollout,
		EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleChildAgent,
		EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRef struct {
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
	JSON         evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRef]
type evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                             `json:"entity" api:"required"`
	Kind   EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                             `json:"project" api:"required"`
	JSON    evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRef]
type evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKind string

const (
	EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKindWeaveCall EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKind = "weave_call"
)

func (r EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowListResponseRowsTrajectoryRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type EvaluationVersionTrajectoryRowGetResponse struct {
	// The case the trajectory starts from.
	RootCase EvaluationVersionTrajectoryRowGetResponseRootCase `json:"root_case" api:"required"`
	// The newest score of each scorer the evaluation selects, in selection order. A
	// scorer with no score on this trajectory is left out.
	Scores     []EvaluationVersionTrajectoryRowGetResponseScore    `json:"scores"     api:"required"`
	Trajectory EvaluationVersionTrajectoryRowGetResponseTrajectory `json:"trajectory" api:"required"`
	JSON       evaluationVersionTrajectoryRowGetResponseJSON       `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseJSON contains the JSON metadata for the
// struct [EvaluationVersionTrajectoryRowGetResponse]
type evaluationVersionTrajectoryRowGetResponseJSON struct {
	RootCase    apijson.Field
	Scores      apijson.Field
	Trajectory  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseJSON) RawJSON() string {
	return r.raw
}

// The case the trajectory starts from.
type EvaluationVersionTrajectoryRowGetResponseRootCase struct {
	Attributes map[string]interface{} `json:"attributes"  api:"required"`
	CaseID     string                 `json:"case_id"     api:"required"          format:"uuid"`
	CommitID   int64                  `json:"commit_id"   api:"required"`
	ExampleKey string                 `json:"example_key" api:"required,nullable"`
	Input      interface{}            `json:"input"       api:"required"`
	Output     interface{}            `json:"output"      api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                              `json:"tags"    api:"required"`
	Variant string                                                `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionTrajectoryRowGetResponseRootCaseJSON `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseRootCaseJSON contains the JSON metadata
// for the struct [EvaluationVersionTrajectoryRowGetResponseRootCase]
type evaluationVersionTrajectoryRowGetResponseRootCaseJSON struct {
	Attributes  apijson.Field
	CaseID      apijson.Field
	CommitID    apijson.Field
	ExampleKey  apijson.Field
	Input       apijson.Field
	Output      apijson.Field
	Tags        apijson.Field
	Variant     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponseRootCase) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseRootCaseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowGetResponseScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                             `json:"attributes"`
	JSON       evaluationVersionTrajectoryRowGetResponseScoreJSON `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseScoreJSON contains the JSON metadata
// for the struct [EvaluationVersionTrajectoryRowGetResponseScore]
type evaluationVersionTrajectoryRowGetResponseScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponseScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseScoreJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowGetResponseTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                            `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                            `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                            `json:"variant"         api:"required,nullable"`
	JSON           evaluationVersionTrajectoryRowGetResponseTrajectoryJSON           `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseTrajectoryJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryRowGetResponseTrajectory]
type evaluationVersionTrajectoryRowGetResponseTrajectoryJSON struct {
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

func (r *EvaluationVersionTrajectoryRowGetResponseTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                                `json:"client_record_key" api:"required"`
	Role            EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRef `json:"trace_ref"`
	JSON     evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextJSON     `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextJSON contains
// the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContext]
type evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContext) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole string

const (
	EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleEvaluatedRollout EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole = "evaluated_rollout"
	EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleChildAgent       EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole = "child_agent"
	EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleJudge            EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole = "judge"
)

func (r EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRole) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleEvaluatedRollout,
		EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleChildAgent,
		EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRef struct {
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
	TrainingStep int64                                                                             `json:"training_step" api:"nullable"`
	JSON         evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRef]
type evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                        `json:"entity" api:"required"`
	Kind   EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                        `json:"project" api:"required"`
	JSON    evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRef]
type evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKind string

const (
	EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKindWeaveCall EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKind = "weave_call"
)

func (r EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowGetResponseTrajectoryRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type EvaluationVersionTrajectoryRowSearchResponse struct {
	Rows       []EvaluationVersionTrajectoryRowSearchResponseRow `json:"rows"        api:"required"`
	NextCursor string                                            `json:"next_cursor"`
	JSON       evaluationVersionTrajectoryRowSearchResponseJSON  `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseJSON contains the JSON metadata for
// the struct [EvaluationVersionTrajectoryRowSearchResponse]
type evaluationVersionTrajectoryRowSearchResponseJSON struct {
	Rows        apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowSearchResponseRow struct {
	// The case the trajectory starts from.
	RootCase EvaluationVersionTrajectoryRowSearchResponseRowsRootCase `json:"root_case" api:"required"`
	// The newest score of each scorer the evaluation selects, in selection order. A
	// scorer with no score on this trajectory is left out.
	Scores     []EvaluationVersionTrajectoryRowSearchResponseRowsScore    `json:"scores"     api:"required"`
	Trajectory EvaluationVersionTrajectoryRowSearchResponseRowsTrajectory `json:"trajectory" api:"required"`
	JSON       evaluationVersionTrajectoryRowSearchResponseRowJSON        `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowJSON contains the JSON metadata
// for the struct [EvaluationVersionTrajectoryRowSearchResponseRow]
type evaluationVersionTrajectoryRowSearchResponseRowJSON struct {
	RootCase    apijson.Field
	Scores      apijson.Field
	Trajectory  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowJSON) RawJSON() string {
	return r.raw
}

// The case the trajectory starts from.
type EvaluationVersionTrajectoryRowSearchResponseRowsRootCase struct {
	Attributes map[string]interface{} `json:"attributes"  api:"required"`
	CaseID     string                 `json:"case_id"     api:"required"          format:"uuid"`
	CommitID   int64                  `json:"commit_id"   api:"required"`
	ExampleKey string                 `json:"example_key" api:"required,nullable"`
	Input      interface{}            `json:"input"       api:"required"`
	Output     interface{}            `json:"output"      api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                                     `json:"tags"    api:"required"`
	Variant string                                                       `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionTrajectoryRowSearchResponseRowsRootCaseJSON `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsRootCaseJSON contains the JSON
// metadata for the struct
// [EvaluationVersionTrajectoryRowSearchResponseRowsRootCase]
type evaluationVersionTrajectoryRowSearchResponseRowsRootCaseJSON struct {
	Attributes  apijson.Field
	CaseID      apijson.Field
	CommitID    apijson.Field
	ExampleKey  apijson.Field
	Input       apijson.Field
	Output      apijson.Field
	Tags        apijson.Field
	Variant     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsRootCase) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsRootCaseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowSearchResponseRowsScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                                    `json:"attributes"`
	JSON       evaluationVersionTrajectoryRowSearchResponseRowsScoreJSON `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsScoreJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryRowSearchResponseRowsScore]
type evaluationVersionTrajectoryRowSearchResponseRowsScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsScoreJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectory struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CommitID   int64                  `json:"commit_id"  api:"required"`
	DatasetID  string                 `json:"dataset_id" api:"required" format:"uuid"`
	// 0 for a top-level trajectory, otherwise one more than its parent's.
	Depth int64  `json:"depth" api:"required"`
	Name  string `json:"name"  api:"required"`
	// Null for a top-level trajectory.
	ParentTrajectoryID string `json:"parent_trajectory_id" api:"required,nullable" format:"uuid"`
	// Null for an unclassified legacy trajectory.
	RolloutContext EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContext `json:"rollout_context" api:"required,nullable"`
	RootCaseID     string                                                                   `json:"root_case_id"    api:"required"          format:"uuid"`
	TrajectoryID   string                                                                   `json:"trajectory_id"   api:"required"          format:"uuid"`
	Variant        string                                                                   `json:"variant"         api:"required,nullable"`
	JSON           evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryJSON           `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryJSON contains the JSON
// metadata for the struct
// [EvaluationVersionTrajectoryRowSearchResponseRowsTrajectory]
type evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryJSON struct {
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

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsTrajectory) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryJSON) RawJSON() string {
	return r.raw
}

// Null for an unclassified legacy trajectory.
type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContext struct {
	// Caller correlation key. CES does not enforce uniqueness.
	ClientRecordKey string                                                                       `json:"client_record_key" api:"required"`
	Role            EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole `json:"role"              api:"required"`
	// Required only for a judge. A published evaluated rollout in this Dataset with
	// the same root Case.
	EvaluatedTrajectoryID string `json:"evaluated_trajectory_id" api:"nullable" format:"uuid"`
	// Canonical Models run identity and original training step. Omitted and null
	// values are equivalent.
	ModelsRunRef EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRef `json:"models_run_ref"`
	// An immutable reference to a completed trace. Omitted and null values are
	// equivalent. CES does not fetch the trace.
	TraceRef EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRef `json:"trace_ref"`
	JSON     evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextJSON     `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContext]
type evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextJSON struct {
	ClientRecordKey       apijson.Field
	Role                  apijson.Field
	EvaluatedTrajectoryID apijson.Field
	ModelsRunRef          apijson.Field
	TraceRef              apijson.Field
	raw                   string
	ExtraFields           map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContext) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole string

const (
	EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleEvaluatedRollout EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole = "evaluated_rollout"
	EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleChildAgent       EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole = "child_agent"
	EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleJudge            EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole = "judge"
)

func (r EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRole) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleEvaluatedRollout,
		EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleChildAgent,
		EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextRoleJudge:
		return true
	}
	return false
}

// Canonical Models run identity and original training step. Omitted and null
// values are equivalent.
type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRef struct {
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
	TrainingStep int64                                                                                    `json:"training_step" api:"nullable"`
	JSON         evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRef]
type evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRefJSON struct {
	Entity       apijson.Field
	Project      apijson.Field
	RunID        apijson.Field
	TrainingStep apijson.Field
	raw          string
	ExtraFields  map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextModelsRunRefJSON) RawJSON() string {
	return r.raw
}

// An immutable reference to a completed trace. Omitted and null values are
// equivalent. CES does not fetch the trace.
type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRef struct {
	// Weave call ID. Trace access still requires authorization in Weave.
	CallID string `json:"call_id" api:"required" format:"uuid"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Entity string                                                                               `json:"entity" api:"required"`
	Kind   EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKind `json:"kind"   api:"required"`
	// Raw identifier segment. No leading or trailing whitespace, control characters,
	// the names . and .., or any of / \ ? # : @ %.
	Project string                                                                               `json:"project" api:"required"`
	JSON    evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefJSON `json:"-"`
}

// evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefJSON
// contains the JSON metadata for the struct
// [EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRef]
type evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefJSON struct {
	CallID      apijson.Field
	Entity      apijson.Field
	Kind        apijson.Field
	Project     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRef) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKind string

const (
	EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKindWeaveCall EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKind = "weave_call"
)

func (r EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKind) IsKnown() bool {
	switch r {
	case EvaluationVersionTrajectoryRowSearchResponseRowsTrajectoryRolloutContextTraceRefKindWeaveCall:
		return true
	}
	return false
}

type EvaluationVersionTrajectoryRowListParams struct {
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
	// Selects rows using column comparisons joined with AND, OR, and NOT. Parentheses
	// group expressions. NOT and - bind tighter than AND and OR, and mixing AND and OR
	// at one level needs parentheses. Parentheses nest at most 32 deep. A number
	// compares numerically with an integer input, output, or score column.
	//
	// For string comparisons with = or !=, use these patterns:
	//
	//   - matches zero or more characters
	//
	// - matches a literal asterisk \\ matches a literal backslash
	//
	// When rows are cases, the predicate tags:"<name>" matches a case that has that
	// tag.
	//
	// A filter can contain at most 100 predicates and 65,536 bytes of normalized JSON
	// literals in total.
	//
	// Example:
	//
	//	variant = "model-a" AND i.split = "test"
	Filter param.Field[string] `query:"filter"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `query:"limit"`
	// Column to sort by, optionally followed by desc for descending order. Without
	// desc, sorting is ascending. Rows cannot be sorted by tags. Omit to use the
	// operation's standard order.
	OrderBy param.Field[string] `query:"order_by"`
}

// URLQuery serializes [EvaluationVersionTrajectoryRowListParams]'s query
// parameters as `url.Values`.
func (r EvaluationVersionTrajectoryRowListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

type EvaluationVersionTrajectoryRowGetParams struct {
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

type EvaluationVersionTrajectoryRowSearchParams struct {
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
	// Selects rows using column comparisons joined with AND, OR, and NOT. Parentheses
	// group expressions. NOT and - bind tighter than AND and OR, and mixing AND and OR
	// at one level needs parentheses. Parentheses nest at most 32 deep. A number
	// compares numerically with an integer input, output, or score column.
	//
	// For string comparisons with = or !=, use these patterns:
	//
	//   - matches zero or more characters
	//
	// - matches a literal asterisk \\ matches a literal backslash
	//
	// When rows are cases, the predicate tags:"<name>" matches a case that has that
	// tag.
	//
	// A filter can contain at most 100 predicates and 65,536 bytes of normalized JSON
	// literals in total.
	//
	// Example:
	//
	//	variant = "model-a" AND i.split = "test"
	Filter param.Field[string] `json:"filter"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `json:"limit"`
	// Column to sort by, optionally followed by desc for descending order. Without
	// desc, sorting is ascending. Rows cannot be sorted by tags. Omit to use the
	// operation's standard order.
	OrderBy param.Field[string] `json:"order_by"`
}

func (r EvaluationVersionTrajectoryRowSearchParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}
