// File generated from our OpenAPI spec by Stainless.

package cwevals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"time"

	"github.com/tidwall/gjson"
	"github.com/wandb/cwevals-go/internal/apijson"
	"github.com/wandb/cwevals-go/internal/apiquery"
	"github.com/wandb/cwevals-go/internal/param"
	"github.com/wandb/cwevals-go/internal/requestconfig"
	"github.com/wandb/cwevals-go/option"
)

// EvaluationViewService contains methods and other services that help with
// interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationViewService] method instead.
type EvaluationViewService struct {
	Options []option.RequestOption
}

// NewEvaluationViewService generates a new service that applies the given options
// to each request. These options are applied after the parent client's options (if
// there is one), and before any request-specific options.
func NewEvaluationViewService(opts ...option.RequestOption) (r *EvaluationViewService) {
	r = &EvaluationViewService{}
	r.Options = opts
	return
}

// Creates a named project-shared view retaining dynamic run filters, grouping,
// column visibility and order, sort criteria, metric settings, and optional client
// attributes. View names do not need to be unique within a scope. Any referenced
// dataset IDs must exist in this scope. When credentials identify a W&B user, the
// new view is also recorded in that user's recently used views. Returns 501
// `not_implemented` without consuming the idempotency key when the evaluation-view
// schema is not installed. A retry with the same `Idempotency-Key` replays the
// first response.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *EvaluationViewService) New(
	ctx context.Context,
	params EvaluationViewNewParams,
	opts ...option.RequestOption,
) (res *EvaluationViewNewResponse, err error) {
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
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/evaluation-views", params.Namespace, params.ScopeID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, params, &res, opts...)
	return res, err
}

// Explicitly saves updates to the view's name, definition, attributes, or any
// combination so other project members see the updated configuration. Omitted
// fields keep their saved values, and definition and attributes are replaced as
// whole objects. An empty body or explicit null for name, definition, or
// attributes is rejected. When credentials identify a W&B user, saving also
// updates that user's recent usage timestamp. Concurrent saves are
// last-writer-wins. Returns 501 `not_implemented` without consuming the
// idempotency key when the evaluation-view schema is not installed. A retry with
// the same `Idempotency-Key` replays the first response.
//
// Request bodies must be at most 1 MiB. Bodies larger than the limit are rejected
// with 413 Request Entity Too Large.
func (r *EvaluationViewService) Update(
	ctx context.Context,
	evaluationViewID string,
	params EvaluationViewUpdateParams,
	opts ...option.RequestOption,
) (res *EvaluationViewUpdateResponse, err error) {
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
	if evaluationViewID == "" {
		err = errors.New("missing required evaluation_view_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-views/%s",
		params.Namespace,
		params.ScopeID,
		evaluationViewID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPatch, path, params, &res, opts...)
	return res, err
}

// Returns active project-shared evaluation views in this scope. Use `sort=recent`
// or `used_only=true` to list views ordered by the calling user's most recent
// usage. Recent-usage ordering requires credentials that identify a W&B user and
// returns 403 `caller_identity_required` otherwise. Returns 501 `not_implemented`
// when the evaluation-view schema is not installed.
func (r *EvaluationViewService) List(
	ctx context.Context,
	params EvaluationViewListParams,
	opts ...option.RequestOption,
) (res *EvaluationViewListResponse, err error) {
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
	path := fmt.Sprintf("v1/namespaces/%s/scopes/%s/evaluation-views", params.Namespace, params.ScopeID)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Soft-deletes the evaluation view so subsequent reads, saves, usage updates, and
// evaluation listings return 404. An absent or already deleted view returns 404.
// Returns 501 `not_implemented` without consuming the idempotency key when the
// evaluation-view schema is not installed. A retry with the same `Idempotency-Key`
// replays the first response.
func (r *EvaluationViewService) Delete(
	ctx context.Context,
	evaluationViewID string,
	body EvaluationViewDeleteParams,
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
	if evaluationViewID == "" {
		err = errors.New("missing required evaluation_view_id parameter")
		return err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-views/%s",
		body.Namespace,
		body.ScopeID,
		evaluationViewID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}

// Returns the saved project-shared evaluation view without modifying it or
// recording usage. A view outside this scope or a deleted view returns 404.
// Returns 501 `not_implemented` when the evaluation-view schema is not installed.
func (r *EvaluationViewService) Get(
	ctx context.Context,
	evaluationViewID string,
	query EvaluationViewGetParams,
	opts ...option.RequestOption,
) (res *EvaluationViewGetResponse, err error) {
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
	if evaluationViewID == "" {
		err = errors.New("missing required evaluation_view_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-views/%s",
		query.Namespace,
		query.ScopeID,
		evaluationViewID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, nil, &res, opts...)
	return res, err
}

// Dynamically lists live evaluations in this scope matching the saved view's run
// filters without modifying the saved view. Evaluations logged after the view was
// saved appear automatically when they match its dataset, name, creation-time,
// creator, tag, and attribute filters. When tag or attribute filters are
// configured, one request scans a bounded number of candidate evaluations and may
// return fewer than `limit` items (including zero) with a non-empty `next_cursor`.
// Keep paging until `next_cursor` is empty. Persisted metric range filters remain
// part of the view definition for metric-aware clients. Views with `own_only`
// enabled require credentials that identify a W&B user and return 403
// `caller_identity_required` otherwise. An absent, deleted, or foreign view
// returns 404. Returns 501 `not_implemented` when the required schema is not
// installed.
func (r *EvaluationViewService) ListEvaluations(
	ctx context.Context,
	evaluationViewID string,
	params EvaluationViewListEvaluationsParams,
	opts ...option.RequestOption,
) (res *EvaluationViewListEvaluationsResponse, err error) {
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
	if evaluationViewID == "" {
		err = errors.New("missing required evaluation_view_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-views/%s/evaluations",
		params.Namespace,
		params.ScopeID,
		evaluationViewID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodGet, path, params, &res, opts...)
	return res, err
}

// Records that the calling W&B user opened or used this saved view without
// modifying the shared view configuration or updated_at timestamp. Read-only
// project members can record their own recent usage. Credentials that do not
// identify a W&B user return 403 `caller_identity_required`. An absent, deleted,
// or foreign view returns 404. Returns 501 `not_implemented` when the
// evaluation-view schema is not installed.
func (r *EvaluationViewService) RecordUse(
	ctx context.Context,
	evaluationViewID string,
	body EvaluationViewRecordUseParams,
	opts ...option.RequestOption,
) (res *EvaluationViewRecordUseResponse, err error) {
	opts = slices.Concat(r.Options, opts)
	precfg, err := requestconfig.PreRequestOptions(opts...)
	if err != nil {
		return nil, err
	}
	requestconfig.UseDefaultParam(&body.Namespace, precfg.Namespace)
	requestconfig.UseDefaultParam(&body.ScopeID, precfg.ScopeID)
	if body.Namespace.Value == "" {
		err = errors.New("missing required namespace parameter")
		return nil, err
	}
	if body.ScopeID.Value == "" {
		err = errors.New("missing required scope_id parameter")
		return nil, err
	}
	if evaluationViewID == "" {
		err = errors.New("missing required evaluation_view_id parameter")
		return nil, err
	}
	path := fmt.Sprintf(
		"v1/namespaces/%s/scopes/%s/evaluation-views/%s/use",
		body.Namespace,
		body.ScopeID,
		evaluationViewID,
	)
	err = requestconfig.ExecuteNewRequest(ctx, http.MethodPost, path, nil, &res, opts...)
	return res, err
}

type EvaluationViewNewResponse struct {
	Attributes       map[string]interface{}              `json:"attributes"         api:"required"`
	CreatedAt        time.Time                           `json:"created_at"         api:"required" format:"date-time"`
	Definition       EvaluationViewNewResponseDefinition `json:"definition"         api:"required"`
	EvaluationViewID string                              `json:"evaluation_view_id" api:"required" format:"uuid"`
	Name             string                              `json:"name"               api:"required"`
	// Namespace that assigned the scope reference.
	Namespace EvaluationViewNewResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                             `json:"scope_ref"  api:"required"`
	UpdatedAt time.Time                          `json:"updated_at" api:"required" format:"date-time"`
	// Most recent time the calling user opened, created, or saved this view. Populated
	// when listing by recent usage.
	LastUsedAt time.Time                     `json:"last_used_at" format:"date-time"`
	JSON       evaluationViewNewResponseJSON `json:"-"`
}

// evaluationViewNewResponseJSON contains the JSON metadata for the struct
// [EvaluationViewNewResponse]
type evaluationViewNewResponseJSON struct {
	Attributes       apijson.Field
	CreatedAt        apijson.Field
	Definition       apijson.Field
	EvaluationViewID apijson.Field
	Name             apijson.Field
	Namespace        apijson.Field
	ScopeRef         apijson.Field
	UpdatedAt        apijson.Field
	LastUsedAt       apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewNewResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewNewResponseDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns EvaluationViewNewResponseDefinitionColumns `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters EvaluationViewNewResponseDefinitionFilters `json:"filters"`
	// Row and column grouping configuration.
	Grouping EvaluationViewNewResponseDefinitionGrouping `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics EvaluationViewNewResponseDefinitionMetrics `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort []EvaluationViewNewResponseDefinitionSort `json:"sort" api:"nullable"`
	JSON evaluationViewNewResponseDefinitionJSON   `json:"-"`
}

// evaluationViewNewResponseDefinitionJSON contains the JSON metadata for the
// struct [EvaluationViewNewResponseDefinition]
type evaluationViewNewResponseDefinitionJSON struct {
	Columns     apijson.Field
	Filters     apijson.Field
	Grouping    apijson.Field
	Metrics     apijson.Field
	Sort        apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinition) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionJSON) RawJSON() string {
	return r.raw
}

// Column visibility, order, and pinning configuration.
type EvaluationViewNewResponseDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden []string `json:"hidden" api:"nullable"`
	// Ordered list of column identifiers.
	Order []string `json:"order" api:"nullable"`
	// Column identifiers pinned in place.
	Pinned []string                                       `json:"pinned" api:"nullable"`
	JSON   evaluationViewNewResponseDefinitionColumnsJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionColumnsJSON contains the JSON metadata for
// the struct [EvaluationViewNewResponseDefinitionColumns]
type evaluationViewNewResponseDefinitionColumnsJSON struct {
	Hidden      apijson.Field
	Order       apijson.Field
	Pinned      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionColumns) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionColumnsJSON) RawJSON() string {
	return r.raw
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewNewResponseDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters []EvaluationViewNewResponseDefinitionFiltersAttributeFilter `json:"attribute_filters" api:"nullable"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter time.Time `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore time.Time `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs []string `json:"dataset_ids" api:"nullable" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters []EvaluationViewNewResponseDefinitionFiltersMetricFilter `json:"metric_filters" api:"nullable"`
	// Case-insensitive substring matched against evaluation names.
	NameContains string `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly bool `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags []string                                       `json:"tags" api:"nullable"`
	JSON evaluationViewNewResponseDefinitionFiltersJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionFiltersJSON contains the JSON metadata for
// the struct [EvaluationViewNewResponseDefinitionFilters]
type evaluationViewNewResponseDefinitionFiltersJSON struct {
	AttributeFilters apijson.Field
	CreatedAfter     apijson.Field
	CreatedBefore    apijson.Field
	DatasetIDs       apijson.Field
	MetricFilters    apijson.Field
	NameContains     apijson.Field
	OwnOnly          apijson.Field
	Tags             apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionFilters) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionFiltersJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewNewResponseDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field string `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values []string                                                      `json:"values" api:"required"`
	JSON   evaluationViewNewResponseDefinitionFiltersAttributeFilterJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionFiltersAttributeFilterJSON contains the JSON
// metadata for the struct
// [EvaluationViewNewResponseDefinitionFiltersAttributeFilter]
type evaluationViewNewResponseDefinitionFiltersAttributeFilterJSON struct {
	Field       apijson.Field
	Values      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionFiltersAttributeFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionFiltersAttributeFilterJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewNewResponseDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric string `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max float64 `json:"max"`
	// Inclusive lower bound for the metric value.
	Min  float64                                                    `json:"min"`
	JSON evaluationViewNewResponseDefinitionFiltersMetricFilterJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionFiltersMetricFilterJSON contains the JSON
// metadata for the struct [EvaluationViewNewResponseDefinitionFiltersMetricFilter]
type evaluationViewNewResponseDefinitionFiltersMetricFilterJSON struct {
	Metric      apijson.Field
	Max         apijson.Field
	Min         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionFiltersMetricFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionFiltersMetricFilterJSON) RawJSON() string {
	return r.raw
}

// Row and column grouping configuration.
type EvaluationViewNewResponseDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy string `json:"column_group_by" api:"nullable"`
	// Ordered fields used to group experiment rows.
	RowGroupBy []string                                        `json:"row_group_by" api:"nullable"`
	JSON       evaluationViewNewResponseDefinitionGroupingJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionGroupingJSON contains the JSON metadata for
// the struct [EvaluationViewNewResponseDefinitionGrouping]
type evaluationViewNewResponseDefinitionGroupingJSON struct {
	ColumnGroupBy apijson.Field
	RowGroupBy    apijson.Field
	raw           string
	ExtraFields   map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionGrouping) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionGroupingJSON) RawJSON() string {
	return r.raw
}

// Default and per-metric display and aggregation settings.
type EvaluationViewNewResponseDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation EvaluationViewNewResponseDefinitionMetricsDefaultAggregation `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings []EvaluationViewNewResponseDefinitionMetricsSetting `json:"settings" api:"nullable"`
	JSON     evaluationViewNewResponseDefinitionMetricsJSON      `json:"-"`
}

// evaluationViewNewResponseDefinitionMetricsJSON contains the JSON metadata for
// the struct [EvaluationViewNewResponseDefinitionMetrics]
type evaluationViewNewResponseDefinitionMetricsJSON struct {
	DefaultAggregation apijson.Field
	Settings           apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionMetrics) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionMetricsJSON) RawJSON() string {
	return r.raw
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewNewResponseDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMean   EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationSum    EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMin    EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMax    EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationCount  EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewNewResponseDefinitionMetricsDefaultAggregationStddev EvaluationViewNewResponseDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewNewResponseDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMean,
		EvaluationViewNewResponseDefinitionMetricsDefaultAggregationSum,
		EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMin,
		EvaluationViewNewResponseDefinitionMetricsDefaultAggregationMax,
		EvaluationViewNewResponseDefinitionMetricsDefaultAggregationCount,
		EvaluationViewNewResponseDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewNewResponseDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name string `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation EvaluationViewNewResponseDefinitionMetricsSettingsAggregation `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter bool `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores EvaluationViewNewResponseDefinitionMetricsSettingsMissingScores `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK int64                                                 `json:"pass_at_k"`
	JSON    evaluationViewNewResponseDefinitionMetricsSettingJSON `json:"-"`
}

// evaluationViewNewResponseDefinitionMetricsSettingJSON contains the JSON metadata
// for the struct [EvaluationViewNewResponseDefinitionMetricsSetting]
type evaluationViewNewResponseDefinitionMetricsSettingJSON struct {
	Name           apijson.Field
	Aggregation    apijson.Field
	HigherIsBetter apijson.Field
	MissingScores  apijson.Field
	PassAtK        apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionMetricsSetting) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionMetricsSettingJSON) RawJSON() string {
	return r.raw
}

// Aggregation mode for this metric.
type EvaluationViewNewResponseDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMean    EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationSum     EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMin     EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMax     EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationCount   EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationStddev  EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewNewResponseDefinitionMetricsSettingsAggregationPassAtK EvaluationViewNewResponseDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewNewResponseDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMean,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationSum,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMin,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationMax,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationCount,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewNewResponseDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewNewResponseDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewNewResponseDefinitionMetricsSettingsMissingScoresSkip EvaluationViewNewResponseDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewNewResponseDefinitionMetricsSettingsMissingScoresZero EvaluationViewNewResponseDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewNewResponseDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewNewResponseDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewNewResponseDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewNewResponseDefinitionSort struct {
	// Column identifier to sort by.
	Column string `json:"column" api:"required"`
	// Sort direction.
	Direction EvaluationViewNewResponseDefinitionSortDirection `json:"direction" api:"required"`
	JSON      evaluationViewNewResponseDefinitionSortJSON      `json:"-"`
}

// evaluationViewNewResponseDefinitionSortJSON contains the JSON metadata for the
// struct [EvaluationViewNewResponseDefinitionSort]
type evaluationViewNewResponseDefinitionSortJSON struct {
	Column      apijson.Field
	Direction   apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewNewResponseDefinitionSort) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewNewResponseDefinitionSortJSON) RawJSON() string {
	return r.raw
}

// Sort direction.
type EvaluationViewNewResponseDefinitionSortDirection string

const (
	EvaluationViewNewResponseDefinitionSortDirectionAsc  EvaluationViewNewResponseDefinitionSortDirection = "asc"
	EvaluationViewNewResponseDefinitionSortDirectionDesc EvaluationViewNewResponseDefinitionSortDirection = "desc"
)

func (r EvaluationViewNewResponseDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewNewResponseDefinitionSortDirectionAsc, EvaluationViewNewResponseDefinitionSortDirectionDesc:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type EvaluationViewNewResponseNamespace string

const (
	EvaluationViewNewResponseNamespaceWandb EvaluationViewNewResponseNamespace = "wandb"
)

func (r EvaluationViewNewResponseNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewNewResponseNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewUpdateResponse struct {
	Attributes       map[string]interface{}                 `json:"attributes"         api:"required"`
	CreatedAt        time.Time                              `json:"created_at"         api:"required" format:"date-time"`
	Definition       EvaluationViewUpdateResponseDefinition `json:"definition"         api:"required"`
	EvaluationViewID string                                 `json:"evaluation_view_id" api:"required" format:"uuid"`
	Name             string                                 `json:"name"               api:"required"`
	// Namespace that assigned the scope reference.
	Namespace EvaluationViewUpdateResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                                `json:"scope_ref"  api:"required"`
	UpdatedAt time.Time                             `json:"updated_at" api:"required" format:"date-time"`
	// Most recent time the calling user opened, created, or saved this view. Populated
	// when listing by recent usage.
	LastUsedAt time.Time                        `json:"last_used_at" format:"date-time"`
	JSON       evaluationViewUpdateResponseJSON `json:"-"`
}

// evaluationViewUpdateResponseJSON contains the JSON metadata for the struct
// [EvaluationViewUpdateResponse]
type evaluationViewUpdateResponseJSON struct {
	Attributes       apijson.Field
	CreatedAt        apijson.Field
	Definition       apijson.Field
	EvaluationViewID apijson.Field
	Name             apijson.Field
	Namespace        apijson.Field
	ScopeRef         apijson.Field
	UpdatedAt        apijson.Field
	LastUsedAt       apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewUpdateResponseDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns EvaluationViewUpdateResponseDefinitionColumns `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters EvaluationViewUpdateResponseDefinitionFilters `json:"filters"`
	// Row and column grouping configuration.
	Grouping EvaluationViewUpdateResponseDefinitionGrouping `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics EvaluationViewUpdateResponseDefinitionMetrics `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort []EvaluationViewUpdateResponseDefinitionSort `json:"sort" api:"nullable"`
	JSON evaluationViewUpdateResponseDefinitionJSON   `json:"-"`
}

// evaluationViewUpdateResponseDefinitionJSON contains the JSON metadata for the
// struct [EvaluationViewUpdateResponseDefinition]
type evaluationViewUpdateResponseDefinitionJSON struct {
	Columns     apijson.Field
	Filters     apijson.Field
	Grouping    apijson.Field
	Metrics     apijson.Field
	Sort        apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinition) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionJSON) RawJSON() string {
	return r.raw
}

// Column visibility, order, and pinning configuration.
type EvaluationViewUpdateResponseDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden []string `json:"hidden" api:"nullable"`
	// Ordered list of column identifiers.
	Order []string `json:"order" api:"nullable"`
	// Column identifiers pinned in place.
	Pinned []string                                          `json:"pinned" api:"nullable"`
	JSON   evaluationViewUpdateResponseDefinitionColumnsJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionColumnsJSON contains the JSON metadata for
// the struct [EvaluationViewUpdateResponseDefinitionColumns]
type evaluationViewUpdateResponseDefinitionColumnsJSON struct {
	Hidden      apijson.Field
	Order       apijson.Field
	Pinned      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionColumns) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionColumnsJSON) RawJSON() string {
	return r.raw
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewUpdateResponseDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters []EvaluationViewUpdateResponseDefinitionFiltersAttributeFilter `json:"attribute_filters" api:"nullable"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter time.Time `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore time.Time `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs []string `json:"dataset_ids" api:"nullable" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters []EvaluationViewUpdateResponseDefinitionFiltersMetricFilter `json:"metric_filters" api:"nullable"`
	// Case-insensitive substring matched against evaluation names.
	NameContains string `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly bool `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags []string                                          `json:"tags" api:"nullable"`
	JSON evaluationViewUpdateResponseDefinitionFiltersJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionFiltersJSON contains the JSON metadata for
// the struct [EvaluationViewUpdateResponseDefinitionFilters]
type evaluationViewUpdateResponseDefinitionFiltersJSON struct {
	AttributeFilters apijson.Field
	CreatedAfter     apijson.Field
	CreatedBefore    apijson.Field
	DatasetIDs       apijson.Field
	MetricFilters    apijson.Field
	NameContains     apijson.Field
	OwnOnly          apijson.Field
	Tags             apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionFilters) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionFiltersJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewUpdateResponseDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field string `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values []string                                                         `json:"values" api:"required"`
	JSON   evaluationViewUpdateResponseDefinitionFiltersAttributeFilterJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionFiltersAttributeFilterJSON contains the
// JSON metadata for the struct
// [EvaluationViewUpdateResponseDefinitionFiltersAttributeFilter]
type evaluationViewUpdateResponseDefinitionFiltersAttributeFilterJSON struct {
	Field       apijson.Field
	Values      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionFiltersAttributeFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionFiltersAttributeFilterJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewUpdateResponseDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric string `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max float64 `json:"max"`
	// Inclusive lower bound for the metric value.
	Min  float64                                                       `json:"min"`
	JSON evaluationViewUpdateResponseDefinitionFiltersMetricFilterJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionFiltersMetricFilterJSON contains the JSON
// metadata for the struct
// [EvaluationViewUpdateResponseDefinitionFiltersMetricFilter]
type evaluationViewUpdateResponseDefinitionFiltersMetricFilterJSON struct {
	Metric      apijson.Field
	Max         apijson.Field
	Min         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionFiltersMetricFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionFiltersMetricFilterJSON) RawJSON() string {
	return r.raw
}

// Row and column grouping configuration.
type EvaluationViewUpdateResponseDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy string `json:"column_group_by" api:"nullable"`
	// Ordered fields used to group experiment rows.
	RowGroupBy []string                                           `json:"row_group_by" api:"nullable"`
	JSON       evaluationViewUpdateResponseDefinitionGroupingJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionGroupingJSON contains the JSON metadata
// for the struct [EvaluationViewUpdateResponseDefinitionGrouping]
type evaluationViewUpdateResponseDefinitionGroupingJSON struct {
	ColumnGroupBy apijson.Field
	RowGroupBy    apijson.Field
	raw           string
	ExtraFields   map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionGrouping) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionGroupingJSON) RawJSON() string {
	return r.raw
}

// Default and per-metric display and aggregation settings.
type EvaluationViewUpdateResponseDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings []EvaluationViewUpdateResponseDefinitionMetricsSetting `json:"settings" api:"nullable"`
	JSON     evaluationViewUpdateResponseDefinitionMetricsJSON      `json:"-"`
}

// evaluationViewUpdateResponseDefinitionMetricsJSON contains the JSON metadata for
// the struct [EvaluationViewUpdateResponseDefinitionMetrics]
type evaluationViewUpdateResponseDefinitionMetricsJSON struct {
	DefaultAggregation apijson.Field
	Settings           apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionMetrics) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionMetricsJSON) RawJSON() string {
	return r.raw
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMean   EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationSum    EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMin    EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMax    EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationCount  EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationStddev EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMean,
		EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationSum,
		EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMin,
		EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationMax,
		EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationCount,
		EvaluationViewUpdateResponseDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewUpdateResponseDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name string `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter bool `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScores `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK int64                                                    `json:"pass_at_k"`
	JSON    evaluationViewUpdateResponseDefinitionMetricsSettingJSON `json:"-"`
}

// evaluationViewUpdateResponseDefinitionMetricsSettingJSON contains the JSON
// metadata for the struct [EvaluationViewUpdateResponseDefinitionMetricsSetting]
type evaluationViewUpdateResponseDefinitionMetricsSettingJSON struct {
	Name           apijson.Field
	Aggregation    apijson.Field
	HigherIsBetter apijson.Field
	MissingScores  apijson.Field
	PassAtK        apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionMetricsSetting) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionMetricsSettingJSON) RawJSON() string {
	return r.raw
}

// Aggregation mode for this metric.
type EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMean    EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationSum     EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMin     EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMax     EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationCount   EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationStddev  EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationPassAtK EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMean,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationSum,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMin,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationMax,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationCount,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScoresSkip EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScoresZero EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewUpdateResponseDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewUpdateResponseDefinitionSort struct {
	// Column identifier to sort by.
	Column string `json:"column" api:"required"`
	// Sort direction.
	Direction EvaluationViewUpdateResponseDefinitionSortDirection `json:"direction" api:"required"`
	JSON      evaluationViewUpdateResponseDefinitionSortJSON      `json:"-"`
}

// evaluationViewUpdateResponseDefinitionSortJSON contains the JSON metadata for
// the struct [EvaluationViewUpdateResponseDefinitionSort]
type evaluationViewUpdateResponseDefinitionSortJSON struct {
	Column      apijson.Field
	Direction   apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewUpdateResponseDefinitionSort) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewUpdateResponseDefinitionSortJSON) RawJSON() string {
	return r.raw
}

// Sort direction.
type EvaluationViewUpdateResponseDefinitionSortDirection string

const (
	EvaluationViewUpdateResponseDefinitionSortDirectionAsc  EvaluationViewUpdateResponseDefinitionSortDirection = "asc"
	EvaluationViewUpdateResponseDefinitionSortDirectionDesc EvaluationViewUpdateResponseDefinitionSortDirection = "desc"
)

func (r EvaluationViewUpdateResponseDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateResponseDefinitionSortDirectionAsc,
		EvaluationViewUpdateResponseDefinitionSortDirectionDesc:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type EvaluationViewUpdateResponseNamespace string

const (
	EvaluationViewUpdateResponseNamespaceWandb EvaluationViewUpdateResponseNamespace = "wandb"
)

func (r EvaluationViewUpdateResponseNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateResponseNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewListResponse struct {
	EvaluationViews []EvaluationViewListResponseEvaluationView `json:"evaluation_views" api:"required"`
	NextCursor      string                                     `json:"next_cursor"`
	JSON            evaluationViewListResponseJSON             `json:"-"`
}

// evaluationViewListResponseJSON contains the JSON metadata for the struct
// [EvaluationViewListResponse]
type evaluationViewListResponseJSON struct {
	EvaluationViews apijson.Field
	NextCursor      apijson.Field
	raw             string
	ExtraFields     map[string]apijson.Field
}

func (r *EvaluationViewListResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewListResponseEvaluationView struct {
	Attributes       map[string]interface{}                              `json:"attributes"         api:"required"`
	CreatedAt        time.Time                                           `json:"created_at"         api:"required" format:"date-time"`
	Definition       EvaluationViewListResponseEvaluationViewsDefinition `json:"definition"         api:"required"`
	EvaluationViewID string                                              `json:"evaluation_view_id" api:"required" format:"uuid"`
	Name             string                                              `json:"name"               api:"required"`
	// Namespace that assigned the scope reference.
	Namespace EvaluationViewListResponseEvaluationViewsNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                                             `json:"scope_ref"  api:"required"`
	UpdatedAt time.Time                                          `json:"updated_at" api:"required" format:"date-time"`
	// Most recent time the calling user opened, created, or saved this view. Populated
	// when listing by recent usage.
	LastUsedAt time.Time                                    `json:"last_used_at" format:"date-time"`
	JSON       evaluationViewListResponseEvaluationViewJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewJSON contains the JSON metadata for the
// struct [EvaluationViewListResponseEvaluationView]
type evaluationViewListResponseEvaluationViewJSON struct {
	Attributes       apijson.Field
	CreatedAt        apijson.Field
	Definition       apijson.Field
	EvaluationViewID apijson.Field
	Name             apijson.Field
	Namespace        apijson.Field
	ScopeRef         apijson.Field
	UpdatedAt        apijson.Field
	LastUsedAt       apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationView) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewListResponseEvaluationViewsDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns EvaluationViewListResponseEvaluationViewsDefinitionColumns `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters EvaluationViewListResponseEvaluationViewsDefinitionFilters `json:"filters"`
	// Row and column grouping configuration.
	Grouping EvaluationViewListResponseEvaluationViewsDefinitionGrouping `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics EvaluationViewListResponseEvaluationViewsDefinitionMetrics `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort []EvaluationViewListResponseEvaluationViewsDefinitionSort `json:"sort" api:"nullable"`
	JSON evaluationViewListResponseEvaluationViewsDefinitionJSON   `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionJSON contains the JSON
// metadata for the struct [EvaluationViewListResponseEvaluationViewsDefinition]
type evaluationViewListResponseEvaluationViewsDefinitionJSON struct {
	Columns     apijson.Field
	Filters     apijson.Field
	Grouping    apijson.Field
	Metrics     apijson.Field
	Sort        apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinition) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionJSON) RawJSON() string {
	return r.raw
}

// Column visibility, order, and pinning configuration.
type EvaluationViewListResponseEvaluationViewsDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden []string `json:"hidden" api:"nullable"`
	// Ordered list of column identifiers.
	Order []string `json:"order" api:"nullable"`
	// Column identifiers pinned in place.
	Pinned []string                                                       `json:"pinned" api:"nullable"`
	JSON   evaluationViewListResponseEvaluationViewsDefinitionColumnsJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionColumnsJSON contains the JSON
// metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionColumns]
type evaluationViewListResponseEvaluationViewsDefinitionColumnsJSON struct {
	Hidden      apijson.Field
	Order       apijson.Field
	Pinned      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionColumns) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionColumnsJSON) RawJSON() string {
	return r.raw
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewListResponseEvaluationViewsDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters []EvaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilter `json:"attribute_filters" api:"nullable"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter time.Time `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore time.Time `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs []string `json:"dataset_ids" api:"nullable" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters []EvaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilter `json:"metric_filters" api:"nullable"`
	// Case-insensitive substring matched against evaluation names.
	NameContains string `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly bool `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags []string                                                       `json:"tags" api:"nullable"`
	JSON evaluationViewListResponseEvaluationViewsDefinitionFiltersJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionFiltersJSON contains the JSON
// metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionFilters]
type evaluationViewListResponseEvaluationViewsDefinitionFiltersJSON struct {
	AttributeFilters apijson.Field
	CreatedAfter     apijson.Field
	CreatedBefore    apijson.Field
	DatasetIDs       apijson.Field
	MetricFilters    apijson.Field
	NameContains     apijson.Field
	OwnOnly          apijson.Field
	Tags             apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionFilters) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionFiltersJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field string `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values []string                                                                      `json:"values" api:"required"`
	JSON   evaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilterJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilterJSON
// contains the JSON metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilter]
type evaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilterJSON struct {
	Field       apijson.Field
	Values      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilter) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionFiltersAttributeFilterJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric string `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max float64 `json:"max"`
	// Inclusive lower bound for the metric value.
	Min  float64                                                                    `json:"min"`
	JSON evaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilterJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilterJSON
// contains the JSON metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilter]
type evaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilterJSON struct {
	Metric      apijson.Field
	Max         apijson.Field
	Min         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilter) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionFiltersMetricFilterJSON) RawJSON() string {
	return r.raw
}

// Row and column grouping configuration.
type EvaluationViewListResponseEvaluationViewsDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy string `json:"column_group_by" api:"nullable"`
	// Ordered fields used to group experiment rows.
	RowGroupBy []string                                                        `json:"row_group_by" api:"nullable"`
	JSON       evaluationViewListResponseEvaluationViewsDefinitionGroupingJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionGroupingJSON contains the
// JSON metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionGrouping]
type evaluationViewListResponseEvaluationViewsDefinitionGroupingJSON struct {
	ColumnGroupBy apijson.Field
	RowGroupBy    apijson.Field
	raw           string
	ExtraFields   map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionGrouping) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionGroupingJSON) RawJSON() string {
	return r.raw
}

// Default and per-metric display and aggregation settings.
type EvaluationViewListResponseEvaluationViewsDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings []EvaluationViewListResponseEvaluationViewsDefinitionMetricsSetting `json:"settings" api:"nullable"`
	JSON     evaluationViewListResponseEvaluationViewsDefinitionMetricsJSON      `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionMetricsJSON contains the JSON
// metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionMetrics]
type evaluationViewListResponseEvaluationViewsDefinitionMetricsJSON struct {
	DefaultAggregation apijson.Field
	Settings           apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionMetrics) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionMetricsJSON) RawJSON() string {
	return r.raw
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMean   EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationSum    EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMin    EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMax    EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationCount  EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationStddev EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMean,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationSum,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMin,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationMax,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationCount,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewListResponseEvaluationViewsDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name string `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter bool `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScores `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK int64                                                                 `json:"pass_at_k"`
	JSON    evaluationViewListResponseEvaluationViewsDefinitionMetricsSettingJSON `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionMetricsSettingJSON contains
// the JSON metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionMetricsSetting]
type evaluationViewListResponseEvaluationViewsDefinitionMetricsSettingJSON struct {
	Name           apijson.Field
	Aggregation    apijson.Field
	HigherIsBetter apijson.Field
	MissingScores  apijson.Field
	PassAtK        apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionMetricsSetting) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionMetricsSettingJSON) RawJSON() string {
	return r.raw
}

// Aggregation mode for this metric.
type EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMean    EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationSum     EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMin     EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMax     EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationCount   EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationStddev  EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationPassAtK EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMean,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationSum,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMin,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationMax,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationCount,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScoresSkip EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScoresZero EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewListResponseEvaluationViewsDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewListResponseEvaluationViewsDefinitionSort struct {
	// Column identifier to sort by.
	Column string `json:"column" api:"required"`
	// Sort direction.
	Direction EvaluationViewListResponseEvaluationViewsDefinitionSortDirection `json:"direction" api:"required"`
	JSON      evaluationViewListResponseEvaluationViewsDefinitionSortJSON      `json:"-"`
}

// evaluationViewListResponseEvaluationViewsDefinitionSortJSON contains the JSON
// metadata for the struct
// [EvaluationViewListResponseEvaluationViewsDefinitionSort]
type evaluationViewListResponseEvaluationViewsDefinitionSortJSON struct {
	Column      apijson.Field
	Direction   apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListResponseEvaluationViewsDefinitionSort) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListResponseEvaluationViewsDefinitionSortJSON) RawJSON() string {
	return r.raw
}

// Sort direction.
type EvaluationViewListResponseEvaluationViewsDefinitionSortDirection string

const (
	EvaluationViewListResponseEvaluationViewsDefinitionSortDirectionAsc  EvaluationViewListResponseEvaluationViewsDefinitionSortDirection = "asc"
	EvaluationViewListResponseEvaluationViewsDefinitionSortDirectionDesc EvaluationViewListResponseEvaluationViewsDefinitionSortDirection = "desc"
)

func (r EvaluationViewListResponseEvaluationViewsDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewListResponseEvaluationViewsDefinitionSortDirectionAsc,
		EvaluationViewListResponseEvaluationViewsDefinitionSortDirectionDesc:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type EvaluationViewListResponseEvaluationViewsNamespace string

const (
	EvaluationViewListResponseEvaluationViewsNamespaceWandb EvaluationViewListResponseEvaluationViewsNamespace = "wandb"
)

func (r EvaluationViewListResponseEvaluationViewsNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewListResponseEvaluationViewsNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewGetResponse struct {
	Attributes       map[string]interface{}              `json:"attributes"         api:"required"`
	CreatedAt        time.Time                           `json:"created_at"         api:"required" format:"date-time"`
	Definition       EvaluationViewGetResponseDefinition `json:"definition"         api:"required"`
	EvaluationViewID string                              `json:"evaluation_view_id" api:"required" format:"uuid"`
	Name             string                              `json:"name"               api:"required"`
	// Namespace that assigned the scope reference.
	Namespace EvaluationViewGetResponseNamespace `json:"namespace"  api:"required"`
	ScopeRef  string                             `json:"scope_ref"  api:"required"`
	UpdatedAt time.Time                          `json:"updated_at" api:"required" format:"date-time"`
	// Most recent time the calling user opened, created, or saved this view. Populated
	// when listing by recent usage.
	LastUsedAt time.Time                     `json:"last_used_at" format:"date-time"`
	JSON       evaluationViewGetResponseJSON `json:"-"`
}

// evaluationViewGetResponseJSON contains the JSON metadata for the struct
// [EvaluationViewGetResponse]
type evaluationViewGetResponseJSON struct {
	Attributes       apijson.Field
	CreatedAt        apijson.Field
	Definition       apijson.Field
	EvaluationViewID apijson.Field
	Name             apijson.Field
	Namespace        apijson.Field
	ScopeRef         apijson.Field
	UpdatedAt        apijson.Field
	LastUsedAt       apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewGetResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewGetResponseDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns EvaluationViewGetResponseDefinitionColumns `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters EvaluationViewGetResponseDefinitionFilters `json:"filters"`
	// Row and column grouping configuration.
	Grouping EvaluationViewGetResponseDefinitionGrouping `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics EvaluationViewGetResponseDefinitionMetrics `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort []EvaluationViewGetResponseDefinitionSort `json:"sort" api:"nullable"`
	JSON evaluationViewGetResponseDefinitionJSON   `json:"-"`
}

// evaluationViewGetResponseDefinitionJSON contains the JSON metadata for the
// struct [EvaluationViewGetResponseDefinition]
type evaluationViewGetResponseDefinitionJSON struct {
	Columns     apijson.Field
	Filters     apijson.Field
	Grouping    apijson.Field
	Metrics     apijson.Field
	Sort        apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinition) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionJSON) RawJSON() string {
	return r.raw
}

// Column visibility, order, and pinning configuration.
type EvaluationViewGetResponseDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden []string `json:"hidden" api:"nullable"`
	// Ordered list of column identifiers.
	Order []string `json:"order" api:"nullable"`
	// Column identifiers pinned in place.
	Pinned []string                                       `json:"pinned" api:"nullable"`
	JSON   evaluationViewGetResponseDefinitionColumnsJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionColumnsJSON contains the JSON metadata for
// the struct [EvaluationViewGetResponseDefinitionColumns]
type evaluationViewGetResponseDefinitionColumnsJSON struct {
	Hidden      apijson.Field
	Order       apijson.Field
	Pinned      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionColumns) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionColumnsJSON) RawJSON() string {
	return r.raw
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewGetResponseDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters []EvaluationViewGetResponseDefinitionFiltersAttributeFilter `json:"attribute_filters" api:"nullable"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter time.Time `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore time.Time `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs []string `json:"dataset_ids" api:"nullable" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters []EvaluationViewGetResponseDefinitionFiltersMetricFilter `json:"metric_filters" api:"nullable"`
	// Case-insensitive substring matched against evaluation names.
	NameContains string `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly bool `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags []string                                       `json:"tags" api:"nullable"`
	JSON evaluationViewGetResponseDefinitionFiltersJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionFiltersJSON contains the JSON metadata for
// the struct [EvaluationViewGetResponseDefinitionFilters]
type evaluationViewGetResponseDefinitionFiltersJSON struct {
	AttributeFilters apijson.Field
	CreatedAfter     apijson.Field
	CreatedBefore    apijson.Field
	DatasetIDs       apijson.Field
	MetricFilters    apijson.Field
	NameContains     apijson.Field
	OwnOnly          apijson.Field
	Tags             apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionFilters) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionFiltersJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewGetResponseDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field string `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values []string                                                      `json:"values" api:"required"`
	JSON   evaluationViewGetResponseDefinitionFiltersAttributeFilterJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionFiltersAttributeFilterJSON contains the JSON
// metadata for the struct
// [EvaluationViewGetResponseDefinitionFiltersAttributeFilter]
type evaluationViewGetResponseDefinitionFiltersAttributeFilterJSON struct {
	Field       apijson.Field
	Values      apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionFiltersAttributeFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionFiltersAttributeFilterJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewGetResponseDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric string `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max float64 `json:"max"`
	// Inclusive lower bound for the metric value.
	Min  float64                                                    `json:"min"`
	JSON evaluationViewGetResponseDefinitionFiltersMetricFilterJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionFiltersMetricFilterJSON contains the JSON
// metadata for the struct [EvaluationViewGetResponseDefinitionFiltersMetricFilter]
type evaluationViewGetResponseDefinitionFiltersMetricFilterJSON struct {
	Metric      apijson.Field
	Max         apijson.Field
	Min         apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionFiltersMetricFilter) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionFiltersMetricFilterJSON) RawJSON() string {
	return r.raw
}

// Row and column grouping configuration.
type EvaluationViewGetResponseDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy string `json:"column_group_by" api:"nullable"`
	// Ordered fields used to group experiment rows.
	RowGroupBy []string                                        `json:"row_group_by" api:"nullable"`
	JSON       evaluationViewGetResponseDefinitionGroupingJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionGroupingJSON contains the JSON metadata for
// the struct [EvaluationViewGetResponseDefinitionGrouping]
type evaluationViewGetResponseDefinitionGroupingJSON struct {
	ColumnGroupBy apijson.Field
	RowGroupBy    apijson.Field
	raw           string
	ExtraFields   map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionGrouping) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionGroupingJSON) RawJSON() string {
	return r.raw
}

// Default and per-metric display and aggregation settings.
type EvaluationViewGetResponseDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation EvaluationViewGetResponseDefinitionMetricsDefaultAggregation `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings []EvaluationViewGetResponseDefinitionMetricsSetting `json:"settings" api:"nullable"`
	JSON     evaluationViewGetResponseDefinitionMetricsJSON      `json:"-"`
}

// evaluationViewGetResponseDefinitionMetricsJSON contains the JSON metadata for
// the struct [EvaluationViewGetResponseDefinitionMetrics]
type evaluationViewGetResponseDefinitionMetricsJSON struct {
	DefaultAggregation apijson.Field
	Settings           apijson.Field
	raw                string
	ExtraFields        map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionMetrics) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionMetricsJSON) RawJSON() string {
	return r.raw
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewGetResponseDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMean   EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationSum    EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMin    EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMax    EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationCount  EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewGetResponseDefinitionMetricsDefaultAggregationStddev EvaluationViewGetResponseDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewGetResponseDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMean,
		EvaluationViewGetResponseDefinitionMetricsDefaultAggregationSum,
		EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMin,
		EvaluationViewGetResponseDefinitionMetricsDefaultAggregationMax,
		EvaluationViewGetResponseDefinitionMetricsDefaultAggregationCount,
		EvaluationViewGetResponseDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewGetResponseDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name string `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation EvaluationViewGetResponseDefinitionMetricsSettingsAggregation `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter bool `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores EvaluationViewGetResponseDefinitionMetricsSettingsMissingScores `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK int64                                                 `json:"pass_at_k"`
	JSON    evaluationViewGetResponseDefinitionMetricsSettingJSON `json:"-"`
}

// evaluationViewGetResponseDefinitionMetricsSettingJSON contains the JSON metadata
// for the struct [EvaluationViewGetResponseDefinitionMetricsSetting]
type evaluationViewGetResponseDefinitionMetricsSettingJSON struct {
	Name           apijson.Field
	Aggregation    apijson.Field
	HigherIsBetter apijson.Field
	MissingScores  apijson.Field
	PassAtK        apijson.Field
	raw            string
	ExtraFields    map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionMetricsSetting) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionMetricsSettingJSON) RawJSON() string {
	return r.raw
}

// Aggregation mode for this metric.
type EvaluationViewGetResponseDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMean    EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationSum     EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMin     EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMax     EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationCount   EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationStddev  EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewGetResponseDefinitionMetricsSettingsAggregationPassAtK EvaluationViewGetResponseDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewGetResponseDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMean,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationSum,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMin,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationMax,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationCount,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewGetResponseDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewGetResponseDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewGetResponseDefinitionMetricsSettingsMissingScoresSkip EvaluationViewGetResponseDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewGetResponseDefinitionMetricsSettingsMissingScoresZero EvaluationViewGetResponseDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewGetResponseDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewGetResponseDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewGetResponseDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewGetResponseDefinitionSort struct {
	// Column identifier to sort by.
	Column string `json:"column" api:"required"`
	// Sort direction.
	Direction EvaluationViewGetResponseDefinitionSortDirection `json:"direction" api:"required"`
	JSON      evaluationViewGetResponseDefinitionSortJSON      `json:"-"`
}

// evaluationViewGetResponseDefinitionSortJSON contains the JSON metadata for the
// struct [EvaluationViewGetResponseDefinitionSort]
type evaluationViewGetResponseDefinitionSortJSON struct {
	Column      apijson.Field
	Direction   apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewGetResponseDefinitionSort) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewGetResponseDefinitionSortJSON) RawJSON() string {
	return r.raw
}

// Sort direction.
type EvaluationViewGetResponseDefinitionSortDirection string

const (
	EvaluationViewGetResponseDefinitionSortDirectionAsc  EvaluationViewGetResponseDefinitionSortDirection = "asc"
	EvaluationViewGetResponseDefinitionSortDirectionDesc EvaluationViewGetResponseDefinitionSortDirection = "desc"
)

func (r EvaluationViewGetResponseDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewGetResponseDefinitionSortDirectionAsc, EvaluationViewGetResponseDefinitionSortDirectionDesc:
		return true
	}
	return false
}

// Namespace that assigned the scope reference.
type EvaluationViewGetResponseNamespace string

const (
	EvaluationViewGetResponseNamespaceWandb EvaluationViewGetResponseNamespace = "wandb"
)

func (r EvaluationViewGetResponseNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewGetResponseNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewListEvaluationsResponse struct {
	Evaluations []EvaluationViewListEvaluationsResponseEvaluation `json:"evaluations" api:"required"`
	NextCursor  string                                            `json:"next_cursor"`
	JSON        evaluationViewListEvaluationsResponseJSON         `json:"-"`
}

// evaluationViewListEvaluationsResponseJSON contains the JSON metadata for the
// struct [EvaluationViewListEvaluationsResponse]
type evaluationViewListEvaluationsResponseJSON struct {
	Evaluations apijson.Field
	NextCursor  apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListEvaluationsResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListEvaluationsResponseJSON) RawJSON() string {
	return r.raw
}

type EvaluationViewListEvaluationsResponseEvaluation struct {
	Attributes   map[string]interface{} `json:"attributes"    api:"required"`
	EvaluationID string                 `json:"evaluation_id" api:"required" format:"uuid"`
	Name         string                 `json:"name"          api:"required"`
	// Namespace that assigned the scope reference.
	Namespace         EvaluationViewListEvaluationsResponseEvaluationsNamespace         `json:"namespace"           api:"required"`
	PrimaryTargetKind EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKind `json:"primary_target_kind" api:"required"`
	ScopeRef          string                                                            `json:"scope_ref"           api:"required"`
	Source            EvaluationViewListEvaluationsResponseEvaluationsSource            `json:"source"              api:"required"`
	JSON              evaluationViewListEvaluationsResponseEvaluationJSON               `json:"-"`
}

// evaluationViewListEvaluationsResponseEvaluationJSON contains the JSON metadata
// for the struct [EvaluationViewListEvaluationsResponseEvaluation]
type evaluationViewListEvaluationsResponseEvaluationJSON struct {
	Attributes        apijson.Field
	EvaluationID      apijson.Field
	Name              apijson.Field
	Namespace         apijson.Field
	PrimaryTargetKind apijson.Field
	ScopeRef          apijson.Field
	Source            apijson.Field
	raw               string
	ExtraFields       map[string]apijson.Field
}

func (r *EvaluationViewListEvaluationsResponseEvaluation) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListEvaluationsResponseEvaluationJSON) RawJSON() string {
	return r.raw
}

// Namespace that assigned the scope reference.
type EvaluationViewListEvaluationsResponseEvaluationsNamespace string

const (
	EvaluationViewListEvaluationsResponseEvaluationsNamespaceWandb EvaluationViewListEvaluationsResponseEvaluationsNamespace = "wandb"
)

func (r EvaluationViewListEvaluationsResponseEvaluationsNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewListEvaluationsResponseEvaluationsNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKind string

const (
	EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKindCase       EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKind = "case"
	EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKindTrajectory EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKind = "trajectory"
)

func (r EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKind) IsKnown() bool {
	switch r {
	case EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKindCase,
		EvaluationViewListEvaluationsResponseEvaluationsPrimaryTargetKindTrajectory:
		return true
	}
	return false
}

type EvaluationViewListEvaluationsResponseEvaluationsSource struct {
	Kind             EvaluationViewListEvaluationsResponseEvaluationsSourceKind `json:"kind"               api:"required"`
	DatasetID        string                                                     `json:"dataset_id"                        format:"uuid"`
	DatasetVersionID string                                                     `json:"dataset_version_id"                format:"uuid"`
	JSON             evaluationViewListEvaluationsResponseEvaluationsSourceJSON `json:"-"`
	union            EvaluationViewListEvaluationsResponseEvaluationsSourceUnion
}

// evaluationViewListEvaluationsResponseEvaluationsSourceJSON contains the JSON
// metadata for the struct [EvaluationViewListEvaluationsResponseEvaluationsSource]
type evaluationViewListEvaluationsResponseEvaluationsSourceJSON struct {
	Kind             apijson.Field
	DatasetID        apijson.Field
	DatasetVersionID apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r evaluationViewListEvaluationsResponseEvaluationsSourceJSON) RawJSON() string {
	return r.raw
}

func (r *EvaluationViewListEvaluationsResponseEvaluationsSource) UnmarshalJSON(data []byte) (err error) {
	*r = EvaluationViewListEvaluationsResponseEvaluationsSource{}
	err = apijson.UnmarshalRoot(data, &r.union)
	if err != nil {
		return err
	}
	return apijson.Port(r.union, &r)
}

// AsUnion returns a [EvaluationViewListEvaluationsResponseEvaluationsSourceUnion]
// interface which you can cast to the specific types for more type safety.
//
// Possible runtime types of the union are
// [EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource],
// [EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource].
func (r EvaluationViewListEvaluationsResponseEvaluationsSource) AsUnion() EvaluationViewListEvaluationsResponseEvaluationsSourceUnion {
	return r.union
}

// Union satisfied by
// [EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource] or
// [EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource].
type EvaluationViewListEvaluationsResponseEvaluationsSourceUnion interface {
	implementsEvaluationViewListEvaluationsResponseEvaluationsSource()
}

func init() {
	apijson.RegisterUnion(
		reflect.TypeOf((*EvaluationViewListEvaluationsResponseEvaluationsSourceUnion)(nil)).Elem(),
		"kind",
		apijson.UnionVariant{
			TypeFilter: gjson.JSON,
			Type: reflect.TypeOf(
				EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource{},
			),
			DiscriminatorValue: "fixed",
		},
		apijson.UnionVariant{
			TypeFilter: gjson.JSON,
			Type: reflect.TypeOf(
				EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource{},
			),
			DiscriminatorValue: "live",
		},
	)
}

type EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource struct {
	DatasetVersionID string                                                                          `json:"dataset_version_id" api:"required" format:"uuid"`
	Kind             EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKind `json:"kind"               api:"required"`
	JSON             evaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceJSON `json:"-"`
}

// evaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceJSON
// contains the JSON metadata for the struct
// [EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource]
type evaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceJSON struct {
	DatasetVersionID apijson.Field
	Kind             apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceJSON) RawJSON() string {
	return r.raw
}

func (r EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSource) implementsEvaluationViewListEvaluationsResponseEvaluationsSource() {
}

type EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKind string

const (
	EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKindFixed EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKind = "fixed"
)

func (r EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKind) IsKnown() bool {
	switch r {
	case EvaluationViewListEvaluationsResponseEvaluationsSourceFixedEvaluationSourceKindFixed:
		return true
	}
	return false
}

type EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource struct {
	DatasetID string                                                                         `json:"dataset_id" api:"required" format:"uuid"`
	Kind      EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKind `json:"kind"       api:"required"`
	JSON      evaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceJSON `json:"-"`
}

// evaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceJSON
// contains the JSON metadata for the struct
// [EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource]
type evaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceJSON struct {
	DatasetID   apijson.Field
	Kind        apijson.Field
	raw         string
	ExtraFields map[string]apijson.Field
}

func (r *EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource) UnmarshalJSON(
	data []byte,
) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceJSON) RawJSON() string {
	return r.raw
}

func (r EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSource) implementsEvaluationViewListEvaluationsResponseEvaluationsSource() {
}

type EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKind string

const (
	EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKindLive EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKind = "live"
)

func (r EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKind) IsKnown() bool {
	switch r {
	case EvaluationViewListEvaluationsResponseEvaluationsSourceLiveEvaluationSourceKindLive:
		return true
	}
	return false
}

type EvaluationViewListEvaluationsResponseEvaluationsSourceKind string

const (
	EvaluationViewListEvaluationsResponseEvaluationsSourceKindFixed EvaluationViewListEvaluationsResponseEvaluationsSourceKind = "fixed"
	EvaluationViewListEvaluationsResponseEvaluationsSourceKindLive  EvaluationViewListEvaluationsResponseEvaluationsSourceKind = "live"
)

func (r EvaluationViewListEvaluationsResponseEvaluationsSourceKind) IsKnown() bool {
	switch r {
	case EvaluationViewListEvaluationsResponseEvaluationsSourceKindFixed,
		EvaluationViewListEvaluationsResponseEvaluationsSourceKindLive:
		return true
	}
	return false
}

type EvaluationViewRecordUseResponse struct {
	EvaluationViewID string    `json:"evaluation_view_id" api:"required" format:"uuid"`
	LastUsedAt       time.Time `json:"last_used_at"       api:"required" format:"date-time"`
	// Namespace that assigned the scope reference.
	Namespace EvaluationViewRecordUseResponseNamespace `json:"namespace" api:"required"`
	ScopeRef  string                                   `json:"scope_ref" api:"required"`
	JSON      evaluationViewRecordUseResponseJSON      `json:"-"`
}

// evaluationViewRecordUseResponseJSON contains the JSON metadata for the struct
// [EvaluationViewRecordUseResponse]
type evaluationViewRecordUseResponseJSON struct {
	EvaluationViewID apijson.Field
	LastUsedAt       apijson.Field
	Namespace        apijson.Field
	ScopeRef         apijson.Field
	raw              string
	ExtraFields      map[string]apijson.Field
}

func (r *EvaluationViewRecordUseResponse) UnmarshalJSON(data []byte) (err error) {
	return apijson.UnmarshalRoot(data, r)
}

func (r evaluationViewRecordUseResponseJSON) RawJSON() string {
	return r.raw
}

// Namespace that assigned the scope reference.
type EvaluationViewRecordUseResponseNamespace string

const (
	EvaluationViewRecordUseResponseNamespaceWandb EvaluationViewRecordUseResponseNamespace = "wandb"
)

func (r EvaluationViewRecordUseResponseNamespace) IsKnown() bool {
	switch r {
	case EvaluationViewRecordUseResponseNamespaceWandb:
		return true
	}
	return false
}

type EvaluationViewNewParams struct {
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
	ScopeID    param.Field[string]                            `path:"scope_id" api:"required"`
	Definition param.Field[EvaluationViewNewParamsDefinition] `                api:"required" json:"definition"`
	// Display name for this project-shared view.
	Name param.Field[string] `json:"name" api:"required"`
	// Canonical JSON object for client presentation metadata.
	Attributes param.Field[map[string]interface{}] `json:"attributes"`
}

func (r EvaluationViewNewParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationViewNewParamsDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns param.Field[EvaluationViewNewParamsDefinitionColumns] `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters param.Field[EvaluationViewNewParamsDefinitionFilters] `json:"filters"`
	// Row and column grouping configuration.
	Grouping param.Field[EvaluationViewNewParamsDefinitionGrouping] `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics param.Field[EvaluationViewNewParamsDefinitionMetrics] `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort param.Field[[]EvaluationViewNewParamsDefinitionSort] `json:"sort"`
}

func (r EvaluationViewNewParamsDefinition) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Column visibility, order, and pinning configuration.
type EvaluationViewNewParamsDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden param.Field[[]string] `json:"hidden"`
	// Ordered list of column identifiers.
	Order param.Field[[]string] `json:"order"`
	// Column identifiers pinned in place.
	Pinned param.Field[[]string] `json:"pinned"`
}

func (r EvaluationViewNewParamsDefinitionColumns) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewNewParamsDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters param.Field[[]EvaluationViewNewParamsDefinitionFiltersAttributeFilter] `json:"attribute_filters"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter param.Field[time.Time] `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore param.Field[time.Time] `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs param.Field[[]string] `json:"dataset_ids" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters param.Field[[]EvaluationViewNewParamsDefinitionFiltersMetricFilter] `json:"metric_filters"`
	// Case-insensitive substring matched against evaluation names.
	NameContains param.Field[string] `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly param.Field[bool] `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags param.Field[[]string] `json:"tags"`
}

func (r EvaluationViewNewParamsDefinitionFilters) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationViewNewParamsDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field param.Field[string] `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values param.Field[[]string] `json:"values" api:"required"`
}

func (r EvaluationViewNewParamsDefinitionFiltersAttributeFilter) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationViewNewParamsDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric param.Field[string] `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max param.Field[float64] `json:"max"`
	// Inclusive lower bound for the metric value.
	Min param.Field[float64] `json:"min"`
}

func (r EvaluationViewNewParamsDefinitionFiltersMetricFilter) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Row and column grouping configuration.
type EvaluationViewNewParamsDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy param.Field[string] `json:"column_group_by"`
	// Ordered fields used to group experiment rows.
	RowGroupBy param.Field[[]string] `json:"row_group_by"`
}

func (r EvaluationViewNewParamsDefinitionGrouping) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Default and per-metric display and aggregation settings.
type EvaluationViewNewParamsDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation param.Field[EvaluationViewNewParamsDefinitionMetricsDefaultAggregation] `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings param.Field[[]EvaluationViewNewParamsDefinitionMetricsSetting] `json:"settings"`
}

func (r EvaluationViewNewParamsDefinitionMetrics) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewNewParamsDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMean   EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationSum    EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMin    EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMax    EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationCount  EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewNewParamsDefinitionMetricsDefaultAggregationStddev EvaluationViewNewParamsDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewNewParamsDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMean,
		EvaluationViewNewParamsDefinitionMetricsDefaultAggregationSum,
		EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMin,
		EvaluationViewNewParamsDefinitionMetricsDefaultAggregationMax,
		EvaluationViewNewParamsDefinitionMetricsDefaultAggregationCount,
		EvaluationViewNewParamsDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewNewParamsDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name param.Field[string] `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation param.Field[EvaluationViewNewParamsDefinitionMetricsSettingsAggregation] `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter param.Field[bool] `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores param.Field[EvaluationViewNewParamsDefinitionMetricsSettingsMissingScores] `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK param.Field[int64] `json:"pass_at_k"`
}

func (r EvaluationViewNewParamsDefinitionMetricsSetting) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Aggregation mode for this metric.
type EvaluationViewNewParamsDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMean    EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationSum     EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMin     EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMax     EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationCount   EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationStddev  EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewNewParamsDefinitionMetricsSettingsAggregationPassAtK EvaluationViewNewParamsDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewNewParamsDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMean,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationSum,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMin,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationMax,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationCount,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewNewParamsDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewNewParamsDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewNewParamsDefinitionMetricsSettingsMissingScoresSkip EvaluationViewNewParamsDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewNewParamsDefinitionMetricsSettingsMissingScoresZero EvaluationViewNewParamsDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewNewParamsDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewNewParamsDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewNewParamsDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewNewParamsDefinitionSort struct {
	// Column identifier to sort by.
	Column param.Field[string] `json:"column" api:"required"`
	// Sort direction.
	Direction param.Field[EvaluationViewNewParamsDefinitionSortDirection] `json:"direction" api:"required"`
}

func (r EvaluationViewNewParamsDefinitionSort) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Sort direction.
type EvaluationViewNewParamsDefinitionSortDirection string

const (
	EvaluationViewNewParamsDefinitionSortDirectionAsc  EvaluationViewNewParamsDefinitionSortDirection = "asc"
	EvaluationViewNewParamsDefinitionSortDirectionDesc EvaluationViewNewParamsDefinitionSortDirection = "desc"
)

func (r EvaluationViewNewParamsDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewNewParamsDefinitionSortDirectionAsc, EvaluationViewNewParamsDefinitionSortDirectionDesc:
		return true
	}
	return false
}

type EvaluationViewUpdateParams struct {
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
	// Replaces the saved view attributes as a whole object. Omit to keep them.
	Attributes param.Field[map[string]interface{}] `json:"attributes"`
	// Replaces the saved view definition as a whole object. Omit to keep it.
	Definition param.Field[EvaluationViewUpdateParamsDefinition] `json:"definition"`
	// Replaces the saved view name. Omit to keep it.
	Name param.Field[string] `json:"name"`
}

func (r EvaluationViewUpdateParams) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Replaces the saved view definition as a whole object. Omit to keep it.
type EvaluationViewUpdateParamsDefinition struct {
	// Column visibility, order, and pinning configuration.
	Columns param.Field[EvaluationViewUpdateParamsDefinitionColumns] `json:"columns"`
	// Dynamic run filters applied to evaluations in this scope.
	Filters param.Field[EvaluationViewUpdateParamsDefinitionFilters] `json:"filters"`
	// Row and column grouping configuration.
	Grouping param.Field[EvaluationViewUpdateParamsDefinitionGrouping] `json:"grouping"`
	// Default and per-metric display and aggregation settings.
	Metrics param.Field[EvaluationViewUpdateParamsDefinitionMetrics] `json:"metrics"`
	// Ordered sort criteria for the experiments table.
	Sort param.Field[[]EvaluationViewUpdateParamsDefinitionSort] `json:"sort"`
}

func (r EvaluationViewUpdateParamsDefinition) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Column visibility, order, and pinning configuration.
type EvaluationViewUpdateParamsDefinitionColumns struct {
	// Column identifiers hidden from display.
	Hidden param.Field[[]string] `json:"hidden"`
	// Ordered list of column identifiers.
	Order param.Field[[]string] `json:"order"`
	// Column identifiers pinned in place.
	Pinned param.Field[[]string] `json:"pinned"`
}

func (r EvaluationViewUpdateParamsDefinitionColumns) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Dynamic run filters applied to evaluations in this scope.
type EvaluationViewUpdateParamsDefinitionFilters struct {
	// Structured attribute filters combined with logical AND across fields.
	AttributeFilters param.Field[[]EvaluationViewUpdateParamsDefinitionFiltersAttributeFilter] `json:"attribute_filters"`
	// Keep only evaluations created after this UTC timestamp.
	CreatedAfter param.Field[time.Time] `json:"created_after" format:"date-time"`
	// Keep only evaluations created before this UTC timestamp.
	CreatedBefore param.Field[time.Time] `json:"created_before" format:"date-time"`
	// Keep only evaluations whose source dataset is in this list. Omit or leave empty
	// to include every dataset.
	DatasetIDs param.Field[[]string] `json:"dataset_ids" format:"uuid"`
	// Numeric metric range filters retained in the saved view configuration.
	MetricFilters param.Field[[]EvaluationViewUpdateParamsDefinitionFiltersMetricFilter] `json:"metric_filters"`
	// Case-insensitive substring matched against evaluation names.
	NameContains param.Field[string] `json:"name_contains"`
	// Keep only evaluations created by the calling user.
	OwnOnly param.Field[bool] `json:"own_only"`
	// Keep only evaluations whose tags attribute contains at least one matching tag.
	// Shorthand for an attribute filter on the tags key.
	Tags param.Field[[]string] `json:"tags"`
}

func (r EvaluationViewUpdateParamsDefinitionFilters) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationViewUpdateParamsDefinitionFiltersAttributeFilter struct {
	// Evaluation attribute key to match, such as model or harness.
	Field param.Field[string] `json:"field" api:"required"`
	// Allowed values for this attribute. Matches strings, booleans, JSON numbers
	// (exact literal match, or 64-bit float comparison below 2^53), and any matching
	// scalar element inside an array.
	Values param.Field[[]string] `json:"values" api:"required"`
}

func (r EvaluationViewUpdateParamsDefinitionFiltersAttributeFilter) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

type EvaluationViewUpdateParamsDefinitionFiltersMetricFilter struct {
	// Metric name to constrain.
	Metric param.Field[string] `json:"metric" api:"required"`
	// Inclusive upper bound for the metric value.
	Max param.Field[float64] `json:"max"`
	// Inclusive lower bound for the metric value.
	Min param.Field[float64] `json:"min"`
}

func (r EvaluationViewUpdateParamsDefinitionFiltersMetricFilter) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Row and column grouping configuration.
type EvaluationViewUpdateParamsDefinitionGrouping struct {
	// Optional field used to split experiment columns into groups.
	ColumnGroupBy param.Field[string] `json:"column_group_by"`
	// Ordered fields used to group experiment rows.
	RowGroupBy param.Field[[]string] `json:"row_group_by"`
}

func (r EvaluationViewUpdateParamsDefinitionGrouping) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Default and per-metric display and aggregation settings.
type EvaluationViewUpdateParamsDefinitionMetrics struct {
	// Default aggregation mode for metrics without an explicit setting. Use a
	// per-metric setting to configure pass_at_k.
	DefaultAggregation param.Field[EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation] `json:"default_aggregation"`
	// Per-metric aggregation, direction, and missing-score settings.
	Settings param.Field[[]EvaluationViewUpdateParamsDefinitionMetricsSetting] `json:"settings"`
}

func (r EvaluationViewUpdateParamsDefinitionMetrics) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Default aggregation mode for metrics without an explicit setting. Use a
// per-metric setting to configure pass_at_k.
type EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation string

const (
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMean   EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "mean"
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationSum    EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "sum"
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMin    EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "min"
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMax    EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "max"
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationCount  EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "count"
	EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationStddev EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation = "stddev"
)

func (r EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMean,
		EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationSum,
		EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMin,
		EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationMax,
		EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationCount,
		EvaluationViewUpdateParamsDefinitionMetricsDefaultAggregationStddev:
		return true
	}
	return false
}

type EvaluationViewUpdateParamsDefinitionMetricsSetting struct {
	// Metric name configured by this entry.
	Name param.Field[string] `json:"name" api:"required"`
	// Aggregation mode for this metric.
	Aggregation param.Field[EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation] `json:"aggregation"`
	// Override whether higher values are better for this metric.
	HigherIsBetter param.Field[bool] `json:"higher_is_better"`
	// How missing scores contribute to this metric's aggregation.
	MissingScores param.Field[EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScores] `json:"missing_scores"`
	// Number of attempts k when aggregation is pass_at_k.
	PassAtK param.Field[int64] `json:"pass_at_k"`
}

func (r EvaluationViewUpdateParamsDefinitionMetricsSetting) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Aggregation mode for this metric.
type EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation string

const (
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMean    EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "mean"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationSum     EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "sum"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMin     EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "min"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMax     EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "max"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationCount   EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "count"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationStddev  EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "stddev"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationPassAtK EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation = "pass_at_k"
)

func (r EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregation) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMean,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationSum,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMin,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationMax,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationCount,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationStddev,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsAggregationPassAtK:
		return true
	}
	return false
}

// How missing scores contribute to this metric's aggregation.
type EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScores string

const (
	EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScoresSkip EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScores = "skip"
	EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScoresZero EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScores = "zero"
)

func (r EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScores) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScoresSkip,
		EvaluationViewUpdateParamsDefinitionMetricsSettingsMissingScoresZero:
		return true
	}
	return false
}

type EvaluationViewUpdateParamsDefinitionSort struct {
	// Column identifier to sort by.
	Column param.Field[string] `json:"column" api:"required"`
	// Sort direction.
	Direction param.Field[EvaluationViewUpdateParamsDefinitionSortDirection] `json:"direction" api:"required"`
}

func (r EvaluationViewUpdateParamsDefinitionSort) MarshalJSON() (data []byte, err error) {
	return apijson.MarshalRoot(r)
}

// Sort direction.
type EvaluationViewUpdateParamsDefinitionSortDirection string

const (
	EvaluationViewUpdateParamsDefinitionSortDirectionAsc  EvaluationViewUpdateParamsDefinitionSortDirection = "asc"
	EvaluationViewUpdateParamsDefinitionSortDirectionDesc EvaluationViewUpdateParamsDefinitionSortDirection = "desc"
)

func (r EvaluationViewUpdateParamsDefinitionSortDirection) IsKnown() bool {
	switch r {
	case EvaluationViewUpdateParamsDefinitionSortDirectionAsc, EvaluationViewUpdateParamsDefinitionSortDirectionDesc:
		return true
	}
	return false
}

type EvaluationViewListParams struct {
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
	// Order of returned views. Omit for creation order, or recent usage order when
	// used_only is true. Choosing recent requires credentials that identify a W&B
	// user.
	Sort param.Field[EvaluationViewListParamsSort] `query:"sort"`
	// Return only views previously opened, created, or saved by the calling user.
	// Requires credentials that identify a W&B user and cannot be combined with
	// sort=created.
	UsedOnly param.Field[bool] `query:"used_only"`
}

// URLQuery serializes [EvaluationViewListParams]'s query parameters as
// `url.Values`.
func (r EvaluationViewListParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

// Order of returned views. Omit for creation order, or recent usage order when
// used_only is true. Choosing recent requires credentials that identify a W&B
// user.
type EvaluationViewListParamsSort string

const (
	EvaluationViewListParamsSortCreated EvaluationViewListParamsSort = "created"
	EvaluationViewListParamsSortRecent  EvaluationViewListParamsSort = "recent"
)

func (r EvaluationViewListParamsSort) IsKnown() bool {
	switch r {
	case EvaluationViewListParamsSortCreated, EvaluationViewListParamsSortRecent:
		return true
	}
	return false
}

type EvaluationViewDeleteParams struct {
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

type EvaluationViewGetParams struct {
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

type EvaluationViewListEvaluationsParams struct {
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

// URLQuery serializes [EvaluationViewListEvaluationsParams]'s query parameters as
// `url.Values`.
func (r EvaluationViewListEvaluationsParams) URLQuery() (v url.Values) {
	return apiquery.MarshalWithSettings(r, apiquery.QuerySettings{
		ArrayFormat:  apiquery.ArrayQueryFormatComma,
		NestedFormat: apiquery.NestedQueryFormatBrackets,
	})
}

type EvaluationViewRecordUseParams struct {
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
