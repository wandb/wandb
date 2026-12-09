package evaltables

import (
	"errors"
	"fmt"

	ces "github.com/wandb/cwevals-go"

	"github.com/wandb/wandb/core/internal/evaltables/media"
	"github.com/wandb/wandb/core/internal/runbranch"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	// maxRequestBodyBytes is CES's request body limit.
	maxRequestBodyBytes = 16 << 20

	rowBatchPrefix = `{"rows":[`
	rowBatchSuffix = `]}`
)

// usageError is a problem with a request's table, which the user can fix.
type usageError struct{ error }

// IsUsageError reports whether err is a problem with the table in an
// upload request, rather than a failure to upload it.
func IsUsageError(err error) bool {
	return errors.As(err, &usageError{})
}

// EncodedTable is an EvalTable that has been validated and encoded for
// CES.
type EncodedTable struct {
	name    string
	runPath runbranch.RunPath
	columns ces.EvalTableColumnNewParams
	cesRows [][]byte
}

// Encode validates an EvalTable of the run at runPath and encodes its rows.
//
// Errors in the table satisfy IsUsageError.
func Encode(
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) (*EncodedTable, error) {
	columns := ces.EvalTableColumnNewParams{
		DatasetFields: ces.F(datasetFieldParams(data.GetDatasetFields())),
		Scorers:       ces.F(scorerParams(data.GetScorers())),
	}
	if err := validateColumns(data, &columns); err != nil {
		return nil, usageError{err}
	}

	cesRows, err := newRowEncoder(data, runPath).encodeRows(data.GetRows())
	if err != nil {
		return nil, usageError{err}
	}

	return &EncodedTable{
		name:    data.GetName(),
		runPath: runPath,
		columns: columns,
		cesRows: cesRows,
	}, nil
}

func datasetFieldParams(
	fields []*spb.EvalTableField,
) []ces.EvalTableColumnNewParamsDatasetField {
	params := make([]ces.EvalTableColumnNewParamsDatasetField, len(fields))

	for i, field := range fields {
		params[i] = ces.EvalTableColumnNewParamsDatasetField{
			Name:      ces.F(field.GetName()),
			Source:    ces.F(cesFieldSources[field.GetSource()]),
			ValueType: ces.F(cesFieldValueTypes[field.GetValueType()]),
		}

		if extensionType, ok := media.ExtensionType(field.GetWandbMediaType()); ok {
			params[i].ExtensionType = ces.F(extensionType)
			params[i].ExtensionSchemaVersion = ces.F(int64(media.SchemaVersion))
		}
	}

	return params
}

func scorerParams(scorers []*spb.EvalTableScorer) []ces.EvalTableColumnNewParamsScorer {
	params := make([]ces.EvalTableColumnNewParamsScorer, len(scorers))

	for i, scorer := range scorers {
		params[i] = ces.EvalTableColumnNewParamsScorer{
			Name:      ces.F(scorer.GetName()),
			ValueType: ces.F(cesScorerValueTypes[scorer.GetValueType()]),
		}
	}

	return params
}

// validateColumns checks that the table's columns have known types and
// unique names, and that their CES request fits CES's size limit, so that
// an invalid table fails before any CES request.
func validateColumns(
	data *spb.EvalTableData,
	columns *ces.EvalTableColumnNewParams,
) error {
	type fieldKey struct {
		source spb.EvalTableField_Source
		name   string
	}
	fields := make(map[fieldKey]bool)
	for _, field := range data.GetDatasetFields() {
		key := fieldKey{field.GetSource(), field.GetName()}
		source, sourceOK := cesFieldSources[field.GetSource()]
		_, valueTypeOK := cesFieldValueTypes[field.GetValueType()]
		mediaType := field.GetWandbMediaType()
		_, isKnownMediaType := media.ExtensionType(mediaType)

		switch {
		case !sourceOK:
			return fmt.Errorf(
				"field %q has unknown source %v",
				field.GetName(), field.GetSource())
		case !valueTypeOK:
			return fmt.Errorf(
				"field %q has unknown value type %v",
				field.GetName(), field.GetValueType())
		case mediaType != "" && !isKnownMediaType:
			return fmt.Errorf(
				"field %q has unknown media type %q",
				field.GetName(), mediaType)
		case mediaType != "" &&
			field.GetValueType() != spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON:
			return fmt.Errorf(
				"media field %q has value type %v, must be %v",
				field.GetName(), field.GetValueType(),
				spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON)
		case fields[key]:
			return fmt.Errorf("duplicate %s field %q", source, field.GetName())
		}
		fields[key] = true
	}

	scorers := make(map[string]bool)
	for _, scorer := range data.GetScorers() {
		switch _, valueTypeOK := cesScorerValueTypes[scorer.GetValueType()]; {
		case !valueTypeOK:
			return fmt.Errorf(
				"scorer %q has unsupported value type %v",
				scorer.GetName(), scorer.GetValueType())
		case scorers[scorer.GetName()]:
			return fmt.Errorf("duplicate scorer %q", scorer.GetName())
		}
		scorers[scorer.GetName()] = true
	}

	body, err := columns.MarshalJSON()
	if err != nil {
		return fmt.Errorf("failed to encode columns: %v", err)
	}
	if len(body) >= maxRequestBodyBytes {
		return fmt.Errorf(
			"columns request is %d bytes, must be under %d",
			len(body), maxRequestBodyBytes)
	}

	return nil
}
