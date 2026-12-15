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

	fields, err := encodeFields(encoder, data.GetDatasetFields())
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil, err
	}

	scorers, err := encodeScorers(encoder, data.GetScorers())
	if err != nil {
		return ces.EvalTableColumnNewParams{}, nil, err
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

// encodeFields checks the table's dataset fields, adds their input and
// output columns to encoder, and returns their CES declarations.
func encodeFields(
	encoder *rowEncoder,
	fields []*spb.EvalTableField,
) ([]ces.EvalTableColumnNewParamsDatasetField, error) {
	type fieldKey struct {
		source spb.EvalTableField_Source
		name   string
	}
	fieldKeys := make(map[fieldKey]bool)
	params := make([]ces.EvalTableColumnNewParamsDatasetField, 0, len(fields))

	for _, field := range fields {
		key := fieldKey{field.GetSource(), field.GetName()}
		source, sourceOK := cesFieldSources[field.GetSource()]
		valueType, valueTypeOK := cesFieldValueTypes[field.GetValueType()]
		mediaType := field.GetWandbMediaType()
		extensionType, isKnownMediaType := media.ExtensionType(mediaType)

		switch {
		case !sourceOK:
			return nil, fmt.Errorf(
				"field %q has unknown source %v",
				field.GetName(), field.GetSource())
		case !valueTypeOK:
			return nil, fmt.Errorf(
				"field %q has unknown value type %v",
				field.GetName(), field.GetValueType())
		case mediaType != "" && !isKnownMediaType:
			return nil, fmt.Errorf(
				"field %q has unknown media type %q",
				field.GetName(), mediaType)
		case mediaType != "" &&
			field.GetValueType() != spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON:
			return nil, fmt.Errorf(
				"media field %q has value type %v, must be %v",
				field.GetName(), field.GetValueType(),
				spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON)
		case fieldKeys[key]:
			return nil, fmt.Errorf("duplicate %s field %q", source, field.GetName())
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
		params = append(params, fieldParams)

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

	return params, nil
}

// encodeScorers checks the table's scorers, adds their score columns to
// encoder, and returns their CES declarations.
func encodeScorers(
	encoder *rowEncoder,
	scorers []*spb.EvalTableScorer,
) ([]ces.EvalTableColumnNewParamsScorer, error) {
	names := make(map[string]bool)
	params := make([]ces.EvalTableColumnNewParamsScorer, 0, len(scorers))

	for _, scorer := range scorers {
		valueType, valueTypeOK := cesScorerValueTypes[scorer.GetValueType()]

		switch {
		case !valueTypeOK:
			return nil, fmt.Errorf(
				"scorer %q has unsupported value type %v",
				scorer.GetName(), scorer.GetValueType())
		case names[scorer.GetName()]:
			return nil, fmt.Errorf("duplicate scorer %q", scorer.GetName())
		}
		names[scorer.GetName()] = true

		params = append(params, ces.EvalTableColumnNewParamsScorer{
			Name:      ces.F(scorer.GetName()),
			ValueType: ces.F(valueType),
		})
		encoder.scores = append(encoder.scores, rowColumn{
			name:      scorer.GetName(),
			valueType: scorer.GetValueType(),
		})
	}

	return params, nil
}
