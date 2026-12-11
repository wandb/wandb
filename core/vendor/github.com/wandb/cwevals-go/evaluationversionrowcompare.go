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

// EvaluationVersionRowCompareService contains methods and other services that help
// with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationVersionRowCompareService] method instead.
type EvaluationVersionRowCompareService struct {
	Options []option.RequestOption
}

// NewEvaluationVersionRowCompareService generates a new service that applies the
// given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewEvaluationVersionRowCompareService(opts ...option.RequestOption) (r *EvaluationVersionRowCompareService) {
	r = &EvaluationVersionRowCompareService{}
	r.Options = opts
	return
}

// Matches the reference version's rows with each compared version's rows by
// example key, and pages through the union. A case logged without an example key
// but with an input matches by the key derived from that input when it was
// appended as an eval table row or written with `example_key_fields`. Any other
// case without an example key matches only itself, in versions that read its
// dataset. The k-th copy of an example key in one version matches the k-th copy in
// another. Each version reads its cases and selected scores at its own cutoff.
// Each version's row carries its own input, which can differ between versions when
// rows match by a logged example key. A row written before the service hashed
// example keys matches no other row.
//
// `filter` uses the rows operations' columns, without a version qualifier. Each
// version's row is tested on its own, and a row is kept, with every version's
// values, when any version's row passes. A version without a filter column reads
// as null in it. A comparison matches none of the rows of a version whose column
// cannot take it, by the value's type or because the column holds JSON, negated or
// not. The request fails only when no version can take the comparison.
//
// `order_by` names one column of one compared version, as in
// `v."<evaluation_version_id>".s.accuracy desc` or
// `v."<evaluation_version_id>".example_key`. Rows without that version sort last.
// Without `order_by`, rows follow the reference's order, then each later version's
// rows that earlier versions lack. Filtering and ordering apply before pagination,
// and every page reports the total.
//
// Column selections resolve against the union of compared versions. Each version's
// row returns only the selected fields and scores it has, including its own input
// fields. Column selection changes the response shape without changing which rows
// match or their order. Selected names resolve against the queried dataset version
// and scorer versions, including JSON-valued columns. Fixed row fields and
// complete attributes remain present. Exact selections return empty input/output
// objects for unselected categories and non-object values, and an empty scores
// array when no scores are selected. Missing fields and scores are omitted.
// Explicit nulls remain present. Filters and sorting can use hidden columns.
// Cursors bind row membership and ordering independently of column selection, so
// callers can change columns while reading the same page or continuing a
// traversal.
//
// Set `delta_score` and `delta_higher_is_better` to classify each row against a
// single compared version. The row's `delta` contains both score values, the
// compared-minus-reference difference, and its change classification. Missing rows
// or scores are uncomparable. `delta_change` selects improved, regressed, or
// unchanged rows before pagination and total counting. The delta is computed even
// when its score is not selected in `columns`. If the deployment may include older
// server versions, use the POST search operation with the delta fields to check
// support.
//
// The encoded request target (path and query string) must be at most 8000 bytes.
// Larger requests return 414 URI Too Long with error code `request_uri_too_long`.
// Retry the same parameters through the corresponding POST `/rows/compare/search`
// operation.
func (r *EvaluationVersionRowCompareService) List(
	ctx context.Context,
	evaluationVersionID string,
	params EvaluationVersionRowCompareListParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionRowCompareListResponse, err error) {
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
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/rows/compare",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Returns the same comparison as compare-evaluation-version-rows, with the
// parameters supplied in a JSON body. Use this operation when the parameters are
// too large for a URL.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *EvaluationVersionRowCompareService) Search(
	ctx context.Context,
	evaluationVersionID string,
	params EvaluationVersionRowCompareSearchParams,
	opts ...option.RequestOption,
) (res *EvaluationVersionRowCompareSearchResponse, err error) {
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
		"v1/namespaces/%s/scopes/%s/evaluation-versions/%s/rows/compare/search",
		params.Namespace,
		params.ScopeID,
		evaluationVersionID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

type EvaluationVersionRowCompareListResponse struct {
	Rows []EvaluationVersionRowCompareListResponseRow `json:"rows" api:"required"`
	// Matched rows across every page.
	TotalRows  int64  `json:"total_rows"  api:"required"`
	NextCursor string `json:"next_cursor"`
	// Sorted score column names that use different versions of the same scorer across
	// the comparison. Missing columns and columns backed by different scorers do not
	// count as mismatches.
	ScorerVersionMismatches []string                                    `json:"scorer_version_mismatches"`
	JSON                    evaluationVersionRowCompareListResponseJSON `json:"-"`
}

// evaluationVersionRowCompareListResponseJSON contains the JSON metadata for the
// struct [EvaluationVersionRowCompareListResponse]
type evaluationVersionRowCompareListResponseJSON struct {
	Rows                    apijson.Field
	TotalRows               apijson.Field
	NextCursor              apijson.Field
	ScorerVersionMismatches apijson.Field
	raw                     string
	ExtraFields             map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareListResponseRow struct {
	// Identifies the matched row within this comparison: the hash of its example key
	// in hex, a colon, and its occurrence within each version, counted from 0.
	// Removing a Case leaves the other occurrences' numbers unchanged, so a version's
	// numbers can skip a value. A Case logged again for a removed example key takes
	// the next number, so comparing with a version cut before the removal shows it and
	// the removed Case as two unmatched rows. A row written before the service hashed
	// example keys has its Case ID, a colon, and its version's index in evaluations
	// instead.
	ID string `json:"id" api:"required"`
	// One entry per compared version, reference first.
	Evaluations []EvaluationVersionRowCompareListResponseRowsEvaluation `json:"evaluations" api:"required"`
	// Selected scores and their change. Integer scores are JSON numbers. Use a
	// lossless JSON decoder when they may exceed the IEEE 754 safe integer range.
	Delta EvaluationVersionRowCompareListResponseRowsDelta `json:"delta"`
	JSON  evaluationVersionRowCompareListResponseRowJSON   `json:"-"`
}

// evaluationVersionRowCompareListResponseRowJSON contains the JSON metadata for
// the struct [EvaluationVersionRowCompareListResponseRow]
type evaluationVersionRowCompareListResponseRowJSON struct {
	ID          apijson.Field
	Evaluations apijson.Field
	Delta       apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponseRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseRowJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareListResponseRowsEvaluation struct {
	EvaluationVersionID string `json:"evaluation_version_id" api:"required" format:"uuid"`
	// Absent when this version has no row with the example key.
	Row  EvaluationVersionRowCompareListResponseRowsEvaluationsRow `json:"row"`
	JSON evaluationVersionRowCompareListResponseRowsEvaluationJSON `json:"-"`
}

// evaluationVersionRowCompareListResponseRowsEvaluationJSON contains the JSON
// metadata for the struct [EvaluationVersionRowCompareListResponseRowsEvaluation]
type evaluationVersionRowCompareListResponseRowsEvaluationJSON struct {
	EvaluationVersionID apijson.Field
	Row                 apijson.Field
	raw                 string
	ExtraFields         map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponseRowsEvaluation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseRowsEvaluationJSON) RawJSON() string {
	return r.raw
}

// Absent when this version has no row with the example key.
type EvaluationVersionRowCompareListResponseRowsEvaluationsRow struct {
	Attributes map[string]interface{}                                           `json:"attributes"  api:"required"`
	CaseID     string                                                           `json:"case_id"     api:"required"          format:"uuid"`
	ExampleKey string                                                           `json:"example_key" api:"required,nullable"`
	Input      interface{}                                                      `json:"input"       api:"required"`
	Output     interface{}                                                      `json:"output"      api:"required"`
	Scores     []EvaluationVersionRowCompareListResponseRowsEvaluationsRowScore `json:"scores"      api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                                      `json:"tags"    api:"required"`
	Variant string                                                        `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionRowCompareListResponseRowsEvaluationsRowJSON `json:"-"`
}

// evaluationVersionRowCompareListResponseRowsEvaluationsRowJSON contains the JSON
// metadata for the struct
// [EvaluationVersionRowCompareListResponseRowsEvaluationsRow]
type evaluationVersionRowCompareListResponseRowsEvaluationsRowJSON struct {
	Attributes  apijson.Field
	CaseID      apijson.Field
	ExampleKey  apijson.Field
	Input       apijson.Field
	Output      apijson.Field
	Scores      apijson.Field
	Tags        apijson.Field
	Variant     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponseRowsEvaluationsRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseRowsEvaluationsRowJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareListResponseRowsEvaluationsRowScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                                             `json:"attributes"`
	JSON       evaluationVersionRowCompareListResponseRowsEvaluationsRowScoreJSON `json:"-"`
}

// evaluationVersionRowCompareListResponseRowsEvaluationsRowScoreJSON contains the
// JSON metadata for the struct
// [EvaluationVersionRowCompareListResponseRowsEvaluationsRowScore]
type evaluationVersionRowCompareListResponseRowsEvaluationsRowScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponseRowsEvaluationsRowScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseRowsEvaluationsRowScoreJSON) RawJSON() string {
	return r.raw
}

// Selected scores and their change. Integer scores are JSON numbers. Use a
// lossless JSON decoder when they may exceed the IEEE 754 safe integer range.
type EvaluationVersionRowCompareListResponseRowsDelta struct {
	// Change relative to the reference, interpreted using delta_higher_is_better.
	// Missing rows or scores are uncomparable.
	Change EvaluationVersionRowCompareListResponseRowsDeltaChange `json:"change" api:"required"`
	// The selected score in the compared version, or null when the row or score is
	// missing.
	ComparedValue interface{} `json:"compared_value" api:"required"`
	// Decimal string for compared value minus reference value, regardless of
	// delta_higher_is_better. May use scientific notation. Boolean scores use false as
	// 0 and true as 1. Null when either value is missing.
	Delta string `json:"delta" api:"required,nullable"`
	// The selected score in the reference, or null when the row or score is missing.
	ReferenceValue interface{}                                          `json:"reference_value" api:"required"`
	JSON           evaluationVersionRowCompareListResponseRowsDeltaJSON `json:"-"`
}

// evaluationVersionRowCompareListResponseRowsDeltaJSON contains the JSON metadata
// for the struct [EvaluationVersionRowCompareListResponseRowsDelta]
type evaluationVersionRowCompareListResponseRowsDeltaJSON struct {
	Change         apijson.Field
	ComparedValue  apijson.Field
	Delta          apijson.Field
	ReferenceValue apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareListResponseRowsDelta) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareListResponseRowsDeltaJSON) RawJSON() string {
	return r.raw
}

// Change relative to the reference, interpreted using delta_higher_is_better.
// Missing rows or scores are uncomparable.
type EvaluationVersionRowCompareListResponseRowsDeltaChange string

const (
	EvaluationVersionRowCompareListResponseRowsDeltaChangeImproved     EvaluationVersionRowCompareListResponseRowsDeltaChange = "improved"
	EvaluationVersionRowCompareListResponseRowsDeltaChangeRegressed    EvaluationVersionRowCompareListResponseRowsDeltaChange = "regressed"
	EvaluationVersionRowCompareListResponseRowsDeltaChangeUnchanged    EvaluationVersionRowCompareListResponseRowsDeltaChange = "unchanged"
	EvaluationVersionRowCompareListResponseRowsDeltaChangeUncomparable EvaluationVersionRowCompareListResponseRowsDeltaChange = "uncomparable"
)

func (r EvaluationVersionRowCompareListResponseRowsDeltaChange) IsKnown() bool {
	switch r {
	case EvaluationVersionRowCompareListResponseRowsDeltaChangeImproved,
		EvaluationVersionRowCompareListResponseRowsDeltaChangeRegressed,
		EvaluationVersionRowCompareListResponseRowsDeltaChangeUnchanged,
		EvaluationVersionRowCompareListResponseRowsDeltaChangeUncomparable:
		return true
	}
	return false
}

type EvaluationVersionRowCompareSearchResponse struct {
	Rows []EvaluationVersionRowCompareSearchResponseRow `json:"rows" api:"required"`
	// Matched rows across every page.
	TotalRows  int64  `json:"total_rows"  api:"required"`
	NextCursor string `json:"next_cursor"`
	// Sorted score column names that use different versions of the same scorer across
	// the comparison. Missing columns and columns backed by different scorers do not
	// count as mismatches.
	ScorerVersionMismatches []string                                      `json:"scorer_version_mismatches"`
	JSON                    evaluationVersionRowCompareSearchResponseJSON `json:"-"`
}

// evaluationVersionRowCompareSearchResponseJSON contains the JSON metadata for the
// struct [EvaluationVersionRowCompareSearchResponse]
type evaluationVersionRowCompareSearchResponseJSON struct {
	Rows                    apijson.Field
	TotalRows               apijson.Field
	NextCursor              apijson.Field
	ScorerVersionMismatches apijson.Field
	raw                     string
	ExtraFields             map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareSearchResponseRow struct {
	// Identifies the matched row within this comparison: the hash of its example key
	// in hex, a colon, and its occurrence within each version, counted from 0.
	// Removing a Case leaves the other occurrences' numbers unchanged, so a version's
	// numbers can skip a value. A Case logged again for a removed example key takes
	// the next number, so comparing with a version cut before the removal shows it and
	// the removed Case as two unmatched rows. A row written before the service hashed
	// example keys has its Case ID, a colon, and its version's index in evaluations
	// instead.
	ID string `json:"id" api:"required"`
	// One entry per compared version, reference first.
	Evaluations []EvaluationVersionRowCompareSearchResponseRowsEvaluation `json:"evaluations" api:"required"`
	// Selected scores and their change. Integer scores are JSON numbers. Use a
	// lossless JSON decoder when they may exceed the IEEE 754 safe integer range.
	Delta EvaluationVersionRowCompareSearchResponseRowsDelta `json:"delta"`
	JSON  evaluationVersionRowCompareSearchResponseRowJSON   `json:"-"`
}

// evaluationVersionRowCompareSearchResponseRowJSON contains the JSON metadata for
// the struct [EvaluationVersionRowCompareSearchResponseRow]
type evaluationVersionRowCompareSearchResponseRowJSON struct {
	ID          apijson.Field
	Evaluations apijson.Field
	Delta       apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponseRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseRowJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareSearchResponseRowsEvaluation struct {
	EvaluationVersionID string `json:"evaluation_version_id" api:"required" format:"uuid"`
	// Absent when this version has no row with the example key.
	Row  EvaluationVersionRowCompareSearchResponseRowsEvaluationsRow `json:"row"`
	JSON evaluationVersionRowCompareSearchResponseRowsEvaluationJSON `json:"-"`
}

// evaluationVersionRowCompareSearchResponseRowsEvaluationJSON contains the JSON
// metadata for the struct
// [EvaluationVersionRowCompareSearchResponseRowsEvaluation]
type evaluationVersionRowCompareSearchResponseRowsEvaluationJSON struct {
	EvaluationVersionID apijson.Field
	Row                 apijson.Field
	raw                 string
	ExtraFields         map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponseRowsEvaluation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseRowsEvaluationJSON) RawJSON() string {
	return r.raw
}

// Absent when this version has no row with the example key.
type EvaluationVersionRowCompareSearchResponseRowsEvaluationsRow struct {
	Attributes map[string]interface{}                                             `json:"attributes"  api:"required"`
	CaseID     string                                                             `json:"case_id"     api:"required"          format:"uuid"`
	ExampleKey string                                                             `json:"example_key" api:"required,nullable"`
	Input      interface{}                                                        `json:"input"       api:"required"`
	Output     interface{}                                                        `json:"output"      api:"required"`
	Scores     []EvaluationVersionRowCompareSearchResponseRowsEvaluationsRowScore `json:"scores"      api:"required"`
	// Tag names on this case, sorted.
	Tags    []string                                                        `json:"tags"    api:"required"`
	Variant string                                                          `json:"variant" api:"required,nullable"`
	JSON    evaluationVersionRowCompareSearchResponseRowsEvaluationsRowJSON `json:"-"`
}

// evaluationVersionRowCompareSearchResponseRowsEvaluationsRowJSON contains the
// JSON metadata for the struct
// [EvaluationVersionRowCompareSearchResponseRowsEvaluationsRow]
type evaluationVersionRowCompareSearchResponseRowsEvaluationsRowJSON struct {
	Attributes  apijson.Field
	CaseID      apijson.Field
	ExampleKey  apijson.Field
	Input       apijson.Field
	Output      apijson.Field
	Scores      apijson.Field
	Tags        apijson.Field
	Variant     apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponseRowsEvaluationsRow) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseRowsEvaluationsRowJSON) RawJSON() string {
	return r.raw
}

type EvaluationVersionRowCompareSearchResponseRowsEvaluationsRowScore struct {
	ScoreID         string      `json:"score_id"          api:"required" format:"uuid"`
	ScorerID        string      `json:"scorer_id"         api:"required" format:"uuid"`
	ScorerVersionID string      `json:"scorer_version_id" api:"required" format:"uuid"`
	Value           interface{} `json:"value"             api:"required"`
	// Canonical JSON object of score attributes, present when include_score_attributes
	// is true.
	Attributes map[string]interface{}                                               `json:"attributes"`
	JSON       evaluationVersionRowCompareSearchResponseRowsEvaluationsRowScoreJSON `json:"-"`
}

// evaluationVersionRowCompareSearchResponseRowsEvaluationsRowScoreJSON contains
// the JSON metadata for the struct
// [EvaluationVersionRowCompareSearchResponseRowsEvaluationsRowScore]
type evaluationVersionRowCompareSearchResponseRowsEvaluationsRowScoreJSON struct {
	ScoreID         apijson.Field
	ScorerID        apijson.Field
	ScorerVersionID apijson.Field
	Value           apijson.Field
	Attributes      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponseRowsEvaluationsRowScore) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseRowsEvaluationsRowScoreJSON) RawJSON() string {
	return r.raw
}

// Selected scores and their change. Integer scores are JSON numbers. Use a
// lossless JSON decoder when they may exceed the IEEE 754 safe integer range.
type EvaluationVersionRowCompareSearchResponseRowsDelta struct {
	// Change relative to the reference, interpreted using delta_higher_is_better.
	// Missing rows or scores are uncomparable.
	Change EvaluationVersionRowCompareSearchResponseRowsDeltaChange `json:"change" api:"required"`
	// The selected score in the compared version, or null when the row or score is
	// missing.
	ComparedValue interface{} `json:"compared_value" api:"required"`
	// Decimal string for compared value minus reference value, regardless of
	// delta_higher_is_better. May use scientific notation. Boolean scores use false as
	// 0 and true as 1. Null when either value is missing.
	Delta string `json:"delta" api:"required,nullable"`
	// The selected score in the reference, or null when the row or score is missing.
	ReferenceValue interface{}                                            `json:"reference_value" api:"required"`
	JSON           evaluationVersionRowCompareSearchResponseRowsDeltaJSON `json:"-"`
}

// evaluationVersionRowCompareSearchResponseRowsDeltaJSON contains the JSON
// metadata for the struct [EvaluationVersionRowCompareSearchResponseRowsDelta]
type evaluationVersionRowCompareSearchResponseRowsDeltaJSON struct {
	Change         apijson.Field
	ComparedValue  apijson.Field
	Delta          apijson.Field
	ReferenceValue apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationVersionRowCompareSearchResponseRowsDelta) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationVersionRowCompareSearchResponseRowsDeltaJSON) RawJSON() string {
	return r.raw
}

// Change relative to the reference, interpreted using delta_higher_is_better.
// Missing rows or scores are uncomparable.
type EvaluationVersionRowCompareSearchResponseRowsDeltaChange string

const (
	EvaluationVersionRowCompareSearchResponseRowsDeltaChangeImproved     EvaluationVersionRowCompareSearchResponseRowsDeltaChange = "improved"
	EvaluationVersionRowCompareSearchResponseRowsDeltaChangeRegressed    EvaluationVersionRowCompareSearchResponseRowsDeltaChange = "regressed"
	EvaluationVersionRowCompareSearchResponseRowsDeltaChangeUnchanged    EvaluationVersionRowCompareSearchResponseRowsDeltaChange = "unchanged"
	EvaluationVersionRowCompareSearchResponseRowsDeltaChangeUncomparable EvaluationVersionRowCompareSearchResponseRowsDeltaChange = "uncomparable"
)

func (r EvaluationVersionRowCompareSearchResponseRowsDeltaChange) IsKnown() bool {
	switch r {
	case EvaluationVersionRowCompareSearchResponseRowsDeltaChangeImproved,
		EvaluationVersionRowCompareSearchResponseRowsDeltaChangeRegressed,
		EvaluationVersionRowCompareSearchResponseRowsDeltaChangeUnchanged,
		EvaluationVersionRowCompareSearchResponseRowsDeltaChangeUncomparable:
		return true
	}
	return false
}

type EvaluationVersionRowCompareListParams struct {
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
	// Comma-separated evaluation version IDs to compare with the reference, in result
	// order.
	CompareTo param.Field[[]string] `query:"compare_to" api:"required"`
	// Comma-separated i.<name>, o.<name>, or s.<name> selectors with
	// input/output/score aliases and JSON-quoted names, such as i."two words". Omit,
	// leave blank, or use _ for all dynamic columns. Use none for zero. Unknown names,
	// duplicate selectors after alias normalization, and lists combining selectors
	// with _ or none are rejected.
	Columns param.Field[string] `query:"columns"`
	// The previous response's next_cursor value. Omit for the first page.
	Cursor param.Field[string] `query:"cursor"`
	// Selects a change classification before pagination. Requires delta_score and
	// delta_higher_is_better. Rows or scores missing from either version do not pass.
	DeltaChange param.Field[EvaluationVersionRowCompareListParamsDeltaChange] `query:"delta_change"`
	// Whether higher scores are better. Set to false when lower scores are better.
	// Requires delta_score.
	DeltaHigherIsBetter param.Field[bool] `query:"delta_higher_is_better"`
	// Score column name for a row delta. Requires delta_higher_is_better and exactly
	// one compare_to version. The score must be numeric or boolean, with the same type
	// wherever present. A score absent from one version is uncomparable.
	DeltaScore param.Field[string] `query:"delta_score"`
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
	// Include each score's attributes object in the response, such as judge
	// rationales. Omit or set to false to leave score attributes out.
	IncludeScoreAttributes param.Field[bool] `query:"include_score_attributes"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `query:"limit"`
	// Column to sort by, optionally followed by desc for descending order. Without
	// desc, sorting is ascending. Rows cannot be sorted by tags. Omit to use the
	// operation's standard order.
	OrderBy param.Field[string] `query:"order_by"`
}

// URLQuery serializes [EvaluationVersionRowCompareListParams]'s query parameters
// as `url.Values`.
func (r EvaluationVersionRowCompareListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

// Selects a change classification before pagination. Requires delta_score and
// delta_higher_is_better. Rows or scores missing from either version do not pass.
type EvaluationVersionRowCompareListParamsDeltaChange string

const (
	EvaluationVersionRowCompareListParamsDeltaChangeImproved  EvaluationVersionRowCompareListParamsDeltaChange = "improved"
	EvaluationVersionRowCompareListParamsDeltaChangeRegressed EvaluationVersionRowCompareListParamsDeltaChange = "regressed"
	EvaluationVersionRowCompareListParamsDeltaChangeUnchanged EvaluationVersionRowCompareListParamsDeltaChange = "unchanged"
)

func (r EvaluationVersionRowCompareListParamsDeltaChange) IsKnown() bool {
	switch r {
	case EvaluationVersionRowCompareListParamsDeltaChangeImproved,
		EvaluationVersionRowCompareListParamsDeltaChangeRegressed,
		EvaluationVersionRowCompareListParamsDeltaChangeUnchanged:
		return true
	}
	return false
}

type EvaluationVersionRowCompareSearchParams struct {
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
	// EvaluationVersion IDs to compare with the reference, in result order.
	CompareTo param.Field[[]string] `json:"compare_to" api:"required" format:"uuid"`
	// Comma-separated i.<name>, o.<name>, or s.<name> selectors with
	// input/output/score aliases and JSON-quoted names, such as i."two words". Omit,
	// leave blank, or use _ for all dynamic columns. Use none for zero. Unknown names,
	// duplicate selectors after alias normalization, and lists combining selectors
	// with _ or none are rejected.
	Columns param.Field[string] `json:"columns"`
	// The previous response's next_cursor value. Omit for the first page.
	Cursor param.Field[string] `json:"cursor"`
	// Selects a change classification before pagination. Requires delta_score and
	// delta_higher_is_better. Rows or scores missing from either version do not pass.
	DeltaChange param.Field[EvaluationVersionRowCompareSearchParamsDeltaChange] `json:"delta_change"`
	// Whether higher scores are better. Set to false when lower scores are better.
	// Requires delta_score.
	DeltaHigherIsBetter param.Field[bool] `json:"delta_higher_is_better"`
	// Score column name for a row delta. Requires delta_higher_is_better and exactly
	// one compare_to version. The score must be numeric or boolean, with the same type
	// wherever present. A score absent from one version is uncomparable.
	DeltaScore param.Field[string] `json:"delta_score"`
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
	// Include each score's attributes object in the response, such as judge
	// rationales. Omit or set to false to leave score attributes out.
	IncludeScoreAttributes param.Field[bool] `json:"include_score_attributes"`
	// Maximum number of results to return in one page.
	Limit param.Field[int64] `json:"limit"`
	// Column to sort by, optionally followed by desc for descending order. Without
	// desc, sorting is ascending. Rows cannot be sorted by tags. Omit to use the
	// operation's standard order.
	OrderBy param.Field[string] `json:"order_by"`
}

func (r EvaluationVersionRowCompareSearchParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Selects a change classification before pagination. Requires delta_score and
// delta_higher_is_better. Rows or scores missing from either version do not pass.
type EvaluationVersionRowCompareSearchParamsDeltaChange string

const (
	EvaluationVersionRowCompareSearchParamsDeltaChangeImproved  EvaluationVersionRowCompareSearchParamsDeltaChange = "improved"
	EvaluationVersionRowCompareSearchParamsDeltaChangeRegressed EvaluationVersionRowCompareSearchParamsDeltaChange = "regressed"
	EvaluationVersionRowCompareSearchParamsDeltaChangeUnchanged EvaluationVersionRowCompareSearchParamsDeltaChange = "unchanged"
)

func (r EvaluationVersionRowCompareSearchParamsDeltaChange) IsKnown() bool {
	switch r {
	case EvaluationVersionRowCompareSearchParamsDeltaChangeImproved,
		EvaluationVersionRowCompareSearchParamsDeltaChangeRegressed,
		EvaluationVersionRowCompareSearchParamsDeltaChangeUnchanged:
		return true
	}
	return false
}
