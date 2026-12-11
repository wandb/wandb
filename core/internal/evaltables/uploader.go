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
	columns, encoder, err := encodeColumns(data, runPath)
	if err != nil {
		return nil, usageError{err}
	}

	cesRows, err := encoder.encodeRows(data.GetRows())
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

// encodeColumns returns the CES request declaring the table's columns and
// the encoder for its rows.
//
// It checks that the columns have known types and unique names, and that
// their CES request fits CES's size limit, so that an invalid table fails
// before any CES request.
func encodeColumns(
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) (ces.EvalTableColumnNewParams, *rowEncoder, error) {
	encoder := &rowEncoder{mediaConverter: &media.Converter{RunPath: runPath}}

	type fieldKey struct {
		source spb.EvalTableField_Source
		name   string
	}
	fieldKeys := make(map[fieldKey]bool)
	fields := make(
		[]ces.EvalTableColumnNewParamsDatasetField, 0,
		len(data.GetDatasetFields()))
	for _, field := range data.GetDatasetFields() {
		key := fieldKey{field.GetSource(), field.GetName()}
		source, sourceOK := cesFieldSources[field.GetSource()]
		valueType, valueTypeOK := cesFieldValueTypes[field.GetValueType()]
		mediaType := field.GetWandbMediaType()
		extensionType, isKnownMediaType := media.ExtensionType(mediaType)

		switch {
		case !sourceOK:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"field %q has unknown source %v",
				field.GetName(), field.GetSource())
		case !valueTypeOK:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"field %q has unknown value type %v",
				field.GetName(), field.GetValueType())
		case mediaType != "" && !isKnownMediaType:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"field %q has unknown media type %q",
				field.GetName(), mediaType)
		case mediaType != "" &&
			field.GetValueType() != spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"media field %q has value type %v, must be %v",
				field.GetName(), field.GetValueType(),
				spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON)
		case fieldKeys[key]:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"duplicate %s field %q", source, field.GetName())
		}
		fieldKeys[key] = true

		fieldParams := ces.EvalTableColumnNewParamsDatasetField{
			Name:      ces.F(field.GetName()),
			Source:    ces.F(source),
			ValueType: ces.F(valueType),
		}
		if isKnownMediaType {
			fieldParams.ExtensionType = ces.F(extensionType)
			fieldParams.ExtensionSchemaVersion = ces.F(int64(media.SchemaVersion))
		}
		fields = append(fields, fieldParams)

		column := rowColumn{
			name:      field.GetName(),
			valueType: field.GetValueType(),
			mediaType: mediaType,
		}
		if field.GetSource() == spb.EvalTableField_SOURCE_INPUT {
			encoder.inputs = append(encoder.inputs, column)
		} else {
			encoder.outputs = append(encoder.outputs, column)
		}
	}

	scorerNames := make(map[string]bool)
	scorers := make(
		[]ces.EvalTableColumnNewParamsScorer, 0,
		len(data.GetScorers()))
	for _, scorer := range data.GetScorers() {
		valueType, valueTypeOK := cesScorerValueTypes[scorer.GetValueType()]

		switch {
		case !valueTypeOK:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"scorer %q has unsupported value type %v",
				scorer.GetName(), scorer.GetValueType())
		case scorerNames[scorer.GetName()]:
			return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
				"duplicate scorer %q", scorer.GetName())
		}
		scorerNames[scorer.GetName()] = true

		scorers = append(scorers, ces.EvalTableColumnNewParamsScorer{
			Name:      ces.F(scorer.GetName()),
			ValueType: ces.F(valueType),
		})
		encoder.scores = append(encoder.scores, rowColumn{
			name:      scorer.GetName(),
			valueType: scorer.GetValueType(),
		})
	}

	columns := ces.EvalTableColumnNewParams{
		DatasetFields: ces.F(fields),
		Scorers:       ces.F(scorers),
	}

	body, err := columns.MarshalJSON()
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil,
			fmt.Errorf("failed to encode columns: %v", err)
	}
	if len(body) >= maxRequestBodyBytes {
		return ces.EvalTableColumnNewParams{}, nil, fmt.Errorf(
			"columns request is %d bytes, must be under %d",
			len(body), maxRequestBodyBytes)
	}

	return columns, encoder, nil
}
