package evaltables_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/evaltables"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func assertUUIDv7(t *testing.T, id string) {
	t.Helper()
	parsed, err := uuid.Parse(id)
	require.NoError(t, err)
	assert.Equal(t, uuid.Version(7), parsed.Version())
	assert.Equal(t, parsed.String(), id)
}

// handleOfflineRequest handles an offline run's request to log data.
func handleOfflineRequest(
	t *testing.T,
	data *spb.EvalTableData,
	syncDir string,
) (*spb.EvalTableRecord, *spb.UploadEvalTableResponse) {
	t.Helper()
	return evaltables.HandleOfflineRequest(
		&spb.UploadEvalTableRequest{Table: data},
		testRunPath,
		syncDir,
		observabilitytest.NewTestLogger(t),
	)
}

func TestHandleOfflineRequest_NamesFirstVersion(t *testing.T) {
	data := &spb.EvalTableData{Name: "t", DatasetFields: outputFieldX, Rows: outputRows(2, 1)}

	record, response := handleOfflineRequest(t, data, t.TempDir())

	require.NotNil(t, record)
	assertUUIDv7(t, record.GetEvaluationVersionId())
	assert.True(t, proto.Equal(data, record.GetTable()))
	assert.Empty(t, record.GetWandbRowsFile())
	want := &spb.UploadEvalTableResponse{
		EvaluationVersionId: record.GetEvaluationVersionId(),
	}
	assert.True(t, proto.Equal(want, response), "want %v, got %v", want, response)
}

func TestHandleOfflineRequest_CopiesWandbRowsFileIntoSyncDir(t *testing.T) {
	syncDir := t.TempDir()
	path := writeWandbRowsFile(t, &spb.EvalTableRow{Output: values(stringValue("1"))})
	data := &spb.EvalTableData{Name: "t", DatasetFields: outputFieldX, WandbRowsFilePath: path}

	record, response := handleOfflineRequest(t, data, syncDir)

	require.Nil(t, response.GetError())
	assert.Equal(t,
		filepath.Join("eval-tables", record.GetEvaluationVersionId()+".wandb-rows.gz"),
		record.GetWandbRowsFile())
	assert.Empty(t, record.GetTable().GetWandbRowsFilePath())
	assert.Equal(t, path, data.GetWandbRowsFilePath(), "changed its input")
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	copied, err := os.ReadFile(filepath.Join(syncDir, record.GetWandbRowsFile()))
	require.NoError(t, err)
	assert.Equal(t, original, copied)
	assert.Equal(t, []string{path}, filesIn(t, filepath.Dir(path)))
}

func TestHandleOfflineRequest_RejectsInvalidTable(t *testing.T) {
	syncDir := t.TempDir()
	data := &spb.EvalTableData{
		Name: "t",
		DatasetFields: []*spb.EvalTableField{
			{Name: "a", ValueType: spb.EvalTableValueType_EVAL_TABLE_VALUE_TYPE_STRING},
		},
	}

	record, response := handleOfflineRequest(t, data, syncDir)

	assert.Nil(t, record)
	want := &spb.UploadEvalTableResponse{Error: &spb.ErrorInfo{
		Code:    spb.ErrorInfo_USAGE,
		Message: `field "a" has unknown source SOURCE_UNSPECIFIED`,
	}}
	assert.True(t, proto.Equal(want, response), "want %v, got %v", want, response)
	assert.Empty(t, filesIn(t, syncDir))
}

func TestEncodeRecord_UploadsWithTheRecordsVersionIDAndRows(t *testing.T) {
	syncDir := t.TempDir()
	path := writeWandbRowsFile(t, &spb.EvalTableRow{Output: values(stringValue("1"))})
	record, response := handleOfflineRequest(t,
		&spb.EvalTableData{Name: "t", DatasetFields: outputFieldX, WandbRowsFilePath: path},
		syncDir)
	require.Nil(t, response.GetError())
	// The client deletes its rows file after the response.
	require.NoError(t, os.Remove(path))
	ces := newFakeCES(t)
	uploader, _ := newTestUploader(t, ces, projectFoundJSON)

	table, err := evaltables.EncodeRecord(t.Context(), record, testRunPath, syncDir)
	require.NoError(t, err)
	require.NoError(t, createAndFinish(context.Background(), uploader, table))
	require.NoError(t, table.Close())

	requests := ces.Requests()
	require.Len(t, requests, 4)
	assert.Equal(t,
		record.GetEvaluationVersionId(),
		bodyField(t, requests[0], "evaluation_version_id"))
	assert.Equal(t,
		`{"rows":[{"input":null,"output":{"x":"1"},"scores":{}}]}`,
		requests[2].Body)
	// Keys derive from the version ID, so that syncing the run again
	// replays the first sync's requests.
	for _, request := range requests {
		assert.True(t,
			strings.HasPrefix(
				request.IdempotencyKey,
				"wandb-eval-table-v3-"+record.GetEvaluationVersionId()+"-"),
			request.IdempotencyKey)
	}
	assert.Equal(t,
		[]string{filepath.Join(syncDir, record.GetWandbRowsFile())},
		filesIn(t, filepath.Join(syncDir, "eval-tables")))
}

func TestEncodeRecord_RejectsRowsFileOutsideSyncDir(t *testing.T) {
	record := &spb.EvalTableRecord{
		Table:               &spb.EvalTableData{Name: "t"},
		EvaluationVersionId: uuid.Must(uuid.NewV7()).String(),
		WandbRowsFile:       filepath.Join("..", "rows.gz"),
	}

	_, err := evaltables.EncodeRecord(t.Context(), record, testRunPath, t.TempDir())

	assert.ErrorContains(t, err, "outside the sync directory")
}
