package evaltables_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/runworktest"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func TestHandleRequest_AddsRowsAfterResponding(t *testing.T) {
	ces := newFakeCES(t)
	uploader, _ := newTestUploader(t, ces, projectFoundJSON)
	// Responding cancels the request's context.
	request, responses := runworktest.SimpleRequest(t, "request-id")

	uploader.HandleRequest(
		&spb.UploadEvalTableRequest{Table: &spb.EvalTableData{
			Name:          "t",
			DatasetFields: outputFieldX,
			Rows:          outputRows(1, 1),
		}},
		testRunPath,
		request,
	)
	uploader.Finish()

	require.Len(t, responses, 1)
	response := (<-responses).GetResultCommunicate().GetResponse().
		GetUploadEvalTableResponse()
	requests := ces.Requests()
	require.Len(t, requests, 4)
	want := &spb.UploadEvalTableResponse{
		EvaluationVersionId: bodyField(t, requests[0], "evaluation_version_id"),
		DatasetId:           "dataset-id",
	}
	assert.True(t, proto.Equal(want, response), "want %v, got %v", want, response)
	assert.Equal(t, tablePath+"/eval-id/rows", requests[2].Path)
	assert.Equal(t, tablePath+"/eval-id/versions", requests[3].Path)
}
