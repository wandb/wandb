package evaltables

import (
	"testing"

	"github.com/stretchr/testify/assert"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestCESEnums_MapEverySpecifiedProtoValue(t *testing.T) {
	for number, name := range spb.EvalTableField_Source_name {
		source, ok := cesFieldSources[spb.EvalTableField_Source(number)]
		assert.Equal(t, number != 0, ok && source.IsKnown(), name)
	}
	for number, name := range spb.EvalTableValueType_name {
		valueType := spb.EvalTableValueType(number)

		fieldType, ok := cesFieldValueTypes[valueType]
		assert.Equal(t, number != 0, ok && fieldType.IsKnown(), name)

		scorerType, ok := cesScorerValueTypes[valueType]
		assert.Equal(t,
			number != 0 && valueType != spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_JSON,
			ok && scorerType.IsKnown(),
			name)
	}
}
