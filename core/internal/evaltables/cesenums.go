package evaltables

import (
	ces "github.com/wandb/cwevals-go"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// The CES SDK values of the proto enums that mirror its enums.
//
// Keep these in sync with the enums in wandb_eval_table.proto when updating
// the CES SDK.
var (
	cesFieldSources = map[spb.EvalTableField_Source]ces.EvalTableColumnNewParamsDatasetFieldsSource{
		spb.EvalTableField_SOURCE_INPUT:  ces.EvalTableColumnNewParamsDatasetFieldsSourceInput,
		spb.EvalTableField_SOURCE_OUTPUT: ces.EvalTableColumnNewParamsDatasetFieldsSourceOutput,
	}

	cesFieldValueTypes = map[spb.EvalTableValueType]ces.EvalTableColumnNewParamsDatasetFieldsValueType{
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_BOOLEAN: ces.EvalTableColumnNewParamsDatasetFieldsValueTypeBoolean,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_INTEGER: ces.EvalTableColumnNewParamsDatasetFieldsValueTypeInteger,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_NUMBER:  ces.EvalTableColumnNewParamsDatasetFieldsValueTypeNumber,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_STRING:  ces.EvalTableColumnNewParamsDatasetFieldsValueTypeString,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON:    ces.EvalTableColumnNewParamsDatasetFieldsValueTypeJson,
	}

	// Scorers can't be JSON.
	cesScorerValueTypes = map[spb.EvalTableValueType]ces.EvalTableColumnNewParamsScorersValueType{
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_BOOLEAN: ces.EvalTableColumnNewParamsScorersValueTypeBoolean,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_INTEGER: ces.EvalTableColumnNewParamsScorersValueTypeInteger,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_NUMBER:  ces.EvalTableColumnNewParamsScorersValueTypeNumber,
		spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_STRING:  ces.EvalTableColumnNewParamsScorersValueTypeString,
	}
)
