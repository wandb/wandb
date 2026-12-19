package runsummary_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wandb/simplejsonext"

	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runsummary"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestUpdates_Apply_InsertsAndRemoves(t *testing.T) {
	rs := runsummary.New()
	rs.Set(pathtree.PathOf("x"), 1)
	rs.Set(pathtree.PathOf("y"), 2)

	runsummary.NoUpdates().
		Set(pathtree.PathOf("x"), 3.5).
		Set(pathtree.PathOf("z"), "this is z").
		Remove(pathtree.PathOf("y")).
		Apply(rs)

	assert.Equal(t,
		map[string]any{
			"x": float64(3.5),
			"z": "this is z",
		},
		rs.ToNestedMaps())
}

func TestUpdates_Apply_NilMakesNoChanges(t *testing.T) {
	rs := runsummary.New()

	var nilUpdates *runsummary.Updates

	assert.NotPanics(t, func() { nilUpdates.Apply(rs) })
}

func TestUpdates_Merge(t *testing.T) {
	u1 := runsummary.NoUpdates().
		Set(pathtree.PathOf("update-then-remove"), "test").
		Remove(pathtree.PathOf("remove-then-update")).
		Set(pathtree.PathOf("set-then-logged"), "set").
		SetFromHistory(pathtree.PathOf("logged-then-set"), "logged")
	u2 := runsummary.NoUpdates().
		Set(pathtree.PathOf("remove-then-update"), int64(7)).
		Remove(pathtree.PathOf("update-then-remove")).
		SetFromHistory(pathtree.PathOf("set-then-logged"), "logged").
		Set(pathtree.PathOf("logged-then-set"), "set")
	rs := runsummary.New()
	rs.Set(pathtree.PathOf("not-changed-at-all"), "not changed")
	rs.Set(pathtree.PathOf("update-then-remove"), "initial")
	rs.Set(pathtree.PathOf("remove-then-update"), "initial")

	u1.Merge(u2)
	u1.Apply(rs)
	noHistory, err := u1.SerializeWithoutHistory()
	require.NoError(t, err)

	assert.Equal(t,
		map[string]any{
			"not-changed-at-all": "not changed",
			"remove-then-update": int64(7),
			"set-then-logged":    "logged",
			"logged-then-set":    "set",
		},
		rs.ToNestedMaps())
	assert.JSONEq(t, `{
		"remove-then-update": 7,
		"logged-then-set":    "set"
	}`, string(noHistory))
}

func TestUpdates_Merge_NilMakesNoChanges(t *testing.T) {
	u := runsummary.NoUpdates()

	u.Merge(nil)

	assert.True(t, u.IsEmpty())
}

func TestUpdates_ToAndFromProto(t *testing.T) {
	updates := runsummary.NoUpdates()
	updates.Remove(pathtree.PathOf("to-be-removed"))
	updates.Set(pathtree.PathOf("explicit"), 1)
	updates.Set(pathtree.PathOf("nested", "key"), 2)
	updates.SetFromHistory(pathtree.PathOf("latest-from-history"), 9.5)

	updatesRecord, err := updates.ToProto()
	require.NoError(t, err)
	updatesFromRecord, err := runsummary.FromProto(updatesRecord)
	require.NoError(t, err)

	rs := runsummary.New()
	rs.Set(pathtree.PathOf("to-be-removed"), 99)
	updatesFromRecord.Apply(rs)
	noHistory, err := updatesFromRecord.SerializeWithoutHistory()
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"explicit":            int64(1),
		"nested":              map[string]any{"key": int64(2)},
		"latest-from-history": float64(9.5),
	}, rs.ToNestedMaps())

	assert.JSONEq(t, `{
		"explicit": 1,
		"nested":   {"key": 2}
	}`, string(noHistory))
}

func TestUpdates_FromProto_Error(t *testing.T) {
	updates, err := runsummary.FromProto(&spb.SummaryRecord{
		Update: []*spb.SummaryItem{
			{NestedKey: []string{"invalid", "key"}, ValueJson: "Ã"},
			{Key: "good", ValueJson: "1"},
		},
	})

	rs := runsummary.New()
	updates.Apply(rs)

	assert.ErrorContains(t, err, "invalid.key")
	assert.ErrorContains(t, err, "Ã") // error only includes 1 character
	assert.Equal(t, map[string]any{"good": int64(1)}, rs.ToNestedMaps())
}

func TestUpdates_ToProto_Error(t *testing.T) {
	updates := runsummary.NoUpdates()
	updates.Set(pathtree.PathOf("good"), 1)
	updates.Set(pathtree.PathOf("bad", "key"), struct{}{})

	record, err := updates.ToProto()

	assert.ErrorContains(t, err, "bad.key")
	assert.Len(t, record.Update, 1)
	assert.Equal(t, record.Update[0].Key, "good")
	assert.Equal(t, record.Update[0].ValueJson, "1")
}

func TestUpdates_Set(t *testing.T) {
	rs := runsummary.New()
	rs.Set(pathtree.PathOf("x"), int64(1))
	rs.Set(pathtree.PathOf("y"), 1.23)

	runsummary.NoUpdates().
		Set(pathtree.PathOf("x"), int64(999)).
		Apply(rs)

	assert.Equal(t,
		map[string]any{
			"x": int64(999),
			"y": float64(1.23),
		},
		rs.ToNestedMaps())
}

func TestUpdates_Remove(t *testing.T) {
	rs := runsummary.New()
	rs.Set(pathtree.PathOf("x"), int64(1))
	rs.Set(pathtree.PathOf("y"), 1.23)

	runsummary.NoUpdates().
		Remove(pathtree.PathOf("y")).
		Apply(rs)

	assert.Equal(t,
		map[string]any{
			"x": int64(1),
		},
		rs.ToNestedMaps())
}

func TestUpdates_Ignore(t *testing.T) {
	rs := runsummary.New()
	rs.Set(pathtree.PathOf("x"), int64(1))
	rs.Set(pathtree.PathOf("y"), 1.23)

	runsummary.NoUpdates().
		Set(pathtree.PathOf("x"), int64(999)).
		Ignore(pathtree.PathOf("x")).
		Apply(rs)

	runsummary.NoUpdates().
		Remove(pathtree.PathOf("y")).
		Ignore(pathtree.PathOf("y")).
		Apply(rs)

	assert.Equal(t,
		map[string]any{
			"x": int64(1),
			"y": float64(1.23),
		},
		rs.ToNestedMaps())
}

func TestUpdates_IgnoreStep_NilIsNoOp(t *testing.T) {
	var updates *runsummary.Updates

	assert.NotPanics(t, func() { updates.Ignore(pathtree.PathOf("x")) })
}

func TestUpdates_IsEmpty(t *testing.T) {
	updatesFromEmptyProto, err := runsummary.FromProto(&spb.SummaryRecord{})
	require.NoError(t, err)

	testCases := []struct {
		name    string
		updates *runsummary.Updates
		isEmpty bool
	}{
		{
			name:    "nil is empty",
			updates: nil,
			isEmpty: true,
		},
		{
			name:    "NoUpdates is empty",
			updates: runsummary.NoUpdates(),
			isEmpty: true,
		},
		{
			name:    "updates from empty proto is empty",
			updates: updatesFromEmptyProto,
			isEmpty: true,
		},
		{
			name:    "non-empty updates is not empty",
			updates: runsummary.NoUpdates().Remove(pathtree.PathOf("x")),
			isEmpty: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.isEmpty, tc.updates.IsEmpty())
		})
	}
}

func TestUpdates_Serialize(t *testing.T) {
	updates := runsummary.NoUpdates().
		Set(pathtree.PathOf("set"), 1).
		SetFromHistory(pathtree.PathOf("set-from-history"), 2).
		Remove(pathtree.PathOf("removed"))

	updatesJSON, err := updates.Serialize()
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"set": 1,
		"set-from-history": 2
	}`, string(updatesJSON))

	noHistoryJSON, err := updates.SerializeWithoutHistory()
	require.NoError(t, err)
	assert.JSONEq(t, `{"set": 1}`, string(noHistoryJSON))
}

func TestUpdates_Serialize_ExtendedJSON(t *testing.T) {
	updates := runsummary.NoUpdates().
		Set(pathtree.PathOf("inf"), math.Inf(1)).
		Set(pathtree.PathOf("-inf"), math.Inf(-1)).
		Set(pathtree.PathOf("nan"), math.NaN())

	updatesJSON, err := updates.Serialize()
	require.NoError(t, err)

	updatesMap1, err := simplejsonext.UnmarshalString(updatesJSON)
	require.NoError(t, err)
	updatesMap := updatesMap1.(map[string]any)

	assert.True(t, math.IsInf(updatesMap["inf"].(float64), 1))
	assert.True(t, math.IsInf(updatesMap["-inf"].(float64), -1))
	assert.True(t, math.IsNaN(updatesMap["nan"].(float64)))
}

func TestUpdates_Serialize_Nil(t *testing.T) {
	var updates *runsummary.Updates

	serialized, err := updates.Serialize()
	require.NoError(t, err)
	assert.Equal(t, "{}", string(serialized))

	serialized, err = updates.SerializeWithoutHistory()
	require.NoError(t, err)
	assert.Equal(t, "{}", string(serialized))
}

func TestUpdates_Serialize_Empty(t *testing.T) {
	updates := runsummary.NoUpdates()

	serialized, err := updates.Serialize()
	require.NoError(t, err)
	assert.Equal(t, "{}", string(serialized))

	serialized, err = updates.SerializeWithoutHistory()
	require.NoError(t, err)
	assert.Equal(t, "{}", string(serialized))
}
