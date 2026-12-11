package runhistoryreader

import (
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/runhistoryreader/parquet/ffi"
)

func TestHistoryReader_GetLiveData_SkipsArchivedSteps(t *testing.T) {
	ctx := t.Context()

	for _, tc := range []struct {
		name string
		keys []string
		stub func(*gqlmock.MockClient)
	}{
		{
			name: "all keys",
			stub: func(mock *gqlmock.MockClient) {
				mock.StubOnce(func(client graphql.Client) {
					_, _ = gql.HistoryPage(ctx, client, "entity", "project", "run", 1, 2, 1)
				}, `{"project":{"run":{"history":["{\"_step\":1,\"loss\":2}"]}}}`)
			},
		},
		{
			name: "selected keys",
			keys: []string{"loss"},
			stub: func(mock *gqlmock.MockClient) {
				mock.StubMatchOnce(
					gqlmock.WithVariables(gqlmock.GQLVar("spec", gqlmock.JSONEq(
						`{"keys":["loss","_step"],"minStep":1,"maxStep":1,"samples":1}`,
					))),
					`{"project":{"run":{"sampledHistory":[[{"_step":1,"loss":2}]]}}}`,
				)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := gqlmock.NewMockClient()
			tc.stub(mock)
			// A request that includes step 0 still sees it in live storage.
			mock.StubAnyOnce(`{"project":{"run":{
				"history":["{\"_step\":0,\"loss\":1}","{\"_step\":1,\"loss\":2}"],
				"sampledHistory":[[{"_step":0,"loss":1},{"_step":1,"loss":2}]]
			}}}`)
			reader := &HistoryReader{
				minLiveStep:    1,
				liveDataReader: NewLiveDataReader("entity", "project", "run", mock, tc.keys),
				parquetReaders: []*ffi.RustArrowReader{{}},
			}

			rows, err := reader.getLiveData(t.Context(), 0, 2)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, int64(1), rows[0].StepValue())
		})
	}
}
