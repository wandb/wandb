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

// ScorerVersionService contains methods and other services that help with
// interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewScorerVersionService] method instead.
type ScorerVersionService struct {
	Options []option.RequestOption
}

// NewScorerVersionService generates a new service that applies the given options
// to each request. These options are applied after the parent client's options (if
// there is one), and before any request-specific options.
func NewScorerVersionService(opts ...option.RequestOption) (r *ScorerVersionService) {
	r = &ScorerVersionService{}
	r.Options = opts
	return
}

// Creates an immutable specification under an existing scorer, with its own name,
// score value type, allowed target kinds, and optional description and
// implementation. Existing versions and their scores remain unchanged.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *ScorerVersionService) New(
	ctx context.Context,
	scorerID string,
	params ScorerVersionNewParams,
	opts ...option.RequestOption,
) (res *ScorerVersionNewResponse, err error) {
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
	if scorerID == "" {
		err = errors.New("missing required scorer_id parameter")
		return nil, err
	}
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers/%s/versions", params.Namespace, params.ScopeID, scorerID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

// Pages a scorer's immutable versions in ID order, each including `latest_review`
// when reviewed. An absent or deleted scorer returns 404.
func (r *ScorerVersionService) List(
	ctx context.Context,
	scorerID string,
	params ScorerVersionListParams,
	opts ...option.RequestOption,
) (res *ScorerVersionListResponse, err error) {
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
	if scorerID == "" {
		err = errors.New("missing required scorer_id parameter")
		return nil, err
	}
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/scorers/%s/versions", params.Namespace, params.ScopeID, scorerID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Returns one immutable scorer specification, including its name, score value
// type, `higher_is_better` direction, allowed target kinds, implementation, and
// `latest_review`.
func (r *ScorerVersionService) Get(
	ctx context.Context,
	scorerID string,
	scorerVersionID string,
	query ScorerVersionGetParams,
	opts ...option.RequestOption,
) (res *ScorerVersionGetResponse, err error) {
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
	if scorerVersionID == "" {
		err = errors.New("missing required scorer_version_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/scorers/%s/versions/%s",
		query.Namespace,
		query.ScopeID,
		scorerID,
		scorerVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, nil, &res, opts...)
	return res, err
}

type ScorerVersionNewResponse struct {
	AllowedTargetKinds []ScorerVersionNewResponseAllowedTargetKind `json:"allowed_target_kinds" api:"required"`
	Description        string                                      `json:"description"          api:"required,nullable"`
	// Whether higher scores are better. Null when the scorer version does not set it,
	// so its scores have no direction.
	HigherIsBetter bool   `json:"higher_is_better" api:"required,nullable"`
	Name           string `json:"name"             api:"required"`
	// Namespace that assigned the scope reference.
	Namespace ScorerVersionNewResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                            `json:"scope_ref"  api:"required"`
	ScorerID  string                            `json:"scorer_id"  api:"required" format:"uuid"`
	ValueType ScorerVersionNewResponseValueType `json:"value_type" api:"required"`
	VersionID string                            `json:"version_id" api:"required" format:"uuid"`
	// Absent when the version has no implementation.
	Implementation ScorerVersionNewResponseImplementation `json:"implementation"`
	// The version's review with the highest commit_id, which is its review state.
	// Absent when the version has no reviews.
	LatestReview ScorerVersionNewResponseLatestReview `json:"latest_review"`
	JSON         scorerVersionNewResponseJSON         `json:"-"`
}

// scorerVersionNewResponseJSON contains the JSON metadata for the struct
// [ScorerVersionNewResponse]
type scorerVersionNewResponseJSON struct {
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

func (r *ScorerVersionNewResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionNewResponseAllowedTargetKind string

const (
	ScorerVersionNewResponseAllowedTargetKindCase       ScorerVersionNewResponseAllowedTargetKind = "case"
	ScorerVersionNewResponseAllowedTargetKindComparison ScorerVersionNewResponseAllowedTargetKind = "comparison"
	ScorerVersionNewResponseAllowedTargetKindTrajectory ScorerVersionNewResponseAllowedTargetKind = "trajectory"
)

func (r ScorerVersionNewResponseAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerVersionNewResponseAllowedTargetKindCase,
		ScorerVersionNewResponseAllowedTargetKindComparison,
		ScorerVersionNewResponseAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type ScorerVersionNewResponseNamespace string

const (
	ScorerVersionNewResponseNamespaceWandb ScorerVersionNewResponseNamespace = "wandb"
)

func (r ScorerVersionNewResponseNamespace) IsKnown() bool {
	switch r {
	case ScorerVersionNewResponseNamespaceWandb:
		return true
	}
	return false
}

type ScorerVersionNewResponseValueType string

const (
	ScorerVersionNewResponseValueTypeNull    ScorerVersionNewResponseValueType = "null"
	ScorerVersionNewResponseValueTypeBoolean ScorerVersionNewResponseValueType = "boolean"
	ScorerVersionNewResponseValueTypeInteger ScorerVersionNewResponseValueType = "integer"
	ScorerVersionNewResponseValueTypeNumber  ScorerVersionNewResponseValueType = "number"
	ScorerVersionNewResponseValueTypeString  ScorerVersionNewResponseValueType = "string"
	ScorerVersionNewResponseValueTypeJson    ScorerVersionNewResponseValueType = "json"
)

func (r ScorerVersionNewResponseValueType) IsKnown() bool {
	switch r {
	case ScorerVersionNewResponseValueTypeNull,
		ScorerVersionNewResponseValueTypeBoolean,
		ScorerVersionNewResponseValueTypeInteger,
		ScorerVersionNewResponseValueTypeNumber,
		ScorerVersionNewResponseValueTypeString,
		ScorerVersionNewResponseValueTypeJson:
		return true
	}
	return false
}

// Absent when the version has no implementation.
type ScorerVersionNewResponseImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind ScorerVersionNewResponseImplementationKind `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes map[string]interface{} `json:"attributes"`
	// Source of a function scorer.
	Code ScorerVersionNewResponseImplementationCode `json:"code"`
	// Name to show for this implementation.
	DisplayName string `json:"display_name"`
	// Remote scorer service.
	Endpoint ScorerVersionNewResponseImplementationEndpoint `json:"endpoint"`
	// Model that a judge prompts.
	Model ScorerVersionNewResponseImplementationModel `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters map[string]interface{} `json:"parameters"`
	// Prompt that a judge sends.
	Prompt ScorerVersionNewResponseImplementationPrompt `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision string                                     `json:"revision"`
	JSON     scorerVersionNewResponseImplementationJSON `json:"-"`
}

// scorerVersionNewResponseImplementationJSON contains the JSON metadata for the
// struct [ScorerVersionNewResponseImplementation]
type scorerVersionNewResponseImplementationJSON struct {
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

func (r *ScorerVersionNewResponseImplementation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseImplementationJSON) RawJSON() string {
	return r.raw
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerVersionNewResponseImplementationKind string

const (
	ScorerVersionNewResponseImplementationKindLlmJudge ScorerVersionNewResponseImplementationKind = "llm_judge"
	ScorerVersionNewResponseImplementationKindCode     ScorerVersionNewResponseImplementationKind = "code"
	ScorerVersionNewResponseImplementationKindEndpoint ScorerVersionNewResponseImplementationKind = "endpoint"
	ScorerVersionNewResponseImplementationKindHuman    ScorerVersionNewResponseImplementationKind = "human"
	ScorerVersionNewResponseImplementationKindOther    ScorerVersionNewResponseImplementationKind = "other"
)

func (r ScorerVersionNewResponseImplementationKind) IsKnown() bool {
	switch r {
	case ScorerVersionNewResponseImplementationKindLlmJudge,
		ScorerVersionNewResponseImplementationKindCode,
		ScorerVersionNewResponseImplementationKindEndpoint,
		ScorerVersionNewResponseImplementationKindHuman,
		ScorerVersionNewResponseImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerVersionNewResponseImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri string `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref  string                                         `json:"ref"`
	JSON scorerVersionNewResponseImplementationCodeJSON `json:"-"`
}

// scorerVersionNewResponseImplementationCodeJSON contains the JSON metadata for
// the struct [ScorerVersionNewResponseImplementationCode]
type scorerVersionNewResponseImplementationCodeJSON struct {
	Uri         apijson.Field
	Ref         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionNewResponseImplementationCode) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseImplementationCodeJSON) RawJSON() string {
	return r.raw
}

// Remote scorer service.
type ScorerVersionNewResponseImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri  string                                             `json:"uri" api:"required"`
	JSON scorerVersionNewResponseImplementationEndpointJSON `json:"-"`
}

// scorerVersionNewResponseImplementationEndpointJSON contains the JSON metadata
// for the struct [ScorerVersionNewResponseImplementationEndpoint]
type scorerVersionNewResponseImplementationEndpointJSON struct {
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionNewResponseImplementationEndpoint) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseImplementationEndpointJSON) RawJSON() string {
	return r.raw
}

// Model that a judge prompts.
type ScorerVersionNewResponseImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name string `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider string                                          `json:"provider"`
	JSON     scorerVersionNewResponseImplementationModelJSON `json:"-"`
}

// scorerVersionNewResponseImplementationModelJSON contains the JSON metadata for
// the struct [ScorerVersionNewResponseImplementationModel]
type scorerVersionNewResponseImplementationModelJSON struct {
	Name        apijson.Field
	Provider    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionNewResponseImplementationModel) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseImplementationModelJSON) RawJSON() string {
	return r.raw
}

// Prompt that a judge sends.
type ScorerVersionNewResponseImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest string `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text string `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri  string                                           `json:"uri"`
	JSON scorerVersionNewResponseImplementationPromptJSON `json:"-"`
}

// scorerVersionNewResponseImplementationPromptJSON contains the JSON metadata for
// the struct [ScorerVersionNewResponseImplementationPrompt]
type scorerVersionNewResponseImplementationPromptJSON struct {
	Digest      apijson.Field
	Text        apijson.Field
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionNewResponseImplementationPrompt) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseImplementationPromptJSON) RawJSON() string {
	return r.raw
}

// The version's review with the highest commit_id, which is its review state.
// Absent when the version has no reviews.
type ScorerVersionNewResponseLatestReview struct {
	// Publication commit that recorded the review. A higher commit is a later review.
	CommitID  int64                                        `json:"commit_id"  api:"required"`
	CreatedAt time.Time                                    `json:"created_at" api:"required" format:"date-time"`
	Decision  ScorerVersionNewResponseLatestReviewDecision `json:"decision"   api:"required"`
	ReviewID  string                                       `json:"review_id"  api:"required" format:"uuid"`
	JSON      scorerVersionNewResponseLatestReviewJSON     `json:"-"`
}

// scorerVersionNewResponseLatestReviewJSON contains the JSON metadata for the
// struct [ScorerVersionNewResponseLatestReview]
type scorerVersionNewResponseLatestReviewJSON struct {
	CommitID    apijson.Field
	CreatedAt   apijson.Field
	Decision    apijson.Field
	ReviewID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionNewResponseLatestReview) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionNewResponseLatestReviewJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionNewResponseLatestReviewDecision string

const (
	ScorerVersionNewResponseLatestReviewDecisionApproved ScorerVersionNewResponseLatestReviewDecision = "approved"
	ScorerVersionNewResponseLatestReviewDecisionRejected ScorerVersionNewResponseLatestReviewDecision = "rejected"
)

func (r ScorerVersionNewResponseLatestReviewDecision) IsKnown() bool {
	switch r {
	case ScorerVersionNewResponseLatestReviewDecisionApproved, ScorerVersionNewResponseLatestReviewDecisionRejected:
		return true
	}
	return false
}

type ScorerVersionListResponse struct {
	Results    []ScorerVersionListResponseResult `json:"results"     api:"required"`
	NextCursor string                            `json:"next_cursor"`
	JSON       scorerVersionListResponseJSON     `json:"-"`
}

// scorerVersionListResponseJSON contains the JSON metadata for the struct
// [ScorerVersionListResponse]
type scorerVersionListResponseJSON struct {
	Results     apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionListResponseResult struct {
	AllowedTargetKinds []ScorerVersionListResponseResultsAllowedTargetKind `json:"allowed_target_kinds" api:"required"`
	Description        string                                              `json:"description"          api:"required,nullable"`
	// Whether higher scores are better. Null when the scorer version does not set it,
	// so its scores have no direction.
	HigherIsBetter bool   `json:"higher_is_better" api:"required,nullable"`
	Name           string `json:"name"             api:"required"`
	// Namespace that assigned the scope reference.
	Namespace ScorerVersionListResponseResultsNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                                    `json:"scope_ref"  api:"required"`
	ScorerID  string                                    `json:"scorer_id"  api:"required" format:"uuid"`
	ValueType ScorerVersionListResponseResultsValueType `json:"value_type" api:"required"`
	VersionID string                                    `json:"version_id" api:"required" format:"uuid"`
	// Absent when the version has no implementation.
	Implementation ScorerVersionListResponseResultsImplementation `json:"implementation"`
	// The version's review with the highest commit_id, which is its review state.
	// Absent when the version has no reviews.
	LatestReview ScorerVersionListResponseResultsLatestReview `json:"latest_review"`
	JSON         scorerVersionListResponseResultJSON          `json:"-"`
}

// scorerVersionListResponseResultJSON contains the JSON metadata for the struct
// [ScorerVersionListResponseResult]
type scorerVersionListResponseResultJSON struct {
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

func (r *ScorerVersionListResponseResult) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionListResponseResultsAllowedTargetKind string

const (
	ScorerVersionListResponseResultsAllowedTargetKindCase       ScorerVersionListResponseResultsAllowedTargetKind = "case"
	ScorerVersionListResponseResultsAllowedTargetKindComparison ScorerVersionListResponseResultsAllowedTargetKind = "comparison"
	ScorerVersionListResponseResultsAllowedTargetKindTrajectory ScorerVersionListResponseResultsAllowedTargetKind = "trajectory"
)

func (r ScorerVersionListResponseResultsAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerVersionListResponseResultsAllowedTargetKindCase,
		ScorerVersionListResponseResultsAllowedTargetKindComparison,
		ScorerVersionListResponseResultsAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type ScorerVersionListResponseResultsNamespace string

const (
	ScorerVersionListResponseResultsNamespaceWandb ScorerVersionListResponseResultsNamespace = "wandb"
)

func (r ScorerVersionListResponseResultsNamespace) IsKnown() bool {
	switch r {
	case ScorerVersionListResponseResultsNamespaceWandb:
		return true
	}
	return false
}

type ScorerVersionListResponseResultsValueType string

const (
	ScorerVersionListResponseResultsValueTypeNull    ScorerVersionListResponseResultsValueType = "null"
	ScorerVersionListResponseResultsValueTypeBoolean ScorerVersionListResponseResultsValueType = "boolean"
	ScorerVersionListResponseResultsValueTypeInteger ScorerVersionListResponseResultsValueType = "integer"
	ScorerVersionListResponseResultsValueTypeNumber  ScorerVersionListResponseResultsValueType = "number"
	ScorerVersionListResponseResultsValueTypeString  ScorerVersionListResponseResultsValueType = "string"
	ScorerVersionListResponseResultsValueTypeJson    ScorerVersionListResponseResultsValueType = "json"
)

func (r ScorerVersionListResponseResultsValueType) IsKnown() bool {
	switch r {
	case ScorerVersionListResponseResultsValueTypeNull,
		ScorerVersionListResponseResultsValueTypeBoolean,
		ScorerVersionListResponseResultsValueTypeInteger,
		ScorerVersionListResponseResultsValueTypeNumber,
		ScorerVersionListResponseResultsValueTypeString,
		ScorerVersionListResponseResultsValueTypeJson:
		return true
	}
	return false
}

// Absent when the version has no implementation.
type ScorerVersionListResponseResultsImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind ScorerVersionListResponseResultsImplementationKind `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes map[string]interface{} `json:"attributes"`
	// Source of a function scorer.
	Code ScorerVersionListResponseResultsImplementationCode `json:"code"`
	// Name to show for this implementation.
	DisplayName string `json:"display_name"`
	// Remote scorer service.
	Endpoint ScorerVersionListResponseResultsImplementationEndpoint `json:"endpoint"`
	// Model that a judge prompts.
	Model ScorerVersionListResponseResultsImplementationModel `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters map[string]interface{} `json:"parameters"`
	// Prompt that a judge sends.
	Prompt ScorerVersionListResponseResultsImplementationPrompt `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision string                                             `json:"revision"`
	JSON     scorerVersionListResponseResultsImplementationJSON `json:"-"`
}

// scorerVersionListResponseResultsImplementationJSON contains the JSON metadata
// for the struct [ScorerVersionListResponseResultsImplementation]
type scorerVersionListResponseResultsImplementationJSON struct {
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

func (r *ScorerVersionListResponseResultsImplementation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsImplementationJSON) RawJSON() string {
	return r.raw
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerVersionListResponseResultsImplementationKind string

const (
	ScorerVersionListResponseResultsImplementationKindLlmJudge ScorerVersionListResponseResultsImplementationKind = "llm_judge"
	ScorerVersionListResponseResultsImplementationKindCode     ScorerVersionListResponseResultsImplementationKind = "code"
	ScorerVersionListResponseResultsImplementationKindEndpoint ScorerVersionListResponseResultsImplementationKind = "endpoint"
	ScorerVersionListResponseResultsImplementationKindHuman    ScorerVersionListResponseResultsImplementationKind = "human"
	ScorerVersionListResponseResultsImplementationKindOther    ScorerVersionListResponseResultsImplementationKind = "other"
)

func (r ScorerVersionListResponseResultsImplementationKind) IsKnown() bool {
	switch r {
	case ScorerVersionListResponseResultsImplementationKindLlmJudge,
		ScorerVersionListResponseResultsImplementationKindCode,
		ScorerVersionListResponseResultsImplementationKindEndpoint,
		ScorerVersionListResponseResultsImplementationKindHuman,
		ScorerVersionListResponseResultsImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerVersionListResponseResultsImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri string `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref  string                                                 `json:"ref"`
	JSON scorerVersionListResponseResultsImplementationCodeJSON `json:"-"`
}

// scorerVersionListResponseResultsImplementationCodeJSON contains the JSON
// metadata for the struct [ScorerVersionListResponseResultsImplementationCode]
type scorerVersionListResponseResultsImplementationCodeJSON struct {
	Uri         apijson.Field
	Ref         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponseResultsImplementationCode) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsImplementationCodeJSON) RawJSON() string {
	return r.raw
}

// Remote scorer service.
type ScorerVersionListResponseResultsImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri  string                                                     `json:"uri" api:"required"`
	JSON scorerVersionListResponseResultsImplementationEndpointJSON `json:"-"`
}

// scorerVersionListResponseResultsImplementationEndpointJSON contains the JSON
// metadata for the struct [ScorerVersionListResponseResultsImplementationEndpoint]
type scorerVersionListResponseResultsImplementationEndpointJSON struct {
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponseResultsImplementationEndpoint) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsImplementationEndpointJSON) RawJSON() string {
	return r.raw
}

// Model that a judge prompts.
type ScorerVersionListResponseResultsImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name string `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider string                                                  `json:"provider"`
	JSON     scorerVersionListResponseResultsImplementationModelJSON `json:"-"`
}

// scorerVersionListResponseResultsImplementationModelJSON contains the JSON
// metadata for the struct [ScorerVersionListResponseResultsImplementationModel]
type scorerVersionListResponseResultsImplementationModelJSON struct {
	Name        apijson.Field
	Provider    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponseResultsImplementationModel) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsImplementationModelJSON) RawJSON() string {
	return r.raw
}

// Prompt that a judge sends.
type ScorerVersionListResponseResultsImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest string `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text string `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri  string                                                   `json:"uri"`
	JSON scorerVersionListResponseResultsImplementationPromptJSON `json:"-"`
}

// scorerVersionListResponseResultsImplementationPromptJSON contains the JSON
// metadata for the struct [ScorerVersionListResponseResultsImplementationPrompt]
type scorerVersionListResponseResultsImplementationPromptJSON struct {
	Digest      apijson.Field
	Text        apijson.Field
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponseResultsImplementationPrompt) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsImplementationPromptJSON) RawJSON() string {
	return r.raw
}

// The version's review with the highest commit_id, which is its review state.
// Absent when the version has no reviews.
type ScorerVersionListResponseResultsLatestReview struct {
	// Publication commit that recorded the review. A higher commit is a later review.
	CommitID  int64                                                `json:"commit_id"  api:"required"`
	CreatedAt time.Time                                            `json:"created_at" api:"required" format:"date-time"`
	Decision  ScorerVersionListResponseResultsLatestReviewDecision `json:"decision"   api:"required"`
	ReviewID  string                                               `json:"review_id"  api:"required" format:"uuid"`
	JSON      scorerVersionListResponseResultsLatestReviewJSON     `json:"-"`
}

// scorerVersionListResponseResultsLatestReviewJSON contains the JSON metadata for
// the struct [ScorerVersionListResponseResultsLatestReview]
type scorerVersionListResponseResultsLatestReviewJSON struct {
	CommitID    apijson.Field
	CreatedAt   apijson.Field
	Decision    apijson.Field
	ReviewID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionListResponseResultsLatestReview) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionListResponseResultsLatestReviewJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionListResponseResultsLatestReviewDecision string

const (
	ScorerVersionListResponseResultsLatestReviewDecisionApproved ScorerVersionListResponseResultsLatestReviewDecision = "approved"
	ScorerVersionListResponseResultsLatestReviewDecisionRejected ScorerVersionListResponseResultsLatestReviewDecision = "rejected"
)

func (r ScorerVersionListResponseResultsLatestReviewDecision) IsKnown() bool {
	switch r {
	case ScorerVersionListResponseResultsLatestReviewDecisionApproved,
		ScorerVersionListResponseResultsLatestReviewDecisionRejected:
		return true
	}
	return false
}

type ScorerVersionGetResponse struct {
	AllowedTargetKinds []ScorerVersionGetResponseAllowedTargetKind `json:"allowed_target_kinds" api:"required"`
	Description        string                                      `json:"description"          api:"required,nullable"`
	// Whether higher scores are better. Null when the scorer version does not set it,
	// so its scores have no direction.
	HigherIsBetter bool   `json:"higher_is_better" api:"required,nullable"`
	Name           string `json:"name"             api:"required"`
	// Namespace that assigned the scope reference.
	Namespace ScorerVersionGetResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                            `json:"scope_ref"  api:"required"`
	ScorerID  string                            `json:"scorer_id"  api:"required" format:"uuid"`
	ValueType ScorerVersionGetResponseValueType `json:"value_type" api:"required"`
	VersionID string                            `json:"version_id" api:"required" format:"uuid"`
	// Absent when the version has no implementation.
	Implementation ScorerVersionGetResponseImplementation `json:"implementation"`
	// The version's review with the highest commit_id, which is its review state.
	// Absent when the version has no reviews.
	LatestReview ScorerVersionGetResponseLatestReview `json:"latest_review"`
	JSON         scorerVersionGetResponseJSON         `json:"-"`
}

// scorerVersionGetResponseJSON contains the JSON metadata for the struct
// [ScorerVersionGetResponse]
type scorerVersionGetResponseJSON struct {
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

func (r *ScorerVersionGetResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionGetResponseAllowedTargetKind string

const (
	ScorerVersionGetResponseAllowedTargetKindCase       ScorerVersionGetResponseAllowedTargetKind = "case"
	ScorerVersionGetResponseAllowedTargetKindComparison ScorerVersionGetResponseAllowedTargetKind = "comparison"
	ScorerVersionGetResponseAllowedTargetKindTrajectory ScorerVersionGetResponseAllowedTargetKind = "trajectory"
)

func (r ScorerVersionGetResponseAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerVersionGetResponseAllowedTargetKindCase,
		ScorerVersionGetResponseAllowedTargetKindComparison,
		ScorerVersionGetResponseAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type ScorerVersionGetResponseNamespace string

const (
	ScorerVersionGetResponseNamespaceWandb ScorerVersionGetResponseNamespace = "wandb"
)

func (r ScorerVersionGetResponseNamespace) IsKnown() bool {
	switch r {
	case ScorerVersionGetResponseNamespaceWandb:
		return true
	}
	return false
}

type ScorerVersionGetResponseValueType string

const (
	ScorerVersionGetResponseValueTypeNull    ScorerVersionGetResponseValueType = "null"
	ScorerVersionGetResponseValueTypeBoolean ScorerVersionGetResponseValueType = "boolean"
	ScorerVersionGetResponseValueTypeInteger ScorerVersionGetResponseValueType = "integer"
	ScorerVersionGetResponseValueTypeNumber  ScorerVersionGetResponseValueType = "number"
	ScorerVersionGetResponseValueTypeString  ScorerVersionGetResponseValueType = "string"
	ScorerVersionGetResponseValueTypeJson    ScorerVersionGetResponseValueType = "json"
)

func (r ScorerVersionGetResponseValueType) IsKnown() bool {
	switch r {
	case ScorerVersionGetResponseValueTypeNull,
		ScorerVersionGetResponseValueTypeBoolean,
		ScorerVersionGetResponseValueTypeInteger,
		ScorerVersionGetResponseValueTypeNumber,
		ScorerVersionGetResponseValueTypeString,
		ScorerVersionGetResponseValueTypeJson:
		return true
	}
	return false
}

// Absent when the version has no implementation.
type ScorerVersionGetResponseImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind ScorerVersionGetResponseImplementationKind `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes map[string]interface{} `json:"attributes"`
	// Source of a function scorer.
	Code ScorerVersionGetResponseImplementationCode `json:"code"`
	// Name to show for this implementation.
	DisplayName string `json:"display_name"`
	// Remote scorer service.
	Endpoint ScorerVersionGetResponseImplementationEndpoint `json:"endpoint"`
	// Model that a judge prompts.
	Model ScorerVersionGetResponseImplementationModel `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters map[string]interface{} `json:"parameters"`
	// Prompt that a judge sends.
	Prompt ScorerVersionGetResponseImplementationPrompt `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision string                                     `json:"revision"`
	JSON     scorerVersionGetResponseImplementationJSON `json:"-"`
}

// scorerVersionGetResponseImplementationJSON contains the JSON metadata for the
// struct [ScorerVersionGetResponseImplementation]
type scorerVersionGetResponseImplementationJSON struct {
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

func (r *ScorerVersionGetResponseImplementation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseImplementationJSON) RawJSON() string {
	return r.raw
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerVersionGetResponseImplementationKind string

const (
	ScorerVersionGetResponseImplementationKindLlmJudge ScorerVersionGetResponseImplementationKind = "llm_judge"
	ScorerVersionGetResponseImplementationKindCode     ScorerVersionGetResponseImplementationKind = "code"
	ScorerVersionGetResponseImplementationKindEndpoint ScorerVersionGetResponseImplementationKind = "endpoint"
	ScorerVersionGetResponseImplementationKindHuman    ScorerVersionGetResponseImplementationKind = "human"
	ScorerVersionGetResponseImplementationKindOther    ScorerVersionGetResponseImplementationKind = "other"
)

func (r ScorerVersionGetResponseImplementationKind) IsKnown() bool {
	switch r {
	case ScorerVersionGetResponseImplementationKindLlmJudge,
		ScorerVersionGetResponseImplementationKindCode,
		ScorerVersionGetResponseImplementationKindEndpoint,
		ScorerVersionGetResponseImplementationKindHuman,
		ScorerVersionGetResponseImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerVersionGetResponseImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri string `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref  string                                         `json:"ref"`
	JSON scorerVersionGetResponseImplementationCodeJSON `json:"-"`
}

// scorerVersionGetResponseImplementationCodeJSON contains the JSON metadata for
// the struct [ScorerVersionGetResponseImplementationCode]
type scorerVersionGetResponseImplementationCodeJSON struct {
	Uri         apijson.Field
	Ref         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionGetResponseImplementationCode) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseImplementationCodeJSON) RawJSON() string {
	return r.raw
}

// Remote scorer service.
type ScorerVersionGetResponseImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri  string                                             `json:"uri" api:"required"`
	JSON scorerVersionGetResponseImplementationEndpointJSON `json:"-"`
}

// scorerVersionGetResponseImplementationEndpointJSON contains the JSON metadata
// for the struct [ScorerVersionGetResponseImplementationEndpoint]
type scorerVersionGetResponseImplementationEndpointJSON struct {
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionGetResponseImplementationEndpoint) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseImplementationEndpointJSON) RawJSON() string {
	return r.raw
}

// Model that a judge prompts.
type ScorerVersionGetResponseImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name string `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider string                                          `json:"provider"`
	JSON     scorerVersionGetResponseImplementationModelJSON `json:"-"`
}

// scorerVersionGetResponseImplementationModelJSON contains the JSON metadata for
// the struct [ScorerVersionGetResponseImplementationModel]
type scorerVersionGetResponseImplementationModelJSON struct {
	Name        apijson.Field
	Provider    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionGetResponseImplementationModel) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseImplementationModelJSON) RawJSON() string {
	return r.raw
}

// Prompt that a judge sends.
type ScorerVersionGetResponseImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest string `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text string `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri  string                                           `json:"uri"`
	JSON scorerVersionGetResponseImplementationPromptJSON `json:"-"`
}

// scorerVersionGetResponseImplementationPromptJSON contains the JSON metadata for
// the struct [ScorerVersionGetResponseImplementationPrompt]
type scorerVersionGetResponseImplementationPromptJSON struct {
	Digest      apijson.Field
	Text        apijson.Field
	Uri         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionGetResponseImplementationPrompt) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseImplementationPromptJSON) RawJSON() string {
	return r.raw
}

// The version's review with the highest commit_id, which is its review state.
// Absent when the version has no reviews.
type ScorerVersionGetResponseLatestReview struct {
	// Publication commit that recorded the review. A higher commit is a later review.
	CommitID  int64                                        `json:"commit_id"  api:"required"`
	CreatedAt time.Time                                    `json:"created_at" api:"required" format:"date-time"`
	Decision  ScorerVersionGetResponseLatestReviewDecision `json:"decision"   api:"required"`
	ReviewID  string                                       `json:"review_id"  api:"required" format:"uuid"`
	JSON      scorerVersionGetResponseLatestReviewJSON     `json:"-"`
}

// scorerVersionGetResponseLatestReviewJSON contains the JSON metadata for the
// struct [ScorerVersionGetResponseLatestReview]
type scorerVersionGetResponseLatestReviewJSON struct {
	CommitID    apijson.Field
	CreatedAt   apijson.Field
	Decision    apijson.Field
	ReviewID    apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *ScorerVersionGetResponseLatestReview) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r scorerVersionGetResponseLatestReviewJSON) RawJSON() string {
	return r.raw
}

type ScorerVersionGetResponseLatestReviewDecision string

const (
	ScorerVersionGetResponseLatestReviewDecisionApproved ScorerVersionGetResponseLatestReviewDecision = "approved"
	ScorerVersionGetResponseLatestReviewDecisionRejected ScorerVersionGetResponseLatestReviewDecision = "rejected"
)

func (r ScorerVersionGetResponseLatestReviewDecision) IsKnown() bool {
	switch r {
	case ScorerVersionGetResponseLatestReviewDecisionApproved, ScorerVersionGetResponseLatestReviewDecisionRejected:
		return true
	}
	return false
}

type ScorerVersionNewParams struct {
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
	AllowedTargetKinds param.Field[[]ScorerVersionNewParamsAllowedTargetKind] `json:"allowed_target_kinds" api:"required"`
	// Name of this scoring specification, such as accuracy or relevance. Leading and
	// trailing whitespace are not allowed.
	Name param.Field[string] `json:"name" api:"required"`
	// JSON type that every score recorded with this scorer version must use.
	ValueType param.Field[ScorerVersionNewParamsValueType] `json:"value_type" api:"required"`
	// Human-readable explanation of what this scorer version measures.
	Description param.Field[string] `json:"description"`
	// Whether higher scores are better. Only boolean, integer, and number scorers
	// accept it. For a boolean scorer, true counts as higher than false.
	HigherIsBetter param.Field[bool] `json:"higher_is_better"`
	// What produces this scorer version's scores, such as a prompted model or a
	// function. The service stores it and never runs it or fetches its URIs. At most
	// 16 KiB after normalization for storage.
	Implementation param.Field[ScorerVersionNewParamsImplementation] `json:"implementation"`
}

func (r ScorerVersionNewParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type ScorerVersionNewParamsAllowedTargetKind string

const (
	ScorerVersionNewParamsAllowedTargetKindCase       ScorerVersionNewParamsAllowedTargetKind = "case"
	ScorerVersionNewParamsAllowedTargetKindComparison ScorerVersionNewParamsAllowedTargetKind = "comparison"
	ScorerVersionNewParamsAllowedTargetKindTrajectory ScorerVersionNewParamsAllowedTargetKind = "trajectory"
)

func (r ScorerVersionNewParamsAllowedTargetKind) IsKnown() bool {
	switch r {
	case ScorerVersionNewParamsAllowedTargetKindCase,
		ScorerVersionNewParamsAllowedTargetKindComparison,
		ScorerVersionNewParamsAllowedTargetKindTrajectory:
		return true
	}
	return false
}

// JSON type that every score recorded with this scorer version must use.
type ScorerVersionNewParamsValueType string

const (
	ScorerVersionNewParamsValueTypeNull    ScorerVersionNewParamsValueType = "null"
	ScorerVersionNewParamsValueTypeBoolean ScorerVersionNewParamsValueType = "boolean"
	ScorerVersionNewParamsValueTypeInteger ScorerVersionNewParamsValueType = "integer"
	ScorerVersionNewParamsValueTypeNumber  ScorerVersionNewParamsValueType = "number"
	ScorerVersionNewParamsValueTypeString  ScorerVersionNewParamsValueType = "string"
	ScorerVersionNewParamsValueTypeJson    ScorerVersionNewParamsValueType = "json"
)

func (r ScorerVersionNewParamsValueType) IsKnown() bool {
	switch r {
	case ScorerVersionNewParamsValueTypeNull,
		ScorerVersionNewParamsValueTypeBoolean,
		ScorerVersionNewParamsValueTypeInteger,
		ScorerVersionNewParamsValueTypeNumber,
		ScorerVersionNewParamsValueTypeString,
		ScorerVersionNewParamsValueTypeJson:
		return true
	}
	return false
}

// What produces this scorer version's scores, such as a prompted model or a
// function. The service stores it and never runs it or fetches its URIs. At most
// 16 KiB after normalization for storage.
type ScorerVersionNewParamsImplementation struct {
	// What produces the scores: a prompted model (llm_judge), a function (code), a
	// remote scorer service (endpoint), human labelers (human), or anything else
	// (other). llm_judge requires model, code requires code, and endpoint requires
	// endpoint.
	Kind param.Field[ScorerVersionNewParamsImplementationKind] `json:"kind" api:"required"`
	// Any other details. Numbers keep their exact text.
	Attributes param.Field[map[string]interface{}] `json:"attributes"`
	// Source of a function scorer.
	Code param.Field[ScorerVersionNewParamsImplementationCode] `json:"code"`
	// Name to show for this implementation.
	DisplayName param.Field[string] `json:"display_name"`
	// Remote scorer service.
	Endpoint param.Field[ScorerVersionNewParamsImplementationEndpoint] `json:"endpoint"`
	// Model that a judge prompts.
	Model param.Field[ScorerVersionNewParamsImplementationModel] `json:"model"`
	// Run settings, such as temperature or max tokens. Numbers keep their exact text.
	Parameters param.Field[map[string]interface{}] `json:"parameters"`
	// Prompt that a judge sends.
	Prompt param.Field[ScorerVersionNewParamsImplementationPrompt] `json:"prompt"`
	// The producer's own revision label, such as a git commit or a prompt revision.
	Revision param.Field[string] `json:"revision"`
}

func (r ScorerVersionNewParamsImplementation) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// What produces the scores: a prompted model (llm_judge), a function (code), a
// remote scorer service (endpoint), human labelers (human), or anything else
// (other). llm_judge requires model, code requires code, and endpoint requires
// endpoint.
type ScorerVersionNewParamsImplementationKind string

const (
	ScorerVersionNewParamsImplementationKindLlmJudge ScorerVersionNewParamsImplementationKind = "llm_judge"
	ScorerVersionNewParamsImplementationKindCode     ScorerVersionNewParamsImplementationKind = "code"
	ScorerVersionNewParamsImplementationKindEndpoint ScorerVersionNewParamsImplementationKind = "endpoint"
	ScorerVersionNewParamsImplementationKindHuman    ScorerVersionNewParamsImplementationKind = "human"
	ScorerVersionNewParamsImplementationKindOther    ScorerVersionNewParamsImplementationKind = "other"
)

func (r ScorerVersionNewParamsImplementationKind) IsKnown() bool {
	switch r {
	case ScorerVersionNewParamsImplementationKindLlmJudge,
		ScorerVersionNewParamsImplementationKindCode,
		ScorerVersionNewParamsImplementationKindEndpoint,
		ScorerVersionNewParamsImplementationKindHuman,
		ScorerVersionNewParamsImplementationKindOther:
		return true
	}
	return false
}

// Source of a function scorer.
type ScorerVersionNewParamsImplementationCode struct {
	// Absolute URI of the source, such as a repository URL.
	Uri param.Field[string] `json:"uri" api:"required"`
	// Revision of the source, such as a git commit.
	Ref param.Field[string] `json:"ref"`
}

func (r ScorerVersionNewParamsImplementationCode) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Remote scorer service.
type ScorerVersionNewParamsImplementationEndpoint struct {
	// Absolute URI of the scorer service. The service never calls it.
	Uri param.Field[string] `json:"uri" api:"required"`
}

func (r ScorerVersionNewParamsImplementationEndpoint) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Model that a judge prompts.
type ScorerVersionNewParamsImplementationModel struct {
	// Model name, such as claude-opus-5-5.
	Name param.Field[string] `json:"name" api:"required"`
	// Model provider, such as anthropic.
	Provider param.Field[string] `json:"provider"`
}

func (r ScorerVersionNewParamsImplementationModel) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Prompt that a judge sends.
type ScorerVersionNewParamsImplementationPrompt struct {
	// Lowercase hex SHA-256 digest of the prompt.
	Digest param.Field[string] `json:"digest"`
	// Prompt text. The whole implementation must fit in 16 KiB.
	Text param.Field[string] `json:"text"`
	// Absolute URI where the prompt is kept.
	Uri param.Field[string] `json:"uri"`
}

func (r ScorerVersionNewParamsImplementationPrompt) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type ScorerVersionListParams struct {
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

// URLQuery serializes [ScorerVersionListParams]'s query parameters as
// `url.Values`.
func (r ScorerVersionListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

type ScorerVersionGetParams struct {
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
