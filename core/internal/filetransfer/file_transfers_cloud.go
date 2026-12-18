//go:build !wandb_no_cloud_references

package filetransfer

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/wandb/wandb/core/internal/observability"
)

func newCloudTransfers(logger *observability.CoreLogger, stats FileTransferStats) *FileTransfers {
	return &FileTransfers{
		GCS:   NewGCSFileTransfer(nil, logger, stats),
		S3:    NewS3FileTransfer(nil, logger, stats),
		Azure: NewAzureFileTransfer(nil, logger, stats),
	}
}

// parseCloudReference parses the reference path and returns the bucket name and
// object name.
func parseCloudReference(
	reference string,
	expectedScheme string,
) (bucketName, objectName string, err error) {
	uriParts, err := url.Parse(reference)
	if err != nil {
		return "", "", err
	}
	if uriParts.Scheme != expectedScheme {
		err := fmt.Errorf("invalid %s URI %s", expectedScheme, reference)
		return "", "", err
	}
	bucketName = uriParts.Host
	objectName = strings.TrimPrefix(uriParts.Path, "/")
	return bucketName, objectName, nil
}
