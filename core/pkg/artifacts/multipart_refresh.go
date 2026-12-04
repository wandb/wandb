package artifacts

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
)

const (
	// multipartRefreshBatchSize is the number of part URLs requested in one
	// refresh call: the part that is about to start and the parts after it.
	multipartRefreshBatchSize = 8

	// multipartFreshURLAge is how long a part URL counts as new.
	//
	// A URL fetched ahead is used only while it is newer than this, and a
	// part rejected with a URL newer than this did not fail because the URL
	// expired. The server never signs a URL that is valid for less than
	// one minute.
	multipartFreshURLAge = 30 * time.Second

	// multipartMaxPartRefreshes is the number of times one part is retried
	// with a new URL.
	multipartMaxPartRefreshes = 3
)

// partFailureKind says what to do with a part that failed to upload.
type partFailureKind int

const (
	// partFailureFinal fails the file.
	partFailureFinal partFailureKind = iota

	// partFailureExpired means storage said the URL expired. The part is
	// retried with a new URL.
	partFailureExpired

	// partFailureMaybeExpired means storage rejected the part without
	// saying why in a way we recognize. The part is retried with a new URL
	// unless its URL was new.
	partFailureMaybeExpired

	// partFailureNoResponse means the upload got no response after the HTTP
	// retries. The part is retried once with a new URL.
	partFailureNoResponse
)

// partFailure is the classification of a part upload error.
type partFailure struct {
	kind partFailureKind

	// statusCode is the HTTP status, or 0 if there was no response.
	statusCode int

	// storageCode is the error code in the storage error body, if any.
	storageCode string
}

// storageError is the XML error body of S3, GCS and S3 compatible storage.
type storageError struct {
	Code    string
	Message string
}

// parseStorageError reads a storage XML error from a response body.
//
// The body may be cut off, so it reads elements until the body ends. It
// returns false if the body is not a storage XML error.
func parseStorageError(body []byte) (storageError, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	// The code and message are ASCII, so read any declared encoding as is.
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}

	var reader storageErrorReader
	for {
		token, err := decoder.Token()
		if err != nil {
			return reader.result, reader.isError
		}
		if !reader.read(token) {
			return storageError{}, false
		}
	}
}

// storageErrorReader collects a storage error from XML tokens.
type storageErrorReader struct {
	result storageError

	// isError is whether the root element is Error.
	isError bool

	// depth is the number of open elements.
	depth int

	// field is the name of the open element under the root, if any.
	field string
}

// read handles the next token of the body. It returns false if the body is
// not a storage XML error.
func (r *storageErrorReader) read(token xml.Token) bool {
	switch t := token.(type) {
	case xml.StartElement:
		r.depth++
		if r.depth == 1 && t.Name.Local != "Error" {
			return false
		}
		r.isError = true
		if r.depth == 2 {
			r.field = t.Name.Local
		}
	case xml.EndElement:
		r.depth--
		r.field = ""
	case xml.CharData:
		if r.depth == 2 {
			r.addText(string(t))
		}
	}
	return true
}

// addText adds text of the open field to the result.
func (r *storageErrorReader) addText(text string) {
	switch r.field {
	case "Code":
		r.result.Code += text
	case "Message":
		r.result.Message += text
	}
}

// classifyPartFailure decides what to do with a part that failed to upload.
//
// It does not know whether the upload was cancelled. The caller checks that.
func classifyPartFailure(err error) partFailure {
	var requestErr *filetransfer.UploadRequestError
	if errors.As(err, &requestErr) {
		// Only a request that the HTTP client retried and gave up on counts.
		// That includes storage answering with a 5xx status every time: by
		// then the URL may have expired. An error that is not retried, like
		// an untrusted certificate, fails as before.
		//
		// Storage that answered 429 every time is limiting requests. A new
		// URL does not help with that, so it fails as before.
		var retryErr *api.RetryError
		if !errors.As(err, &retryErr) {
			return partFailure{kind: partFailureFinal}
		}
		if retryErr.LastStatusCode == http.StatusTooManyRequests {
			return partFailure{kind: partFailureFinal, statusCode: retryErr.LastStatusCode}
		}
		return partFailure{kind: partFailureNoResponse, statusCode: retryErr.LastStatusCode}
	}

	var httpErr *filetransfer.UploadHTTPError
	if !errors.As(err, &httpErr) {
		return partFailure{kind: partFailureFinal}
	}

	failure := partFailure{kind: partFailureFinal, statusCode: httpErr.StatusCode}
	switch httpErr.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
	default:
		return failure
	}

	if httpErr.BodyErr != nil {
		failure.kind = partFailureMaybeExpired
		return failure
	}

	storageErr, ok := parseStorageError(httpErr.Body)
	if !ok {
		// Not from storage, for example an HTML page from a proxy.
		return failure
	}
	failure.storageCode = storageErr.Code

	switch storageErr.Code {
	case "ExpiredToken":
		failure.kind = partFailureExpired
	case "BadDigest", "EntityTooLarge", "SecurityPolicyViolated":
		failure.kind = partFailureFinal
	default:
		if strings.Contains(storageErr.Message, "Request has expired") {
			failure.kind = partFailureExpired
		} else {
			failure.kind = partFailureMaybeExpired
		}
	}
	return failure
}

// partURL is an upload URL of one part.
type partURL struct {
	url string

	// fetchedAt is when the server returned the URL, in wall clock time so
	// that time the machine spent asleep counts.
	fetchedAt time.Time

	// rejected is whether storage rejected an upload with this URL.
	rejected bool
}

// multipartURLRefresher hands out the part URLs of one multipart upload
// and gets new ones from the server once a part is rejected.
type multipartURLRefresher struct {
	ctx           context.Context
	graphqlClient graphql.Client
	logger        *observability.CoreLogger

	fileName    string
	artifactID  string
	storagePath string
	uploadID    string

	// parts is the number and MD5 of every part, ordered by part number.
	parts []gql.UploadPartsInput

	// now returns the current time.
	now func() time.Time

	// mu guards the fields below. It is not held during a refresh call.
	mu sync.Mutex

	// refreshDone is closed when the refresh call that is in progress ends.
	// It is nil when no call is in progress. Only one call runs at a time,
	// so that parts that start together share its result.
	refreshDone chan struct{}

	// refreshing is whether a part of this upload was rejected. From then
	// on every part gets a new URL before it starts.
	refreshing bool

	// failed is whether a part of this upload failed for good or a refresh
	// call failed, which fails the file. No more URLs are fetched after that.
	failed bool

	// refreshErr is the error of the refresh call that failed, if one did.
	refreshErr error

	// urls is the latest URL of every part, ordered like parts.
	urls []partURL
}

// newMultipartURLRefresher returns a refresher that starts with the URLs
// the server returned when the upload was created.
func newMultipartURLRefresher(
	ctx context.Context,
	graphqlClient graphql.Client,
	logger *observability.CoreLogger,
	fileInfo serverFileResponse,
	parts []gql.UploadPartsInput,
) (*multipartURLRefresher, error) {
	if fileInfo.artifactID == "" {
		return nil, fmt.Errorf("no artifact ID for multipart upload of %s", fileInfo.name)
	}
	if fileInfo.storagePath == nil {
		return nil, fmt.Errorf("no storage path for multipart upload of %s", fileInfo.name)
	}
	if len(fileInfo.multipartUploadInfo) != len(parts) {
		return nil, fmt.Errorf(
			"expected %d part URLs for %s, got %d",
			len(parts), fileInfo.name, len(fileInfo.multipartUploadInfo),
		)
	}

	urls := make([]partURL, len(parts))
	for i, part := range fileInfo.multipartUploadInfo {
		if part.PartNumber != parts[i].PartNumber {
			return nil, fmt.Errorf(
				"expected a URL for part %d of %s, got part %d",
				parts[i].PartNumber, fileInfo.name, part.PartNumber,
			)
		}
		urls[i] = partURL{url: part.UploadUrl, fetchedAt: fileInfo.receivedAt.Round(0)}
	}

	return &multipartURLRefresher{
		ctx:           ctx,
		graphqlClient: graphqlClient,
		logger:        logger,
		fileName:      fileInfo.name,
		artifactID:    fileInfo.artifactID,
		storagePath:   *fileInfo.storagePath,
		uploadID:      fileInfo.uploadID,
		parts:         parts,
		now:           func() time.Time { return time.Now().Round(0) },
		urls:          urls,
	}, nil
}

// urlForPart returns the URL to upload the part at index with, and when
// the server returned it.
//
// Before any part is rejected this is the URL the upload was created with.
// After that, it is a URL newer than multipartFreshURLAge that storage has
// not rejected, fetched from the server if there is none.
func (r *multipartURLRefresher) urlForPart(index int) (partURL, error) {
	for {
		r.mu.Lock()
		current := r.urls[index]
		if r.usableLocked(current) {
			r.mu.Unlock()
			return current, nil
		}
		if r.failed {
			err := r.failureLocked()
			r.mu.Unlock()
			return partURL{}, err
		}

		done := r.refreshDone
		if done == nil {
			done = make(chan struct{})
			r.refreshDone = done
			r.mu.Unlock()
			return r.refreshFrom(index, done)
		}
		r.mu.Unlock()

		// Wait for the call in progress. It may include this part.
		select {
		case <-done:
		case <-r.ctx.Done():
			return partURL{}, r.ctx.Err()
		}
	}
}

// failureLocked returns why no more URLs are fetched. The caller holds mu.
func (r *multipartURLRefresher) failureLocked() error {
	if r.refreshErr != nil {
		return r.refreshErr
	}
	return fmt.Errorf(
		"not refreshing multipart upload URLs of %s: another part failed",
		r.fileName,
	)
}

// usableLocked reports whether a part can start with the URL. The caller
// holds mu.
func (r *multipartURLRefresher) usableLocked(url partURL) bool {
	if !r.refreshing {
		return true
	}
	return !url.rejected && r.now().Sub(url.fetchedAt) < multipartFreshURLAge
}

// refreshFrom gets new URLs for the part at index and the parts after it,
// stores them and returns the URL of the part at index.
//
// The caller has set refreshDone to done and does not hold mu. Parts that
// wait for done continue when the call ends.
func (r *multipartURLRefresher) refreshFrom(index int, done chan struct{}) (partURL, error) {
	refreshed, err := r.refresh(index)

	// Record a failure before the waiting parts continue, so that they fail
	// with the same error and do not repeat the call.
	r.mu.Lock()
	if err == nil {
		copy(r.urls[index:], refreshed)
	} else {
		r.failed = true
		r.refreshErr = err
	}
	r.refreshDone = nil
	r.mu.Unlock()
	close(done)

	if err != nil {
		return partURL{}, err
	}
	return refreshed[0], nil
}

// reject records that storage rejected an upload of the part at index
// with the given URL. From then on every part of the upload gets a new URL
// before it starts.
func (r *multipartURLRefresher) reject(index int, url string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.refreshing = true
	if r.urls[index].url == url {
		r.urls[index].rejected = true
	}
}

// fail records that a part of the upload failed for good.
func (r *multipartURLRefresher) fail() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.failed = true
}

// refresh gets new URLs for the part at index and the parts after it, up
// to multipartRefreshBatchSize parts. The URLs are in the order of the parts.
func (r *multipartURLRefresher) refresh(index int) ([]partURL, error) {
	end := min(index+multipartRefreshBatchSize, len(r.parts))
	batch := r.parts[index:end]

	response, err := gql.RefreshArtifactMultipartUploadURLs(
		r.ctx, r.graphqlClient,
		r.artifactID, r.storagePath, r.uploadID, batch,
	)
	if err != nil {
		return nil, fmt.Errorf("refreshing multipart upload URLs of %s: %w", r.fileName, err)
	}
	payload := response.GetRefreshArtifactMultipartUploadURLs()
	if payload == nil {
		return nil, fmt.Errorf("refreshing multipart upload URLs of %s: empty response", r.fileName)
	}

	urlByPartNumber := make(map[int64]string, len(batch))
	for _, part := range payload.GetUploadUrlParts() {
		urlByPartNumber[part.GetPartNumber()] = part.GetUploadUrl()
	}

	fetchedAt := r.now()
	refreshed := make([]partURL, len(batch))
	for i, part := range batch {
		url, ok := urlByPartNumber[part.PartNumber]
		if !ok || url == "" {
			return nil, fmt.Errorf(
				"refreshing multipart upload URLs of %s: no URL for part %d",
				r.fileName, part.PartNumber,
			)
		}
		refreshed[i] = partURL{url: url, fetchedAt: fetchedAt}
	}

	r.logger.Info(
		"artifacts: refreshed multipart upload URLs",
		"fileName", r.fileName,
		"firstPart", batch[0].PartNumber,
		"numParts", len(batch),
	)
	return refreshed, nil
}

// multipartPartTask uploads one part of a multipart upload and retries it
// with a new URL when the URL it had expired.
type multipartPartTask struct {
	upload    *filetransfer.DefaultUploadTask
	refresher *multipartURLRefresher

	// index is the position of the part in the refresher's parts.
	index int

	// retryContext returns the context for a retry of the upload and a
	// function to call when the retry ends. Each try of the upload tracks
	// its own progress.
	retryContext func() (context.Context, func())
}

// Execute implements filetransfer.Task.
//
// It runs once the part has an upload slot, so the URL is chosen when the
// part starts and not when it is queued.
func (t *multipartPartTask) Execute(fts *filetransfer.FileTransfers) error {
	r := t.refresher
	partNumber := r.parts[t.index].PartNumber

	refreshes := 0
	refreshedAfterNoResponse := false
	var rejection error
	for {
		current, err := r.urlForPart(t.index)
		if err != nil {
			r.fail()
			return withRejection(err, partNumber, rejection)
		}

		t.upload.Url = current.url
		err = t.uploadOnce(fts, refreshes > 0)
		if err == nil {
			return nil
		}
		urlAge := r.now().Sub(current.fetchedAt)

		failure := classifyPartFailure(err)
		retry := t.retryWithNewURL(failure, urlAge, refreshes, refreshedAfterNoResponse)
		if failure.kind == partFailureNoResponse {
			refreshedAfterNoResponse = true
		}

		r.logger.Warn(
			"artifacts: multipart part upload failed",
			"fileName", r.fileName,
			"partNumber", partNumber,
			"status", failure.statusCode,
			"storageCode", failure.storageCode,
			"urlAgeSeconds", int(urlAge.Seconds()),
			"refreshes", refreshes,
			"retryWithNewURL", retry,
			"error", err,
		)
		if !retry {
			r.fail()
			return err
		}

		refreshes++
		rejection = err
		r.reject(t.index, current.url)
	}
}

// retryWithNewURL decides whether a part that failed to upload is retried
// with a new URL.
//
// urlAge is the age of the URL when the upload failed, refreshes is the
// number of new URLs the part has used, and refreshedAfterNoResponse is
// whether it already got a new URL after an upload with no response.
func (t *multipartPartTask) retryWithNewURL(
	failure partFailure,
	urlAge time.Duration,
	refreshes int,
	refreshedAfterNoResponse bool,
) bool {
	if refreshes >= multipartMaxPartRefreshes || t.cancelled() {
		return false
	}

	switch failure.kind {
	case partFailureExpired:
		return true
	case partFailureMaybeExpired:
		// A URL this new has not expired, so the error is real.
		return urlAge >= multipartFreshURLAge
	case partFailureNoResponse:
		return !refreshedAfterNoResponse
	default:
		return false
	}
}

// withRejection adds why the part needed a new URL to the error of getting
// one. rejection is nil if storage did not reject the part.
func withRejection(err error, partNumber int64, rejection error) error {
	if rejection == nil {
		return err
	}
	return fmt.Errorf("%w (part %d failed with: %v)", err, partNumber, rejection)
}

// uploadOnce uploads the part with the URL set on the upload task.
func (t *multipartPartTask) uploadOnce(fts *filetransfer.FileTransfers, isRetry bool) error {
	if isRetry && t.retryContext != nil {
		ctx, done := t.retryContext()
		defer done()

		firstContext := t.upload.Context
		t.upload.Context = ctx
		defer func() { t.upload.Context = firstContext }()
	}
	return t.upload.Execute(fts)
}

// cancelled reports whether the upload or the artifact save was cancelled
// or ran out of time.
func (t *multipartPartTask) cancelled() bool {
	if t.refresher.ctx.Err() != nil {
		return true
	}
	return t.upload.Context != nil && t.upload.Context.Err() != nil
}

// Complete implements filetransfer.Task.
func (t *multipartPartTask) Complete(fts filetransfer.FileTransferStats) {
	t.upload.Complete(fts)
}

// String implements filetransfer.Task.
func (t *multipartPartTask) String() string { return t.upload.String() }

// SetError implements filetransfer.Task.
func (t *multipartPartTask) SetError(err error) { t.upload.SetError(err) }
