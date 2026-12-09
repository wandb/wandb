package evaltables

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/wandb/wandb/core/internal/evaltables/media"
	"github.com/wandb/wandb/core/internal/runbranch"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// rowColumn is a column of an EvalTable row's input, output, or scores.
type rowColumn struct {
	name string

	valueType spb.EvalTableValueType

	// mediaType is the column's W&B media type, or empty if it isn't a
	// media column.
	mediaType string
}

// rowEncoder writes the CES row JSON of an EvalTable's typed rows.
type rowEncoder struct {
	mediaConverter *media.Converter

	inputs  []rowColumn
	outputs []rowColumn
	scores  []rowColumn
}

// cesRow is a row in CES's row JSON.
//
// Input and Output are null if the row doesn't set them.
type cesRow struct {
	Input      map[string]json.RawMessage `json:"input"`
	Output     map[string]json.RawMessage `json:"output"`
	Scores     map[string]json.RawMessage `json:"scores"`
	ExampleKey string                     `json:"example_key,omitempty"`
}

// The table's columns must have passed validateColumns.
func newRowEncoder(
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
) *rowEncoder {
	e := &rowEncoder{mediaConverter: &media.Converter{RunPath: runPath}}

	for _, field := range data.GetDatasetFields() {
		column := rowColumn{
			name:      field.GetName(),
			valueType: field.GetValueType(),
			mediaType: field.GetWandbMediaType(),
		}

		switch field.GetSource() {
		case spb.EvalTableField_SOURCE_INPUT:
			e.inputs = append(e.inputs, column)
		case spb.EvalTableField_SOURCE_OUTPUT:
			e.outputs = append(e.outputs, column)
		}
	}

	for _, scorer := range data.GetScorers() {
		e.scores = append(e.scores, rowColumn{
			name:      scorer.GetName(),
			valueType: scorer.GetValueType(),
		})
	}

	return e
}

// encodeRows stops after the first error, and errors encoding a row
// satisfy IsUsageError.
func (e *rowEncoder) encodeRows(
	rows iter.Seq2[*spb.EvalTableRow, error],
) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		i := 0
		for row, err := range rows {
			if err != nil {
				yield(nil, err)
				return
			}

			rowJSON, err := e.encodeRow(row)
			if err != nil {
				yield(nil, usageError{fmt.Errorf("%v (row %d)", err, i+1)})
				return
			}
			if !yield(rowJSON, nil) {
				return
			}
			i++
		}
	}
}

// encodeRow returns a row's CES row JSON.
func (e *rowEncoder) encodeRow(row *spb.EvalTableRow) ([]byte, error) {
	input, err := e.encodePart("input", e.inputs, row.GetInput())
	if err != nil {
		return nil, err
	}
	output, err := e.encodePart("output", e.outputs, row.GetOutput())
	if err != nil {
		return nil, err
	}
	scores, err := e.encodeValues("score", e.scores, row.GetScores())
	if err != nil {
		return nil, err
	}

	buf, err := marshalJSON(cesRow{
		Input:      input,
		Output:     output,
		Scores:     scores,
		ExampleKey: row.GetExampleKey(),
	})
	if err != nil {
		return nil, err
	}

	if len(rowBatchPrefix)+len(buf)+len(rowBatchSuffix) >= maxRequestBodyBytes {
		return nil, fmt.Errorf(
			"row is %d bytes, must be under %d",
			len(buf), maxRequestBodyBytes-len(rowBatchPrefix)-len(rowBatchSuffix))
	}

	return buf, nil
}

// encodePart returns a row's input or output values, or nil if unset.
//
// part names the values in errors.
func (e *rowEncoder) encodePart(
	part string,
	columns []rowColumn,
	values *spb.EvalTableRowValues,
) (map[string]json.RawMessage, error) {
	if values == nil {
		return nil, nil
	}
	return e.encodeValues(part, columns, values.GetValues())
}

// encodeValues maps each column's name to the JSON of the value at the
// same position in values.
//
// part names the values in errors.
func (e *rowEncoder) encodeValues(
	part string,
	columns []rowColumn,
	values []*spb.EvalTableValue,
) (map[string]json.RawMessage, error) {
	if len(values) != len(columns) {
		return nil, fmt.Errorf(
			"row has %d %s values, expected %d",
			len(values), part, len(columns))
	}

	encoded := make(map[string]json.RawMessage, len(values))
	for i, value := range values {
		valueJSON, err := e.encodeValue(columns[i], value)
		if err != nil {
			return nil, fmt.Errorf("field %q: %v", columns[i].name, err)
		}
		encoded[columns[i].name] = valueJSON
	}
	return encoded, nil
}

// encodeValue returns a value as JSON, checking that it fits its column.
func (e *rowEncoder) encodeValue(
	column rowColumn,
	value *spb.EvalTableValue,
) (json.RawMessage, error) {
	if !column.fits(value) {
		return nil, fmt.Errorf("%s in %s", valueKind(value), columnKind(column))
	}

	var v any
	switch value := value.GetValue().(type) {
	case *spb.EvalTableValue_BoolValue:
		v = value.BoolValue
	case *spb.EvalTableValue_IntValue:
		v = value.IntValue
	case *spb.EvalTableValue_NumberValue:
		v = value.NumberValue
	case *spb.EvalTableValue_StringValue:
		v = value.StringValue
	case *spb.EvalTableValue_JsonValue:
		if !json.Valid([]byte(value.JsonValue)) {
			return nil, errors.New("invalid JSON")
		}
		return json.RawMessage(value.JsonValue), nil
	case *spb.EvalTableValue_WandbMediaJson:
		return e.mediaConverter.Convert(
			json.RawMessage(value.WandbMediaJson),
			column.mediaType,
		)
	}
	return marshalJSON(v)
}

// fits reports whether a value can be in the column.
//
// Null fits any column, and integers fit "number" columns too.
func (c rowColumn) fits(value *spb.EvalTableValue) bool {
	if c.mediaType != "" {
		switch value.GetValue().(type) {
		case nil, *spb.EvalTableValue_WandbMediaJson:
			return true
		default:
			return false
		}
	}

	switch value.GetValue().(type) {
	case nil:
		return true
	case *spb.EvalTableValue_BoolValue:
		return c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_BOOLEAN
	case *spb.EvalTableValue_IntValue:
		return c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_INTEGER ||
			c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_NUMBER
	case *spb.EvalTableValue_NumberValue:
		return c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_NUMBER
	case *spb.EvalTableValue_StringValue:
		return c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_STRING
	case *spb.EvalTableValue_JsonValue:
		return c.valueType == spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON
	default:
		return false
	}
}

func valueKind(value *spb.EvalTableValue) string {
	switch value.GetValue().(type) {
	case *spb.EvalTableValue_BoolValue:
		return "boolean value"
	case *spb.EvalTableValue_IntValue:
		return "integer value"
	case *spb.EvalTableValue_NumberValue:
		return "number value"
	case *spb.EvalTableValue_StringValue:
		return "string value"
	case *spb.EvalTableValue_JsonValue:
		return "JSON value"
	case *spb.EvalTableValue_WandbMediaJson:
		return "W&B media value"
	default:
		return "value"
	}
}

func columnKind(column rowColumn) string {
	if column.mediaType != "" {
		return column.mediaType + " column"
	}
	name := strings.TrimPrefix(column.valueType.String(), "EVAL_TABLE_VALUE_TYPE_")
	return fmt.Sprintf("%q column", strings.ToLower(name))
}

// marshalJSON encodes v as JSON without HTML escaping, which only matters
// for JSON pasted into HTML and would make rows larger. Quotes, backslashes
// and control characters are still escaped.
func marshalJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
