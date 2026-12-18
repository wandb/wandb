//go:build wandb_no_cloud_references

package filetransfer

import (
	"errors"

	"github.com/wandb/wandb/core/internal/observability"
)

func newCloudTransfers(logger *observability.CoreLogger, stats FileTransferStats) *FileTransfers {
	return &FileTransfers{
		GCS:   unsupportedCloudTransfer{},
		S3:    unsupportedCloudTransfer{},
		Azure: &azureUploader{logger: logger, fileTransferStats: stats},
	}
}

var errCloudReferences = errors.New("wandb-core was built without cloud artifact reference support")

type unsupportedCloudTransfer struct{}

func (unsupportedCloudTransfer) Upload(*DefaultUploadTask) error {
	return errCloudReferences
}

func (unsupportedCloudTransfer) Download(*ReferenceArtifactDownloadTask) error {
	return errCloudReferences
}

func (*azureUploader) Download(*ReferenceArtifactDownloadTask) error {
	return errCloudReferences
}
