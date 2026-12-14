package evaltables

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"google.golang.org/protobuf/proto"

	"github.com/wandb/wandb/core/internal/fileutil"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/runbranch"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// recordRowsDir is where newRecord keeps W&B rows files, relative to the
// run's sync directory.
const recordRowsDir = "eval-tables"

// HandleOfflineRequest validates the table in an offline run's
// UploadEvalTableRequest, and returns the record that `wandb sync` uploads
// it from, or nil if it fails, and the response to the request.
//
// It blocks until it has encoded every row and copied the table's W&B rows
// file. In the Handler, a large table thus delays the run's other records,
// such as console output and system metrics, not only the run.log() call
// that waits for the response.
func HandleOfflineRequest(
	msg *spb.UploadEvalTableRequest,
	runPath runbranch.RunPath,
	syncDir string,
	logger *observability.CoreLogger,
) (*spb.EvalTableRecord, *spb.UploadEvalTableResponse) {
	record, err := newRecord(context.Background(), msg.GetTable(), runPath, syncDir)
	if err != nil {
		if !IsUsageError(err) {
			logger.CaptureError(
				"evaltables",
				fmt.Errorf("evaltables: failed to record EvalTable: %v", err),
			)
		}
		return nil, errorResponse(err)
	}

	return record, &spb.UploadEvalTableResponse{
		EvaluationVersionId: record.GetEvaluationVersionId(),
	}
}

// newRecord validates an EvalTable that an offline run logs, and returns
// the record that `wandb sync` uploads it from.
//
// The record names the table's first version, so that the run's history
// can reference it before the upload. newRecord copies the
// table's W&B rows file, if it has one, into syncDir, because the client
// deletes it after the response.
//
// Errors in the table satisfy IsUsageError.
func newRecord(
	ctx context.Context,
	data *spb.EvalTableData,
	runPath runbranch.RunPath,
	syncDir string,
) (*spb.EvalTableRecord, error) {
	if err := validate(ctx, data, runPath); err != nil {
		return nil, err
	}
	evaluationVersionID, err := newEvaluationVersionID()
	if err != nil {
		return nil, err
	}

	record := &spb.EvalTableRecord{
		Table:               proto.CloneOf(data),
		EvaluationVersionId: evaluationVersionID,
	}

	if path := data.GetWandbRowsFilePath(); path != "" {
		record.Table.WandbRowsFilePath = ""
		record.WandbRowsFile = filepath.Join(
			recordRowsDir,
			evaluationVersionID+".wandb-rows.gz",
		)

		dst := filepath.Join(syncDir, record.WandbRowsFile)
		if err := fileutil.CopyFile(path, dst); err != nil {
			return nil, fmt.Errorf("evaltables: failed to copy W&B rows file: %v", err)
		}
	}

	return record, nil
}

// EncodeRecord validates and encodes an EvalTable from an offline run's
// record, keeping the version ID that the run's history references.
//
// The caller must Close the returned table.
func EncodeRecord(
	ctx context.Context,
	record *spb.EvalTableRecord,
	runPath runbranch.RunPath,
	syncDir string,
) (*EncodedTable, error) {
	data := record.GetTable()

	if file := record.GetWandbRowsFile(); file != "" {
		if !filepath.IsLocal(file) {
			return nil, fmt.Errorf(
				"evaltables: W&B rows file %q is outside the sync directory",
				file,
			)
		}
		data = proto.CloneOf(data)
		data.WandbRowsFilePath = filepath.Join(syncDir, file)
	}

	if record.GetEvaluationVersionId() == "" {
		return nil, errors.New("evaltables: record has no evaluation version ID")
	}

	return encode(ctx, data, runPath, record.GetEvaluationVersionId())
}
