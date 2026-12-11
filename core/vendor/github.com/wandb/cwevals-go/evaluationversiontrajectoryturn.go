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

// EvaluationVersionTrajectoryTurnService contains methods and other services that
// help with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationVersionTrajectoryTurnService] method instead.
type EvaluationVersionTrajectoryTurnService struct {
	Options []option.RequestOption
}

// NewEvaluationVersionTrajectoryTurnService generates a new service that applies
// the given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewEvaluationVersionTrajectoryTurnService(
	opts ...option.RequestOption,
) (r *EvaluationVersionTrajectoryTurnService) {
	r = &EvaluationVersionTrajectoryTurnService{}
	r.Options = opts
	return
}

// Returns a trajectory's turn cases from the evaluation version's frozen dataset
// version in creation order. The trajectory's root case is not listed. Unlike the
// live trajectory cases route, this read uses the frozen dataset version and can
// include child IDs and scores. The evaluation version's `primary_target_kind`
// must be `trajectory`, and the trajectory must belong to the evaluation version's
// dataset version. Turn cases removed from the dataset by the cutoff are left out,
// so a page can hold fewer turns than `limit`, or none, while `next_cursor`
// continues.
//
// When `include_children` is true, each turn includes the direct child
// trajectories started from that turn case in the frozen dataset version. When
// `scorer_version_ids` is supplied, every ID must name a case-target scorer
// version selected on the evaluation version or a live case-target scorer version
// in the scope, and each turn includes the newest score for each requested scorer
// at the evaluation version's score cutoff.
//
// Pass the returned `next_cursor` as `cursor` on the same route to read the next
// page. The last page has no `next_cursor`.
func (r *EvaluationVersionTrajectoryTurnService) List(
	ctx context.Context,
	evaluationVersionID string,
	trajectoryID string,
	params EvaluationVersionTrajectoryTurnListParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionTrajectoryTurnListResponse, err error) {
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
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/trajectories/%s/turns",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
		trajectoryID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

type EvaluationVersionTrajectoryTurnListResponse struct {
	Turns      []EvaluationVersionTrajectoryTurnListResponseTurn `json:"turns"       api:"required"`
	NextCursor string                                            `json:"next_cursor"`
	JSON       evaluationVersionTrajectoryTurnListResponseJSON   `json:"-"`
}

// evaluationVersionTrajectoryTurnListResponseJSON contains the JSON metadata for
// the struct [EvaluationVersionTrajectoryTurnListResponse]
type evaluationVersionTrajectoryTurnListResponseJSON struct {
	Turns       apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryTurnListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryTurnListResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryTurnListResponseTurn struct {
	Attributes map[string]interface{} `json:"attributes" api:"required"`
	CaseID     string                 `json:"case_id"    api:"required" format:"uuid"`
	// Direct child trajectories started from this turn case in the frozen dataset
	// version, in creation order. Empty when include_children is false or when there
	// are none.
	ChildTrajectoryIDs []string    `json:"child_trajectory_ids" api:"required"          format:"uuid"`
	CommitID           int64       `json:"commit_id"            api:"required"`
	ExampleKey         string      `json:"example_key"          api:"required,nullable"`
	Input              interface{} `json:"input"                api:"required"`
	Output             interface{} `json:"output"               api:"required"`
	// The newest score at the evaluation version's score cutoff for each requested
	// case-target scorer version, in request order. A scorer with no score on this
	// turn is left out.
	Scores []EvaluationVersionTrajectoryTurnListResponseTurnsScore `json:"scores" api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                            `json:"tags"    api:"required"`
	Variant string                                              `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionTrajectoryTurnListResponseTurnJSON `json:"-"`
}

// evaluationVersionTrajectoryTurnListResponseTurnJSON contains the JSON metadata
// for the struct [EvaluationVersionTrajectoryTurnListResponseTurn]
type evaluationVersionTrajectoryTurnListResponseTurnJSON struct {
	Attributes         apijson.Field
	CaseID             apijson.Field
	ChildTrajectoryIDs apijson.Field
	CommitID           apijson.Field
	ExampleKey         apijson.Field
	Input              apijson.Field
	Output             apijson.Field
	Scores             apijson.Field
	Tags               apijson.Field
	Variant            apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryTurnListResponseTurn) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryTurnListResponseTurnJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryTurnListResponseTurnsScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                                    `json:"attributes"`
	JSON       evaluationVersionTrajectoryTurnListResponseTurnsScoreJSON `json:"-"`
}

// evaluationVersionTrajectoryTurnListResponseTurnsScoreJSON contains the JSON
// metadata for the struct [EvaluationVersionTrajectoryTurnListResponseTurnsScore]
type evaluationVersionTrajectoryTurnListResponseTurnsScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionTrajectoryTurnListResponseTurnsScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionTrajectoryTurnListResponseTurnsScoreJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionTrajectoryTurnListParams struct {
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
	// Include direct child trajectory IDs started from each turn case.
	IncludeChildren param.Field[bool] `query:"include_children"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `query:"limit"`
	// Optional comma-separated case-target scorer version IDs whose newest scores at
	// the evaluation version's score cutoff are returned for each turn.
	ScorerVersionIDs param.Field[[]string] `query:"scorer_version_ids" format:"uuid"`
}

// URLQuery serializes [EvaluationVersionTrajectoryTurnListParams]'s query
// parameters as `url.Values`.
func (r EvaluationVersionTrajectoryTurnListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}
