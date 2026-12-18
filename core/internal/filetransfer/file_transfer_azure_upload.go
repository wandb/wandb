package filetransfer

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"

	"github.com/wandb/wandb/core/internal/observability"
)

// Presigned Azure uploads are also used for ordinary run files.
type azureUploader struct {
	logger            *observability.CoreLogger
	fileTransferStats FileTransferStats
	blockBlobClient   AzureBlockBlobClient
}

type AzureBlockBlobClient interface {
	UploadStream(
		ctx context.Context,
		body io.Reader,
		options *blockblob.UploadStreamOptions,
	) (blockblob.UploadStreamResponse, error)
}

// Upload implements ArtifactFileTransfer.Upload
func (ft *azureUploader) Upload(task *DefaultUploadTask) error {
	ft.logger.Debug("Azure file transfer: uploading file", "path", task.Path, "url", task.Url)

	// open the file for reading and defer closing it
	file, err := os.Open(task.Path)
	if err != nil {
		return err
	}
	defer func(file *os.File) {
		err := file.Close()
		if err != nil {
			ft.logger.CaptureError(
				"filetransfer",
				fmt.Errorf(
					"azure file transfer: upload: error closing file %s: %v",
					task.Path,
					err,
				))
		}
	}(file)

	requestBody, err := getUploadRequestBody(task, file, ft.fileTransferStats, ft.logger)
	if err != nil {
		return err
	}

	resp, err := ft.uploadBlob(task, requestBody)
	if err != nil {
		return err
	}
	task.Response = resp

	return nil
}

// uploadBlob uploads the given request body to a blob at task.Url.
func (ft *azureUploader) uploadBlob(
	task *DefaultUploadTask,
	requestBody io.Reader,
) (*http.Response, error) {
	clientOptions := blockblob.ClientOptions{
		ClientOptions: azcore.ClientOptions{
			Retry: policy.RetryOptions{
				MaxRetries: 0,
			},
		},
	}
	blockBlobClient := ft.blockBlobClient
	if blockBlobClient == nil {
		client, err := blockblob.NewClientWithNoCredential(task.Url, &clientOptions)
		if err != nil {
			return nil, err
		}
		blockBlobClient = client
	}

	uploadOptions := blockblob.UploadStreamOptions{
		Concurrency: 4,
		BlockSize:   4 * 1024,
		HTTPHeaders: &blob.HTTPHeaders{},
	}

	if md5b64 := task.Headers.Get("Content-MD5"); md5b64 != "" {
		md5, err := base64.StdEncoding.DecodeString(md5b64)
		if err != nil {
			return nil, err
		}
		uploadOptions.HTTPHeaders.BlobContentMD5 = md5
	}
	if contentType := task.Headers.Get("Content-Type"); contentType != "" {
		uploadOptions.HTTPHeaders.BlobContentType = &contentType
	}

	resp, err := blockBlobClient.UploadStream(context.Background(), requestBody, &uploadOptions)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: 200,
		Status:     "OK",
		Header:     getHeadersFromResponse(resp),
	}, nil
}

// getHeadersFromResponse gets the relevant headers from the upload response.
func getHeadersFromResponse(resp blockblob.UploadStreamResponse) http.Header {
	header := http.Header{}
	if resp.ETag != nil {
		header.Set("ETag", string(*resp.ETag))
	}
	if resp.ClientRequestID != nil {
		header.Set("Client-Request-ID", *resp.ClientRequestID)
	}
	if resp.RequestID != nil {
		header.Set("Request-ID", *resp.RequestID)
	}
	if resp.Date != nil {
		header.Set("Date", resp.Date.Format(time.UnixDate))
	}
	if resp.LastModified != nil {
		header.Set("Last-Modified", resp.LastModified.Format(time.UnixDate))
	}
	header.Set("Content-MD5", base64.StdEncoding.EncodeToString(resp.ContentMD5))
	return header
}
