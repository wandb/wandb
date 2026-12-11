// File generated from our OpenAPI spec by Stainless.

package cwevals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/wandb/cwevals-go/internal/apijson"
	"github.com/wandb/cwevals-go/internal/param"
	"github.com/wandb/cwevals-go/internal/requestconfig"
	"github.com/wandb/cwevals-go/option"
)

// EvaluationScoreService contains methods and other services that help with
// interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationScoreService] method instead.
type EvaluationScoreService struct {
	Options []option.RequestOption
}

// NewEvaluationScoreService generates a new service that applies the given options
// to each request. These options are applied after the parent client's options (if
// there is one), and before any request-specific options.
func NewEvaluationScoreService(opts ...option.RequestOption) (r *EvaluationScoreService) {
	r = &EvaluationScoreService{}
	r.Options = opts
	return
}

// Creates missing Scorers from scalar values and selects their versions on the
// pending Evaluation head. Reuses existing names and enforces their value types.
// Targets must exist in the Scope and match the Evaluation's primary target kind.
// This does not attach targets to the source Dataset or publish an
// EvaluationVersion. Retry the same request with the same Idempotency-Key after a
// failure. Registrations may remain even when Score publication fails.
//
// Request bodies must be at most 16 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *EvaluationScoreService) New(
	ctx context.Context,
	evaluationID string,
	params EvaluationScoreNewParams,
	opts ...option.RequestOption,
) (res *EvaluationScoreNewResponse, err error) {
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
	if evaluationID == "" {
		err = errors.New("missing required evaluation_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluations/%s/scores",
		params.Namespace,
		params.ScopeID,
		evaluationID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

type EvaluationScoreNewResponse struct {
	CommitID           int64                          `json:"commit_id"            api:"required"`
	PublishOperationID string                         `json:"publish_operation_id" api:"required" format:"uuid"`
	ScoreIDs           []string                       `json:"score_ids"            api:"required" format:"uuid"`
	JSON               evaluationScoreNewResponseJSON `json:"-"`
}

// evaluationScoreNewResponseJSON contains the JSON metadata for the struct
// [EvaluationScoreNewResponse]
type evaluationScoreNewResponseJSON struct {
	CommitID           apijson.Field
	PublishOperationID apijson.Field
	ScoreIDs           apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationScoreNewResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationScoreNewResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationScoreNewParams struct {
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
	// At most 256 distinct Scorer names per request.
	Scores param.Field[[]EvaluationScoreNewParamsScore] `json:"scores" api:"required"`
}

func (r EvaluationScoreNewParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationScoreNewParamsScore struct {
	// The Evaluation's Scorer name, without leading or trailing whitespace.
	Name   param.Field[string]                               `json:"name"   api:"required"`
	Target param.Field[EvaluationScoreNewParamsScoresTarget] `json:"target" api:"required"`
	// A boolean, number, or string. New numeric Scorers use number. Existing declared
	// types are enforced.
	Value      param.Field[interface{}]            `json:"value"      api:"required"`
	Attributes param.Field[map[string]interface{}] `json:"attributes"`
}

func (r EvaluationScoreNewParamsScore) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationScoreNewParamsScoresTarget struct {
	// ID of the published case, comparison, or trajectory selected by kind.
	ID param.Field[string] `json:"id" api:"required" format:"uuid"`
	// Kind of resource being scored.
	Kind param.Field[EvaluationScoreNewParamsScoresTargetKind] `json:"kind" api:"required"`
}

func (r EvaluationScoreNewParamsScoresTarget) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Kind of resource being scored.
type EvaluationScoreNewParamsScoresTargetKind string

const (
	EvaluationScoreNewParamsScoresTargetKindCase       EvaluationScoreNewParamsScoresTargetKind = "case"
	EvaluationScoreNewParamsScoresTargetKindComparison EvaluationScoreNewParamsScoresTargetKind = "comparison"
	EvaluationScoreNewParamsScoresTargetKindTrajectory EvaluationScoreNewParamsScoresTargetKind = "trajectory"
)

func (r EvaluationScoreNewParamsScoresTargetKind) IsKnown() bool {
	switch r {
	case EvaluationScoreNewParamsScoresTargetKindCase,
		EvaluationScoreNewParamsScoresTargetKindComparison,
		EvaluationScoreNewParamsScoresTargetKindTrajectory:
		return true
	}
	return false
}
