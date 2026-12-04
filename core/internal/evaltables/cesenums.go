package evaltables

import (
	ces "github.com/wandb/cwevals-go"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// The CES SDK values of the proto enums that mirror its enums.
//
// Keep these in sync with the enums in wandb_internal.proto when updating
// the CES SDK.
var (
	cesFieldSources = map[spb.EvalTableField_Source]ces.EvalTableColumnNewParamsDatasetFieldsSource{
		spb.EvalTableField_SOURCE_INPUT:  ces.EvalTableColumnNewParamsDatasetFieldsSourceInput,
		spb.EvalTableField_SOURCE_OUTPUT: ces.EvalTableColumnNewParamsDatasetFieldsSourceOutput,
	}

	cesFieldValueTypes = map[spb.EvalTableField_ValueType]ces.EvalTableColumnNewParamsDatasetFieldsValueType{
		spb.EvalTableField_VALUE_TYPE_BOOLEAN: ces.EvalTableColumnNewParamsDatasetFieldsValueTypeBoolean,
		spb.EvalTableField_VALUE_TYPE_INTEGER: ces.EvalTableColumnNewParamsDatasetFieldsValueTypeInteger,
		spb.EvalTableField_VALUE_TYPE_NUMBER:  ces.EvalTableColumnNewParamsDatasetFieldsValueTypeNumber,
		spb.EvalTableField_VALUE_TYPE_STRING:  ces.EvalTableColumnNewParamsDatasetFieldsValueTypeString,
		spb.EvalTableField_VALUE_TYPE_JSON:    ces.EvalTableColumnNewParamsDatasetFieldsValueTypeJson,
	}

	cesScorerValueTypes = map[spb.EvalTableScorer_ValueType]ces.EvalTableColumnNewParamsScorersValueType{
		spb.EvalTableScorer_VALUE_TYPE_BOOLEAN: ces.EvalTableColumnNewParamsScorersValueTypeBoolean,
		spb.EvalTableScorer_VALUE_TYPE_INTEGER: ces.EvalTableColumnNewParamsScorersValueTypeInteger,
		spb.EvalTableScorer_VALUE_TYPE_NUMBER:  ces.EvalTableColumnNewParamsScorersValueTypeNumber,
		spb.EvalTableScorer_VALUE_TYPE_STRING:  ces.EvalTableColumnNewParamsScorersValueTypeString,
	}
)
