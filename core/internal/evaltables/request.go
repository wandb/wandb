package evaltables

import (
	"context"
	"fmt"

	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/runbranch"
	"github.com/wandb/wandb/core/internal/runwork"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// HandleRequest creates the table in an UploadEvalTableRequest of the run
// at runPath in CES and responds to the request, then adds its rows, all in
// the background.
//
// Cancelling the request stops creating the table, and ending the run stops
// the whole upload.
func (u *Uploader) HandleRequest(
	msg *spb.UploadEvalTableRequest,
	runPath runbranch.RunPath,
	request *runwork.Request,
) {
	name := msg.GetTable().GetName()
	op := u.operations.New(fmt.Sprintf("uploading eval table %s", name))

	u.wg.Go(func() {
		defer op.Finish()

		beforeEndCtx := u.extraWork.BeforeEndCtx()
		createCtx := beforeEndCtx
		if request != nil {
			createCtx = request.Context()
			cleanup := context.AfterFunc(beforeEndCtx, request.WillNotRespond)
			defer cleanup()
		}
		createCtx = op.Context(createCtx)

		table, err := Encode(createCtx, msg.GetTable(), runPath)
		if err != nil {
			respond(request, u.errorResponse(createCtx, err))
			return
		}
		defer u.closeTable(table)

		created, err := u.create(
			createCtx, table, msg.GetTable().GetUploadMediaPaths())
		if err != nil {
			respond(request, u.errorResponse(createCtx, err))
			return
		}

		respond(request, &spb.UploadEvalTableResponse{
			EvaluationId:        created.EvaluationID,
			EvaluationVersionId: table.EvaluationVersionID(),
			DatasetId:           created.DatasetID,
		})

		// Responding ends the request, so add rows until the run ends.
		ctx := op.Context(beforeEndCtx)
		if err := created.Finish(ctx); err != nil {
			u.printer.Errorf("Failed to upload EvalTable %q: %v", name, err)
			u.captureError(ctx, err)
		}
	})
}

// HandleRecord uploads an EvalTable that an offline run recorded, in the
// background.
//
// It skips the upload if the server doesn't support CES EvalTables.
func (u *Uploader) HandleRecord(
	msg *spb.EvalTableRecord,
	runPath runbranch.RunPath,
) {
	name := msg.GetTable().GetName()
	op := u.operations.New(fmt.Sprintf("uploading eval table %s", name))

	u.wg.Go(func() {
		defer op.Finish()

		if !u.cesEnabled() {
			u.printer.Warnf(
				"Skipped uploading EvalTable %q because the server doesn't"+
					" support CES EvalTables.",
				name,
			)
			return
		}

		ctx := op.Context(u.extraWork.BeforeEndCtx())
		if err := u.uploadRecord(ctx, msg, runPath); err != nil {
			u.printer.Errorf("Failed to upload EvalTable %q: %v", name, err)
			u.captureError(ctx, err,
				"evaluationVersionID", msg.GetEvaluationVersionId())
		}
	})
}

// Finish waits for the uploads that HandleRequest and HandleRecord started.
func (u *Uploader) Finish() {
	u.wg.Wait()
}

func (u *Uploader) uploadRecord(
	ctx context.Context,
	msg *spb.EvalTableRecord,
	runPath runbranch.RunPath,
) error {
	table, err := EncodeRecord(ctx, msg, runPath, u.settings.GetSyncDir())
	if err != nil {
		return err
	}
	defer u.closeTable(table)

	created, err := u.create(ctx, table, msg.GetTable().GetUploadMediaPaths())
	if err != nil {
		return err
	}
	return created.Finish(ctx)
}

// create uploads the run files that the table's media cells reference,
// then creates the table in CES.
func (u *Uploader) create(
	ctx context.Context,
	table *EncodedTable,
	mediaPaths []string,
) (*CreatedTable, error) {
	if err := u.uploadMedia(mediaPaths); err != nil {
		return nil, err
	}
	return u.Create(ctx, table)
}

// errorResponse returns the response to a request whose table failed to
// be created.
func (u *Uploader) errorResponse(
	ctx context.Context,
	err error,
) *spb.UploadEvalTableResponse {
	if IsUsageError(err) {
		return &spb.UploadEvalTableResponse{
			Error: &spb.ErrorInfo{
				Code:    spb.ErrorInfo_USAGE,
				Message: err.Error(),
			},
		}
	}

	u.captureError(ctx, err)
	return &spb.UploadEvalTableResponse{
		Error: &spb.ErrorInfo{Message: err.Error()},
	}
}

// captureError reports an unexpected upload error.
//
// It skips usage errors, and uploads stopped by the client or the run
// ending.
func (u *Uploader) captureError(ctx context.Context, err error, args ...any) {
	if IsUsageError(err) || ctx.Err() != nil {
		return
	}
	u.logger.CaptureError(
		"evaltables",
		fmt.Errorf("evaltables: failed to upload EvalTable: %v", err),
		args...,
	)
}

func (u *Uploader) closeTable(table *EncodedTable) {
	if err := table.Close(); err != nil {
		u.logger.CaptureError("evaltables", err)
	}
}

// uploadMedia uploads media files, given as paths relative to the run's
// files directory.
func (u *Uploader) uploadMedia(mediaPaths []string) error {
	relativePaths := make([]paths.RelativePath, len(mediaPaths))
	for i, path := range mediaPaths {
		relativePath, err := paths.Relative(path)
		if err != nil {
			return fmt.Errorf("evaltables: bad media path: %v", err)
		}
		relativePaths[i] = *relativePath
	}

	for _, path := range relativePaths {
		u.runfiles.UploadNow(path, filetransfer.RunFileKindMedia)
	}
	return nil
}

func respond(request *runwork.Request, response *spb.UploadEvalTableResponse) {
	request.Respond(&spb.ServerResponse{
		ServerResponseType: &spb.ServerResponse_ResultCommunicate{
			ResultCommunicate: &spb.Result{
				ResultType: &spb.Result_Response{
					Response: &spb.Response{
						ResponseType: &spb.Response_UploadEvalTableResponse{
							UploadEvalTableResponse: response,
						},
					},
				},
			},
		},
	})
}
