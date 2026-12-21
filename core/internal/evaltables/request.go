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

// HandleRequest uploads the table in an UploadEvalTableRequest of the run
// at runPath in the background, then responds to the request.
//
// Cancelling the request or ending the run stops the upload.
func (u *Uploader) HandleRequest(
	msg *spb.UploadEvalTableRequest,
	runPath runbranch.RunPath,
	request *runwork.Request,
) {
	op := u.operations.New(
		fmt.Sprintf("uploading eval table %s", msg.GetTable().GetName()))

	u.wg.Go(func() {
		defer op.Finish()

		beforeEndCtx := u.extraWork.BeforeEndCtx()
		ctx := beforeEndCtx
		if request != nil {
			ctx = request.Context()
			cleanup := context.AfterFunc(beforeEndCtx, request.WillNotRespond)
			defer cleanup()
		}

		respond(request, u.uploadRequest(op.Context(ctx), msg, runPath))
	})
}

// Finish waits for the uploads that HandleRequest started.
func (u *Uploader) Finish() {
	u.wg.Wait()
}

// uploadRequest validates the request's table, then uploads it and the run
// files that its media cells reference.
func (u *Uploader) uploadRequest(
	ctx context.Context,
	msg *spb.UploadEvalTableRequest,
	runPath runbranch.RunPath,
) *spb.UploadEvalTableResponse {
	response, err := u.encodeAndUpload(ctx, msg, runPath)

	switch {
	case IsUsageError(err):
		return &spb.UploadEvalTableResponse{
			Error: &spb.ErrorInfo{
				Code:    spb.ErrorInfo_USAGE,
				Message: err.Error(),
			},
		}
	case err != nil:
		// Don't report uploads stopped by the client or the run ending.
		if ctx.Err() == nil {
			u.logger.CaptureError(
				"evaltables",
				fmt.Errorf("evaltables: failed to upload EvalTable: %v", err),
			)
		}
		return &spb.UploadEvalTableResponse{
			Error: &spb.ErrorInfo{Message: err.Error()},
		}
	default:
		return response
	}
}

func (u *Uploader) encodeAndUpload(
	ctx context.Context,
	msg *spb.UploadEvalTableRequest,
	runPath runbranch.RunPath,
) (*spb.UploadEvalTableResponse, error) {
	table, err := Encode(ctx, msg.GetTable(), runPath)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := table.Close(); err != nil {
			u.logger.CaptureError("evaltables", err)
		}
	}()

	if err := u.uploadMedia(msg.GetTable().GetUploadMediaPaths()); err != nil {
		return nil, err
	}

	return u.Upload(ctx, table)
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
