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
	for number, name := range spb.EvalTableField_ValueType_name {
		valueType, ok := cesFieldValueTypes[spb.EvalTableField_ValueType(number)]
		assert.Equal(t, number != 0, ok && valueType.IsKnown(), name)
	}
	for number, name := range spb.EvalTableScorer_ValueType_name {
		valueType, ok := cesScorerValueTypes[spb.EvalTableScorer_ValueType(number)]
		assert.Equal(t, number != 0, ok && valueType.IsKnown(), name)
	}
}
