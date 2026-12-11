package wbapi

import (
	"context"

	"github.com/wandb/wandb/core/pkg/artifacts"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// ArtifactHandler saves artifacts that no run creates.
type ArtifactHandler struct {
	saver *artifacts.ArtifactSaveManager
}

func NewArtifactHandler(saver *artifacts.ArtifactSaveManager) *ArtifactHandler {
	return &ArtifactHandler{saver: saver}
}

// HandleSaveArtifact uploads an artifact with no run.
//
// It blocks until the save completes or fails.
func (h *ArtifactHandler) HandleSaveArtifact(
	ctx context.Context,
	request *spb.SaveArtifactRequest,
) *spb.ApiResponse {
	artifact := request.GetArtifact()
	switch {
	case artifact == nil:
		return apiErrorResponse("save artifact: no artifact in the request", 0)
	case artifact.GetRunId() != "":
		return apiErrorResponse("save artifact: an artifact without a run must not name a run", 0)
	case !artifact.GetUserCreated():
		return apiErrorResponse("save artifact: an artifact without a run must be user-created", 0)
	case artifact.GetUseAfterCommit():
		return apiErrorResponse("save artifact: use_after_commit needs a run", 0)
	case artifact.GetIncrementalBeta1():
		return apiErrorResponse("save artifact: an incremental artifact needs a run", 0)
	case artifact.GetDistributedId() != "":
		return apiErrorResponse("save artifact: a distributed artifact needs a run", 0)
	}

	result := <-h.saver.SaveWithoutRun(ctx, artifact, request.GetStagingDir())
	if result.Err != nil {
		return apiErrorResponse(result.Err.Error(), 0)
	}

	return &spb.ApiResponse{
		Response: &spb.ApiResponse_SaveArtifactResponse{
			SaveArtifactResponse: &spb.SaveArtifactResponse{
				ArtifactId: result.ArtifactID,
			},
		},
	}
}
