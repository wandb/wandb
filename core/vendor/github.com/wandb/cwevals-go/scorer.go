// File generated from our OpenAPI spec by Stainless.

package cwevals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/wandb/cwevals-go/internal/apijson"
	"github.com/wandb/cwevals-go/internal/apiquery"
	"github.com/wandb/cwevals-go/internal/param"
	"github.com/wandb/cwevals-go/internal/requestconfig"
	"github.com/wandb/cwevals-go/option"
)

// ScorerService contains methods and other services that help with interacting
// with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewScorerService] method instead.
type ScorerService struct {
	Options  []option.RequestOption
	Versions *ScorerVersionService
}

// NewScorerService generates a new service that applies the given options to each
// request. These options are applied after the parent client's options (if there
// is one), and before any request-specific options.
func NewScorerService(opts ...option.RequestOption) (r *ScorerService) {
	r = &ScorerService{}
	r.Options = opts
	r.Versions = NewScorerVersionService(opts...)
	return
}

// Creates a stable scorer identity and its first immutable version. The version
// defines the scorer name, score value type, allowed target kinds, and optionally
// the implementation that produces its scores.
//
// This operation records the scorer's specification. Your application calculates
// score values and submits them through the scores API.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *ScorerService) New(
	ctx context.Context,
	params ScorerNewParams,
	opts ...option.RequestOption,
) (res *ScorerNewResponse, err error) {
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
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers", params.Namespace, params.ScopeID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

// Pages the scope's scorers in ID order. IDs are time-ordered, so the order
// approximates creation order. A scope with no scorers returns an empty page.
func (r *ScorerService) List(
	ctx context.Context,
	params ScorerListParams,
	opts ...option.RequestOption,
) (res *ScorerListResponse, err error) {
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
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers", params.Namespace, params.ScopeID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Soft-deletes the scorer. It and its scorer versions then return 404 and leave
// list-scorers, and new versions and scores for it are rejected with 404. A scorer
// that an evaluation's unpublished head still selects returns 409 resource_in_use.
// Delete that evaluation first. Published evaluation versions that selected it,
// and scores already written, are unchanged. An absent or already deleted scorer
// returns 404. A retry with the same Idempotency-Key replays the first response.
func (r *ScorerService) Delete(
	ctx context.Context,
	scorerID string,
	body ScorerDeleteParams,
	opts ...option.RequestOption,
) (err error) {
	opts = slices.Concat(r.Options, opts)
	opts = append([]option.RequestOption{option.WithHeader("Accept", "*/*")}, opts...)
	precfg, err := requestconfig.PreRequestOptions(opts...)
	if err != nil {
		return err
	}
	requestconfig.UseDefaultParam(&body.Namespace, precfg.Namespace)
	requestconfig.UseDefaultParam(&body.ScopeID, precfg.ScopeID)
	if body.Namespace.Value == "" {
		err = errors.New("missing required namespace parameter")
		return err
	}
	if body.ScopeID.Value == "" {
		err = errors.New("missing required scope_id parameter")
		return err
	}
	if scorerID == "" {
		err = errors.New("missing required scorer_id parameter")
		return err
	}
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers/%s", body.Namespace, body.ScopeID, scorerID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}

// Returns the scorer's stable ID and creation time. To read its name, score type,
// and allowed targets, get a specific scorer version.
func (r *ScorerService) Get(
	ctx context.Context,
	scorerID string,
	query ScorerGetParams,
	opts ...option.RequestOption,
) (res *ScorerGetResponse, err error) {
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
	if scorerID == "" {
		err = errors.New("missing required scorer_id parameter")
		return nil, err
	}
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers/%s", query.Namespace, query.ScopeID, scorerID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, nil, &res, opts...)
	return res, err
}

type ScorerNewResponse struct {
	AllowedTargetKinds []ScorerNewResponseAllowedTargetKind `json:"allowed_target_kinds" api:"required"`
	Description        string                               `json:"description"          api:"required,nullable"`
	// Whether higher scores are better. Null when the scorer version does not set it,
	// so its scores have no direction.
	HigherIsBetter bool   `json:"higher_is_better" api:"required,nullable"`
	Name           string `json:"name"             api:"required"`
	// Namespace that assigned the scope reference.
	Namespace ScorerNewResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                     `json:"scope_ref"  api:"required"`
	ScorerID  string                     `json:"scorer_id"  api:"required" format:"uuid"`
	ValueType ScorerNewResponseValueType `json:"value_type" api:"required"`
	VersionID string                     `json:"version_id" api:"required" format:"uuid"`
	// Absent when the version has no implementation.
	Implementation ScorerNewResponseImplementation `json:"implementation"`
	// The version's review with the highest commit_id, which is its review state.
	// Absent when the version has no reviews.
	LatestReview ScorerNewResponseLatestReview `json:"latest_review"`
	JSON         scorerNewResponseJSON         `json:"-"`
}

// scorerNewResponseJSON contains the JSON metadata for the struct
// [ScorerNewResponse]
type scorerNewResponseJSON struct {
	AllowedTargetKinds apijson.Field
	Description        apijson.Field
	HigherIsBetter     apijson.Field
	Name               apijson.Field
	Namespace          apijson.Field
	ScopeRef           apijson.Field
	ScorerID           apijson.Field
	ValueType          apijson.Field
	VersionID          apijson.Field
	Implementation     apijson.Field
	LatestReview       apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *ScorerNewResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseJSON) RawJSON() string {
	return r.raw
}

type ScorerNewResponseAllowedTargetKind string

const (
	ScorerNewResponseAllowedTargetKindCase       ScorerNewResponseAllowedTargetKind = "case"
	ScorerNewResponseAllowedTargetKindComparison ScorerNewResponseAllowedTargetKind = "comparison"
	ScorerNewResponseAllowedTargetKindTrajectory ScorerNewResponseAllowedTargetKind = "trajectory"
)

func (r ScorerNewResponseAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerNewResponseAllowedTargetKindCase,
		ScorerNewResponseAllowedTargetKindComparison,
		ScorerNewResponseAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type ScorerNewResponseNamespace string

const (
	ScorerNewResponseNamespaceWandb ScorerNewResponseNamespace = "wandb"
)

func (r ScorerNewResponseNamespace) IsKnown() bool {
	switch r {
	case ScorerNewResponseNamespaceWandb:
		return true
	}
	return false
}

type ScorerNewResponseValueType string

const (
	ScorerNewResponseValueTypeNull    ScorerNewResponseValueType = "null"
	ScorerNewResponseValueTypeBoolean ScorerNewResponseValueType = "boolean"
	ScorerNewResponseValueTypeInteger ScorerNewResponseValueType = "integer"
	ScorerNewResponseValueTypeNumber  ScorerNewResponseValueType = "number"
	ScorerNewResponseValueTypeString  ScorerNewResponseValueType = "string"
	ScorerNewResponseValueTypeJson    ScorerNewResponseValueType = "json"
)

func (r ScorerNewResponseValueType) IsKnown() bool {
	switch r {
	case ScorerNewResponseValueTypeNull,
		ScorerNewResponseValueTypeBoolean,
		ScorerNewResponseValueTypeInteger,
		ScorerNewResponseValueTypeNumber,
		ScorerNewResponseValueTypeString,
		ScorerNewResponseValueTypeJson:
		return true
	}
	return false
}

// Absent when the version has no implementation.
type ScorerNewResponseImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind ScorerNewResponseImplementationKind `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes map[string]interface{} `json:"attributes"`
	// Source of a function scorer.
	Code ScorerNewResponseImplementationCode `json:"code"`
	// Name to show for this implementation.
	DisplayName string `json:"display_name"`
	// Remote scorer service.
	Endpoint ScorerNewResponseImplementationEndpoint `json:"endpoint"`
	// Model that a judge prompts.
	Model ScorerNewResponseImplementationModel `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters map[string]interface{} `json:"parameters"`
	// Prompt that a judge sends.
	Prompt ScorerNewResponseImplementationPrompt `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision string                              `json:"revision"`
	JSON     scorerNewResponseImplementationJSON `json:"-"`
}

// scorerNewResponseImplementationJSON contains the JSON metadata for the struct
// [ScorerNewResponseImplementation]
type scorerNewResponseImplementationJSON struct {
	Kind        apijson.Field
	Attributes  apijson.Field
	Code        apijson.Field
	DisplayName apijson.Field
	Endpoint    apijson.Field
	Model       apijson.Field
	Parameters  apijson.Field
	Prompt      apijson.Field
	Revision    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseImplementation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseImplementationJSON) RawJSON() string {
	return r.raw
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerNewResponseImplementationKind string

const (
	ScorerNewResponseImplementationKindLlmJudge ScorerNewResponseImplementationKind = "llm_judge"
	ScorerNewResponseImplementationKindCode     ScorerNewResponseImplementationKind = "code"
	ScorerNewResponseImplementationKindEndpoint ScorerNewResponseImplementationKind = "endpoint"
	ScorerNewResponseImplementationKindHuman    ScorerNewResponseImplementationKind = "human"
	ScorerNewResponseImplementationKindOther    ScorerNewResponseImplementationKind = "other"
)

func (r ScorerNewResponseImplementationKind) IsKnown() bool {
	switch r {
	case ScorerNewResponseImplementationKindLlmJudge,
		ScorerNewResponseImplementationKindCode,
		ScorerNewResponseImplementationKindEndpoint,
		ScorerNewResponseImplementationKindHuman,
		ScorerNewResponseImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerNewResponseImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri string `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref  string                                  `json:"ref"`
	JSON scorerNewResponseImplementationCodeJSON `json:"-"`
}

// scorerNewResponseImplementationCodeJSON contains the JSON metadata for the
// struct [ScorerNewResponseImplementationCode]
type scorerNewResponseImplementationCodeJSON struct {
	Uri         apijson.Field
	Ref         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseImplementationCode) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseImplementationCodeJSON) RawJSON() string {
	return r.raw
}

// Remote scorer service.
type ScorerNewResponseImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri  string                                      `json:"uri" api:"required"`
	JSON scorerNewResponseImplementationEndpointJSON `json:"-"`
}

// scorerNewResponseImplementationEndpointJSON contains the JSON metadata for the
// struct [ScorerNewResponseImplementationEndpoint]
type scorerNewResponseImplementationEndpointJSON struct {
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseImplementationEndpoint) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseImplementationEndpointJSON) RawJSON() string {
	return r.raw
}

// Model that a judge prompts.
type ScorerNewResponseImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name string `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider string                                   `json:"provider"`
	JSON     scorerNewResponseImplementationModelJSON `json:"-"`
}

// scorerNewResponseImplementationModelJSON contains the JSON metadata for the
// struct [ScorerNewResponseImplementationModel]
type scorerNewResponseImplementationModelJSON struct {
	Name        apijson.Field
	Provider    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseImplementationModel) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseImplementationModelJSON) RawJSON() string {
	return r.raw
}

// Prompt that a judge sends.
type ScorerNewResponseImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest string `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text string `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri  string                                    `json:"uri"`
	JSON scorerNewResponseImplementationPromptJSON `json:"-"`
}

// scorerNewResponseImplementationPromptJSON contains the JSON metadata for the
// struct [ScorerNewResponseImplementationPrompt]
type scorerNewResponseImplementationPromptJSON struct {
	Digest      apijson.Field
	Text        apijson.Field
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseImplementationPrompt) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseImplementationPromptJSON) RawJSON() string {
	return r.raw
}

// The version's review with the highest commit_id, which is its review state.
// Absent when the version has no reviews.
type ScorerNewResponseLatestReview struct {
	// Publication commit that recorded the review. A higher commit is a later review.
	CommitID  int64                                 `json:"commit_id"  api:"required"`
	CreatedAt time.Time                             `json:"created_at" api:"required" format:"date-time"`
	Decision  ScorerNewResponseLatestReviewDecision `json:"decision"   api:"required"`
	ReviewID  string                                `json:"review_id"  api:"required" format:"uuid"`
	JSON      scorerNewResponseLatestReviewJSON     `json:"-"`
}

// scorerNewResponseLatestReviewJSON contains the JSON metadata for the struct
// [ScorerNewResponseLatestReview]
type scorerNewResponseLatestReviewJSON struct {
	CommitID    apijson.Field
	CreatedAt   apijson.Field
	Decision    apijson.Field
	ReviewID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerNewResponseLatestReview) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerNewResponseLatestReviewJSON) RawJSON() string {
	return r.raw
}

type ScorerNewResponseLatestReviewDecision string

const (
	ScorerNewResponseLatestReviewDecisionApproved ScorerNewResponseLatestReviewDecision = "approved"
	ScorerNewResponseLatestReviewDecisionRejected ScorerNewResponseLatestReviewDecision = "rejected"
)

func (r ScorerNewResponseLatestReviewDecision) IsKnown() bool {
	switch r {
	case ScorerNewResponseLatestReviewDecisionApproved, ScorerNewResponseLatestReviewDecisionRejected:
		return true
	}
	return false
}

type ScorerListResponse struct {
	Results    []ScorerListResponseResult `json:"results"     api:"required"`
	NextCursor string                     `json:"next_cursor"`
	JSON       scorerListResponseJSON     `json:"-"`
}

// scorerListResponseJSON contains the JSON metadata for the struct
// [ScorerListResponse]
type scorerListResponseJSON struct {
	Results     apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerListResponseJSON) RawJSON() string {
	return r.raw
}

type ScorerListResponseResult struct {
	CreatedAt time.Time `json:"created_at" api:"required" format:"date-time"`
	// Namespace that assigned the scope reference.
	Namespace ScorerListResponseResultsNamespace `json:"namespace" api:"required"`
	ScopeRef  string                             `json:"scope_ref" api:"required"`
	ScorerID  string                             `json:"scorer_id" api:"required" format:"uuid"`
	JSON      scorerListResponseResultJSON       `json:"-"`
}

// scorerListResponseResultJSON contains the JSON metadata for the struct
// [ScorerListResponseResult]
type scorerListResponseResultJSON struct {
	CreatedAt   apijson.Field
	Namespace   apijson.Field
	ScopeRef    apijson.Field
	ScorerID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerListResponseResult) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerListResponseResultJSON) RawJSON() string {
	return r.raw
}

// Namespace that assigned the scope reference.
type ScorerListResponseResultsNamespace string

const (
	ScorerListResponseResultsNamespaceWandb ScorerListResponseResultsNamespace = "wandb"
)

func (r ScorerListResponseResultsNamespace) IsKnown() bool {
	switch r {
	case ScorerListResponseResultsNamespaceWandb:
		return true
	}
	return false
}

type ScorerGetResponse struct {
	CreatedAt time.Time `json:"created_at" api:"required" format:"date-time"`
	// Namespace that assigned the scope reference.
	Namespace ScorerGetResponseNamespace `json:"namespace" api:"required"`
	ScopeRef  string                     `json:"scope_ref" api:"required"`
	ScorerID  string                     `json:"scorer_id" api:"required" format:"uuid"`
	JSON      scorerGetResponseJSON      `json:"-"`
}

// scorerGetResponseJSON contains the JSON metadata for the struct
// [ScorerGetResponse]
type scorerGetResponseJSON struct {
	CreatedAt   apijson.Field
	Namespace   apijson.Field
	ScopeRef    apijson.Field
	ScorerID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerGetResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerGetResponseJSON) RawJSON() string {
	return r.raw
}

// Namespace that assigned the scope reference.
type ScorerGetResponseNamespace string

const (
	ScorerGetResponseNamespaceWandb ScorerGetResponseNamespace = "wandb"
)

func (r ScorerGetResponseNamespace) IsKnown() bool {
	switch r {
	case ScorerGetResponseNamespaceWandb:
		return true
	}
	return false
}

type ScorerNewParams struct {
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
	// Kinds of resource this scorer version can score: individual cases, comparisons,
	// or trajectories.
	AllowedTargetKinds param.Field[[]ScorerNewParamsAllowedTargetKind] `json:"allowed_target_kinds" api:"required"`
	// Name of this scoring specification, such as accuracy or relevance. Leading and
	// trailing whitespace are not allowed.
	Name param.Field[string] `json:"name" api:"required"`
	// JSON type that every score recorded with this scorer version must use.
	ValueType param.Field[ScorerNewParamsValueType] `json:"value_type" api:"required"`
	// Human-readable explanation of what this scorer version measures.
	Description param.Field[string] `json:"description"`
	// Whether higher scores are better. Only boolean, integer, and number scorers
	// accept it. For a boolean scorer, true counts as higher than false.
	HigherIsBetter param.Field[bool] `json:"higher_is_better"`
	// What produces this scorer version's scores, such as a prompted model or a
	// function. The service stores it and never runs it or fetches its URIs. At most
	// 16 KiB after normalization for storage.
	Implementation param.Field[ScorerNewParamsImplementation] `json:"implementation"`
}

func (r ScorerNewParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type ScorerNewParamsAllowedTargetKind string

const (
	ScorerNewParamsAllowedTargetKindCase       ScorerNewParamsAllowedTargetKind = "case"
	ScorerNewParamsAllowedTargetKindComparison ScorerNewParamsAllowedTargetKind = "comparison"
	ScorerNewParamsAllowedTargetKindTrajectory ScorerNewParamsAllowedTargetKind = "trajectory"
)

func (r ScorerNewParamsAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerNewParamsAllowedTargetKindCase,
		ScorerNewParamsAllowedTargetKindComparison,
		ScorerNewParamsAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// JSON type that every score recorded with this scorer version must use.
type ScorerNewParamsValueType string

const (
	ScorerNewParamsValueTypeNull    ScorerNewParamsValueType = "null"
	ScorerNewParamsValueTypeBoolean ScorerNewParamsValueType = "boolean"
	ScorerNewParamsValueTypeInteger ScorerNewParamsValueType = "integer"
	ScorerNewParamsValueTypeNumber  ScorerNewParamsValueType = "number"
	ScorerNewParamsValueTypeString  ScorerNewParamsValueType = "string"
	ScorerNewParamsValueTypeJson    ScorerNewParamsValueType = "json"
)

func (r ScorerNewParamsValueType) IsKnown() bool {
	switch r {
	case ScorerNewParamsValueTypeNull,
		ScorerNewParamsValueTypeBoolean,
		ScorerNewParamsValueTypeInteger,
		ScorerNewParamsValueTypeNumber,
		ScorerNewParamsValueTypeString,
		ScorerNewParamsValueTypeJson:
		return true
	}
	return false
}

// What produces this scorer version's scores, such as a prompted model or a
// function. The service stores it and never runs it or fetches its URIs. At most
// 16 KiB after normalization for storage.
type ScorerNewParamsImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind param.Field[ScorerNewParamsImplementationKind] `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes param.Field[map[string]interface{}] `json:"attributes"`
	// Source of a function scorer.
	Code param.Field[ScorerNewParamsImplementationCode] `json:"code"`
	// Name to show for this implementation.
	DisplayName param.Field[string] `json:"display_name"`
	// Remote scorer service.
	Endpoint param.Field[ScorerNewParamsImplementationEndpoint] `json:"endpoint"`
	// Model that a judge prompts.
	Model param.Field[ScorerNewParamsImplementationModel] `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters param.Field[map[string]interface{}] `json:"parameters"`
	// Prompt that a judge sends.
	Prompt param.Field[ScorerNewParamsImplementationPrompt] `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision param.Field[string] `json:"revision"`
}

func (r ScorerNewParamsImplementation) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerNewParamsImplementationKind string

const (
	ScorerNewParamsImplementationKindLlmJudge ScorerNewParamsImplementationKind = "llm_judge"
	ScorerNewParamsImplementationKindCode     ScorerNewParamsImplementationKind = "code"
	ScorerNewParamsImplementationKindEndpoint ScorerNewParamsImplementationKind = "endpoint"
	ScorerNewParamsImplementationKindHuman    ScorerNewParamsImplementationKind = "human"
	ScorerNewParamsImplementationKindOther    ScorerNewParamsImplementationKind = "other"
)

func (r ScorerNewParamsImplementationKind) IsKnown() bool {
	switch r {
	case ScorerNewParamsImplementationKindLlmJudge,
		ScorerNewParamsImplementationKindCode,
		ScorerNewParamsImplementationKindEndpoint,
		ScorerNewParamsImplementationKindHuman,
		ScorerNewParamsImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerNewParamsImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri param.Field[string] `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref param.Field[string] `json:"ref"`
}

func (r ScorerNewParamsImplementationCode) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Remote scorer service.
type ScorerNewParamsImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri param.Field[string] `json:"uri" api:"required"`
}

func (r ScorerNewParamsImplementationEndpoint) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Model that a judge prompts.
type ScorerNewParamsImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name param.Field[string] `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider param.Field[string] `json:"provider"`
}

func (r ScorerNewParamsImplementationModel) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Prompt that a judge sends.
type ScorerNewParamsImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest param.Field[string] `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text param.Field[string] `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri param.Field[string] `json:"uri"`
}

func (r ScorerNewParamsImplementationPrompt) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type ScorerListParams struct {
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

// URLQuery serializes [ScorerListParams]'s query parameters as `url.Values`.
func (r ScorerListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

type ScorerDeleteParams struct {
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

type ScorerGetParams struct {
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
