package artifacts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/wboperation"
)

// Storage error bodies. The expired ones are what storage returned for an
// expired part URL in production and in local tests.
const (
	s3ExpiredTokenBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>ExpiredToken</Code><Message>The provided token has expired.</Message><RequestId>R1</RequestId></Error>`

	gcsExpiredTokenBody = `<?xml version='1.0' encoding='UTF-8'?>` +
		`<Error><Code>ExpiredToken</Code><Message>Invalid argument.</Message>` +
		`<Details>The provided token has expired. Request signature expired at: 2026-11-30T10:00:00+00:00</Details></Error>`

	s3RequestExpiredBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>AccessDenied</Code><Message>Request has expired</Message><X-Amz-Expires>300</X-Amz-Expires></Error>`

	coreWeaveExpiredBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>ExpiredToken</Code><Message>Request has expired.</Message></Error>`

	accessDeniedBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`

	badDigestBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>BadDigest</Code><Message>The Content-MD5 you specified did not match what we received.</Message></Error>`
)

func httpError(statusCode int, body string) error {
	return &filetransfer.UploadHTTPError{
		StatusCode: statusCode,
		Status:     fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode)),
		Body:       []byte(body),
	}
}

// noResponseError is the error of an upload that the HTTP client retried
// and gave up on.
func noResponseError() error {
	return &filetransfer.UploadRequestError{Err: &api.RetryError{
		Inner:      errors.New("giving up after 21 attempt(s)"),
		LastStatus: "connection reset by peer",
	}}
}

// retriedStatusError is the error of an upload that the HTTP client gave up
// on after storage answered with the status every time.
func retriedStatusError(statusCode int) error {
	return &filetransfer.UploadRequestError{Err: &api.RetryError{
		Inner:          errors.New("giving up after 21 attempt(s)"),
		LastStatus:     fmt.Sprintf("HTTP %d: slow down", statusCode),
		LastStatusCode: statusCode,
	}}
}

func TestClassifyPartFailure(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want partFailureKind
	}{
		{"S3 400 ExpiredToken", httpError(400, s3ExpiredTokenBody), partFailureExpired},
		{"GCS 400 ExpiredToken", httpError(400, gcsExpiredTokenBody), partFailureExpired},
		{"S3 403 Request has expired", httpError(403, s3RequestExpiredBody), partFailureExpired},
		{"CoreWeave 403 ExpiredToken", httpError(403, coreWeaveExpiredBody), partFailureExpired},
		{"400 BadDigest", httpError(400, badDigestBody), partFailureFinal},
		{"503 after the HTTP retries", retriedStatusError(503), partFailureNoResponse},
		{"429 after the HTTP retries", retriedStatusError(429), partFailureFinal},
		{
			"400 EntityTooLarge",
			httpError(400, `<Error><Code>EntityTooLarge</Code></Error>`),
			partFailureFinal,
		},
		{
			"403 SecurityPolicyViolated",
			httpError(403, `<Error><Code>SecurityPolicyViolated</Code></Error>`),
			partFailureFinal,
		},
		{
			"403 HTML page from a proxy",
			httpError(403, `<html><body>Forbidden</body></html>`),
			partFailureFinal,
		},
		{"403 empty body", httpError(403, ""), partFailureFinal},
		{"403 other storage error", httpError(403, accessDeniedBody), partFailureMaybeExpired},
		{
			"401 storage error",
			httpError(401, `<Error><Code>InvalidToken</Code></Error>`),
			partFailureMaybeExpired,
		},
		{
			"400 body cannot be read",
			&filetransfer.UploadHTTPError{
				StatusCode: 400,
				Status:     "400 Bad Request",
				BodyErr:    errors.New("unexpected EOF"),
			},
			partFailureMaybeExpired,
		},
		{
			"404 storage error",
			httpError(404, `<Error><Code>NoSuchUpload</Code></Error>`),
			partFailureFinal,
		},
		{"500", httpError(500, s3ExpiredTokenBody), partFailureFinal},
		{"400 not from storage", httpError(400, `{"error": "bad request"}`), partFailureFinal},
		{"no response after HTTP retries", noResponseError(), partFailureNoResponse},
		{
			"request error that is not retried",
			&filetransfer.UploadRequestError{
				Err: errors.New("x509: certificate signed by unknown authority"),
			},
			partFailureFinal,
		},
		{"local error", errors.New("open file: no such file"), partFailureFinal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, classifyPartFailure(tt.err).kind)
		})
	}
}

func TestClassifyPartFailure_ReportsStatusAndStorageCode(t *testing.T) {
	failure := classifyPartFailure(httpError(403, coreWeaveExpiredBody))

	assert.Equal(t, 403, failure.statusCode)
	assert.Equal(t, "ExpiredToken", failure.storageCode)
}

func TestParseStorageError_OtherEncoding(t *testing.T) {
	body := `<?xml version="1.0" encoding="ISO-8859-1"?><Error><Code>ExpiredToken</Code></Error>`

	storageErr, ok := parseStorageError([]byte(body))

	assert.True(t, ok)
	assert.Equal(t, "ExpiredToken", storageErr.Code)
}

func TestParseStorageError_CutOffBody(t *testing.T) {
	// The upload error keeps the first 1024 bytes of the body.
	body := `<?xml version="1.0"?><Error><Code>ExpiredToken</Code><Message>The provided tok`

	storageErr, ok := parseStorageError([]byte(body))

	assert.True(t, ok)
	assert.Equal(t, "ExpiredToken", storageErr.Code)
}

// fakeStorage is a file transfer that answers uploads by URL.
type fakeStorage struct {
	mu sync.Mutex

	// respond returns the result of an upload to a URL. A nil respond
	// accepts every upload.
	respond func(url string) error

	// uploadedURLs is the URL of every upload, in order.
	uploadedURLs []string
}

func (s *fakeStorage) Upload(task *filetransfer.DefaultUploadTask) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.uploadedURLs = append(s.uploadedURLs, task.Url)
	if s.respond != nil {
		if err := s.respond(task.Url); err != nil {
			return err
		}
	}
	task.Response = &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Etag": {"etag-of-" + task.Url}},
	}
	return nil
}

func (s *fakeStorage) Download(*filetransfer.DefaultDownloadTask) error {
	return errors.New("not implemented")
}

func (s *fakeStorage) urls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.uploadedURLs...)
}

// refreshRequest is the variables of one refresh call.
type refreshRequest struct {
	ArtifactID  string                 `json:"artifactID"`
	StoragePath string                 `json:"storagePath"`
	UploadID    string                 `json:"uploadID"`
	UploadParts []gql.UploadPartsInput `json:"uploadParts"`
}

func (r refreshRequest) partNumbers() []int64 {
	numbers := make([]int64, len(r.UploadParts))
	for i, part := range r.UploadParts {
		numbers[i] = part.PartNumber
	}
	return numbers
}

// fakeServer is a GraphQL client that signs new part URLs and completes
// multipart uploads.
//
// The URL of part N from refresh call K is "refresh-K/part-N".
type fakeServer struct {
	mu sync.Mutex

	// refreshErr fails every refresh call if it is set.
	refreshErr error

	// onRefresh, if set, runs at the start of every refresh call, outside
	// the lock.
	onRefresh func()

	// editRefreshed, if set, changes the parts of a refresh response.
	editRefreshed func(parts []map[string]any) []map[string]any

	// urlPrefix is put in front of the URLs of refresh responses.
	urlPrefix string

	refreshes []refreshRequest

	// completedParts is the parts of the complete call, if there was one.
	completedParts []gql.UploadPartsInput
}

func (s *fakeServer) MakeRequest(
	_ context.Context,
	req *graphql.Request,
	resp *graphql.Response,
) error {
	if req.OpName == "RefreshArtifactMultipartUploadURLs" && s.onRefresh != nil {
		s.onRefresh()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	variables, err := json.Marshal(req.Variables)
	if err != nil {
		return err
	}

	switch req.OpName {
	case "RefreshArtifactMultipartUploadURLs":
		var request refreshRequest
		if err := json.Unmarshal(variables, &request); err != nil {
			return err
		}
		s.refreshes = append(s.refreshes, request)
		if s.refreshErr != nil {
			return s.refreshErr
		}

		parts := make([]map[string]any, len(request.UploadParts))
		for i, part := range request.UploadParts {
			parts[i] = map[string]any{
				"partNumber": part.PartNumber,
				"uploadUrl": fmt.Sprintf(
					"%srefresh-%d/part-%d", s.urlPrefix, len(s.refreshes), part.PartNumber),
			}
		}
		if s.editRefreshed != nil {
			parts = s.editRefreshed(parts)
		}
		return fillResponse(resp, map[string]any{
			"refreshArtifactMultipartUploadURLs": map[string]any{"uploadUrlParts": parts},
		})

	case "CompleteMultipartUploadArtifact":
		var request struct {
			CompletedParts []gql.UploadPartsInput `json:"completedParts"`
		}
		if err := json.Unmarshal(variables, &request); err != nil {
			return err
		}
		s.completedParts = request.CompletedParts
		return fillResponse(resp, map[string]any{
			"completeMultipartUploadArtifact": map[string]any{"digest": "digest"},
		})
	}
	return fmt.Errorf("unexpected operation %s", req.OpName)
}

func fillResponse(resp *graphql.Response, data map[string]any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, resp.Data)
}

func (s *fakeServer) refreshRequests() []refreshRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]refreshRequest(nil), s.refreshes...)
}

// fakeClock is a clock that tests move by hand.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// refreshFixture is one multipart upload whose first URLs are
// "first/part-N" and were returned by the server urlAge ago.
type refreshFixture struct {
	storage   *fakeStorage
	server    *fakeServer
	clock     *fakeClock
	refresher *multipartURLRefresher
	transfers *filetransfer.FileTransfers
}

func newRefreshFixture(t *testing.T, numParts int, urlAge time.Duration) *refreshFixture {
	t.Helper()

	clock := &fakeClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	server := &fakeServer{}
	storage := &fakeStorage{}

	storagePath := "wandb_artifacts/1/2/abc"
	fileInfo := serverFileResponse{
		name:            "big.bin",
		birthArtifactID: "birth-artifact-id",
		artifactID:      "artifact-id",
		uploadID:        "upload-id",
		storagePath:     &storagePath,
		receivedAt:      clock.Now().Add(-urlAge),
	}
	fileInfo.multipartUploadInfo = firstPartURLs(numParts)
	parts := make([]gql.UploadPartsInput, numParts)
	for i := range numParts {
		parts[i] = gql.UploadPartsInput{
			PartNumber: int64(i + 1),
			HexMD5:     fmt.Sprintf("md5-of-part-%d", i+1),
		}
	}

	refresher, err := newMultipartURLRefresher(
		context.Background(), server, observabilitytest.NewTestLogger(t), fileInfo, parts,
	)
	require.NoError(t, err)
	refresher.now = clock.Now

	return &refreshFixture{
		storage:   storage,
		server:    server,
		clock:     clock,
		refresher: refresher,
		transfers: &filetransfer.FileTransfers{Default: storage},
	}
}

// firstPartURLs returns the URLs a multipart upload is created with:
// "first/part-N" for part N.
func firstPartURLs(numParts int) multipartUploadInfo {
	info := make(multipartUploadInfo, numParts)
	for i := range info {
		info[i].PartNumber = int64(i + 1)
		info[i].UploadUrl = fmt.Sprintf("first/part-%d", i+1)
	}
	return info
}

// uploadPart uploads the part with the given number.
func (f *refreshFixture) uploadPart(partNumber int) error {
	task := &multipartPartTask{
		upload:    &filetransfer.DefaultUploadTask{Name: "big.bin"},
		refresher: f.refresher,
		index:     partNumber - 1,
	}
	return task.Execute(f.transfers)
}

// rejectFirstURLs makes storage reject the URLs the upload was created
// with.
func (f *refreshFixture) rejectFirstURLs(err error) {
	f.storage.respond = func(url string) error {
		if strings.HasPrefix(url, "first/") {
			return err
		}
		return nil
	}
}

func TestMultipartPartTask_UsesFirstURLWhenStorageAcceptsIt(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)

	err := f.uploadPart(2)

	require.NoError(t, err)
	assert.Equal(t, []string{"first/part-2"}, f.storage.urls())
	assert.Empty(t, f.server.refreshRequests())
}

func TestMultipartPartTask_RetriesExpiredPartWithNewURL(t *testing.T) {
	f := newRefreshFixture(t, 20, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))

	err := f.uploadPart(5)

	require.NoError(t, err)
	assert.Equal(t, []string{"first/part-5", "refresh-1/part-5"}, f.storage.urls())

	requests := f.server.refreshRequests()
	require.Len(t, requests, 1)
	// The artifact being saved, which is PENDING, and not the artifact an
	// earlier version of the file was first uploaded for.
	assert.Equal(t, "artifact-id", requests[0].ArtifactID)
	assert.Equal(t, "wandb_artifacts/1/2/abc", requests[0].StoragePath)
	assert.Equal(t, "upload-id", requests[0].UploadID)
	// The part that is about to start and the next 7.
	assert.Equal(t, []int64{5, 6, 7, 8, 9, 10, 11, 12}, requests[0].partNumbers())
	// The MD5 of the part, as in createArtifactFiles, and not its ETag.
	assert.Equal(t, "md5-of-part-5", requests[0].UploadParts[0].HexMD5)
}

func TestMultipartPartTask_RefreshStopsAtTheLastPart(t *testing.T) {
	f := newRefreshFixture(t, 10, time.Hour)
	f.rejectFirstURLs(httpError(400, s3ExpiredTokenBody))

	err := f.uploadPart(9)

	require.NoError(t, err)
	requests := f.server.refreshRequests()
	require.Len(t, requests, 1)
	assert.Equal(t, []int64{9, 10}, requests[0].partNumbers())
}

func TestMultipartPartTask_AfterARejectionPartsStartWithNewURLs(t *testing.T) {
	f := newRefreshFixture(t, 20, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	require.NoError(t, f.uploadPart(1))

	// Part 2 starts while its URL from the first refresh is new.
	f.clock.Advance(10 * time.Second)
	require.NoError(t, f.uploadPart(2))

	// Part 3 starts after that URL is no longer new.
	f.clock.Advance(25 * time.Second)
	require.NoError(t, f.uploadPart(3))

	assert.Equal(t,
		[]string{"first/part-1", "refresh-1/part-1", "refresh-1/part-2", "refresh-2/part-3"},
		f.storage.urls())
	requests := f.server.refreshRequests()
	require.Len(t, requests, 2)
	assert.Equal(t, []int64{3, 4, 5, 6, 7, 8, 9, 10}, requests[1].partNumbers())
}

func TestMultipartPartTask_PartsThatStartDuringARefreshShareIt(t *testing.T) {
	f := newRefreshFixture(t, 8, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	refreshStarted := make(chan struct{})
	finishRefresh := make(chan struct{})
	var once sync.Once
	f.server.onRefresh = func() {
		once.Do(func() { close(refreshStarted) })
		<-finishRefresh
	}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	wg.Go(func() { errs[0] = f.uploadPart(1) })
	// Parts 2 to 8 start while the refresh call of part 1 is in progress.
	<-refreshStarted
	for partNumber := 2; partNumber <= 8; partNumber++ {
		wg.Go(func() { errs[partNumber-1] = f.uploadPart(partNumber) })
	}
	// Give them time to ask for a URL. Without this the test still passes,
	// but it would not notice a second call.
	time.Sleep(50 * time.Millisecond)
	close(finishRefresh)
	wg.Wait()

	for _, err := range errs {
		assert.NoError(t, err)
	}
	assert.Len(t, f.server.refreshRequests(), 1)
	// Parts 2 to 8 never used the URL they were created with.
	assert.Len(t, f.storage.urls(), 9)
}

func TestMultipartPartTask_RejectionAfterAnotherPartRefreshedUsesTheNewURL(t *testing.T) {
	f := newRefreshFixture(t, 8, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	// Part 2 got its first URL before part 1 was rejected.
	first, err := f.refresher.urlForPart(1)
	require.NoError(t, err)
	require.NoError(t, f.uploadPart(1))

	// Part 2 is rejected with its first URL after the refresh of part 1,
	// which also returned a URL for part 2.
	f.refresher.reject(1, first.url)
	current, err := f.refresher.urlForPart(1)

	require.NoError(t, err)
	assert.Equal(t, "refresh-1/part-2", current.url)
	assert.Len(t, f.server.refreshRequests(), 1)
}

func TestMultipartPartTask_AcceptsRefreshedURLsInAnyOrder(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	f.server.editRefreshed = func(parts []map[string]any) []map[string]any {
		return []map[string]any{parts[2], parts[0], parts[1]}
	}

	err := f.uploadPart(1)

	require.NoError(t, err)
	assert.Equal(t, []string{"first/part-1", "refresh-1/part-1"}, f.storage.urls())
}

func TestMultipartPartTask_FailsWhenARefreshedURLIsMissing(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	f.server.editRefreshed = func(parts []map[string]any) []map[string]any {
		return parts[:2]
	}

	err := f.uploadPart(1)

	assert.ErrorContains(t, err, "no URL for part 3")
	assert.Equal(t, []string{"first/part-1"}, f.storage.urls())
}

func TestMultipartPartTask_NoResponseThenExpiredGetsNewURLs(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Second)
	responses := []error{noResponseError(), httpError(403, s3RequestExpiredBody), nil}
	f.storage.respond = func(string) error {
		err := responses[0]
		responses = responses[1:]
		return err
	}

	err := f.uploadPart(1)

	require.NoError(t, err)
	assert.Len(t, f.storage.urls(), 3)
}

func TestMultipartPartTask_CancelledUploadGetsNoNewURL(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	f.storage.respond = func(string) error {
		cancel()
		return noResponseError()
	}
	task := &multipartPartTask{
		upload:    &filetransfer.DefaultUploadTask{Name: "big.bin", Context: ctx},
		refresher: f.refresher,
		index:     0,
	}

	err := task.Execute(f.transfers)

	assert.Error(t, err)
	assert.Equal(t, []string{"first/part-1"}, f.storage.urls())
	assert.Empty(t, f.server.refreshRequests())
}

// With the real file transfer and an HTTP server in place of storage, a
// retried part reports its progress like a first try does.
func TestMultipartPartTask_RealTransferRetriesWithoutProgressError(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/first/") {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(s3RequestExpiredBody))
				return
			}
			w.Header().Set("ETag", "etag")
		}))
	t.Cleanup(storage.Close)

	f := newRefreshFixture(t, 2, time.Hour)
	f.server.urlPrefix = storage.URL + "/"
	f.refresher.urls[0].url = storage.URL + "/first/part-1"
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	f.transfers = &filetransfer.FileTransfers{
		Default: filetransfer.NewDefaultFileTransfer(
			api.NewClient(api.ClientOptions{}), logger, filetransfer.NewFileTransferStats()),
	}

	path := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))
	operation := wboperation.NewOperations().New("uploading artifact")
	ctx := operation.Context(context.Background())
	part := operation.Subtask("big.bin (1/2)")
	task := &multipartPartTask{
		upload: &filetransfer.DefaultUploadTask{
			Name:    "big.bin",
			Path:    path,
			Size:    7,
			Context: part.Context(ctx),
		},
		refresher: f.refresher,
		index:     0,
		retryContext: func() (context.Context, func()) {
			retry := operation.Subtask("big.bin (1/2)")
			return retry.Context(ctx), retry.Finish
		},
	}

	err := task.Execute(f.transfers)

	require.NoError(t, err)
	assert.Equal(t, "etag", task.upload.Response.Header.Get("ETag"))
	assert.NotContains(t, logs.String(), "already has a progress instance")
}

func TestMultipartPartTask_GivesUpAfterThreeNewURLs(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	expired := httpError(403, s3RequestExpiredBody)
	f.storage.respond = func(string) error { return expired }

	err := f.uploadPart(1)

	assert.Equal(t, expired, err)
	assert.Equal(t,
		[]string{"first/part-1", "refresh-1/part-1", "refresh-2/part-1", "refresh-3/part-1"},
		f.storage.urls())
	assert.Len(t, f.server.refreshRequests(), 3)
}

func TestMultipartPartTask_UnknownRejectionOfAnOldURLGetsOneNewURL(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	denied := httpError(403, accessDeniedBody)
	f.storage.respond = func(string) error { return denied }

	err := f.uploadPart(1)

	// The new URL is rejected right away, so it did not expire.
	assert.Equal(t, denied, err)
	assert.Equal(t, []string{"first/part-1", "refresh-1/part-1"}, f.storage.urls())
}

func TestMultipartPartTask_UnknownRejectionOfANewURLFails(t *testing.T) {
	f := newRefreshFixture(t, 3, 10*time.Second)
	denied := httpError(403, accessDeniedBody)
	f.storage.respond = func(string) error { return denied }

	err := f.uploadPart(1)

	assert.Equal(t, denied, err)
	assert.Equal(t, []string{"first/part-1"}, f.storage.urls())
	assert.Empty(t, f.server.refreshRequests())
}

func TestMultipartPartTask_UnknownRejectionCountsTheTimeTheUploadTook(t *testing.T) {
	f := newRefreshFixture(t, 3, 10*time.Second)
	f.storage.respond = func(url string) error {
		if strings.HasPrefix(url, "first/") {
			// The HTTP client retried for a minute before the rejection.
			f.clock.Advance(time.Minute)
			return httpError(403, accessDeniedBody)
		}
		return nil
	}

	err := f.uploadPart(1)

	require.NoError(t, err)
	assert.Equal(t, []string{"first/part-1", "refresh-1/part-1"}, f.storage.urls())
}

func TestMultipartPartTask_ExpiredNewURLGetsAnotherURL(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Second)
	rejected := 0
	f.storage.respond = func(string) error {
		if rejected < 2 {
			rejected++
			return httpError(400, gcsExpiredTokenBody)
		}
		return nil
	}

	err := f.uploadPart(1)

	require.NoError(t, err)
	assert.Equal(t,
		[]string{"first/part-1", "refresh-1/part-1", "refresh-2/part-1"},
		f.storage.urls())
}

func TestMultipartPartTask_NoResponseGetsOneNewURL(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Second)
	noResponse := noResponseError()
	f.storage.respond = func(string) error { return noResponse }

	err := f.uploadPart(1)

	assert.Equal(t, noResponse, err)
	assert.Equal(t, []string{"first/part-1", "refresh-1/part-1"}, f.storage.urls())
}

func TestMultipartPartTask_FinalRejectionFails(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	badDigest := httpError(400, badDigestBody)
	f.storage.respond = func(string) error { return badDigest }

	err := f.uploadPart(1)

	assert.Equal(t, badDigest, err)
	assert.Equal(t, []string{"first/part-1"}, f.storage.urls())
	assert.Empty(t, f.server.refreshRequests())
}

func TestMultipartPartTask_FailsWhenTheRefreshCallFails(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	f.server.refreshErr = errors.New("400 Bad Request: artifact is COMMITTED, not PENDING")

	err := f.uploadPart(1)

	assert.ErrorContains(t, err, "refreshing multipart upload URLs of big.bin")
	assert.ErrorContains(t, err, "artifact is COMMITTED")
	// The error also says why the part needed a new URL.
	assert.ErrorContains(t, err, "Request has expired")
	assert.Equal(t, []string{"first/part-1"}, f.storage.urls())
	assert.Len(t, f.server.refreshRequests(), 1)
}

func TestMultipartPartTask_NoNewURLsAfterAPartFailedForGood(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	f.storage.respond = func(url string) error {
		if url == "first/part-1" {
			return httpError(403, s3RequestExpiredBody)
		}
		return httpError(400, badDigestBody)
	}
	// Part 1 switches the upload to new URLs and then fails for good.
	require.Error(t, f.uploadPart(1))
	f.clock.Advance(time.Minute)

	err := f.uploadPart(2)

	assert.ErrorContains(t, err, "another part failed")
	assert.Len(t, f.server.refreshRequests(), 1)
}

func TestMultipartPartTask_PartsWaitingForAFailedRefreshDoNotRepeatIt(t *testing.T) {
	f := newRefreshFixture(t, 3, time.Hour)
	f.rejectFirstURLs(httpError(403, s3RequestExpiredBody))
	f.server.refreshErr = errors.New("400 Bad Request: artifact is COMMITTED, not PENDING")
	refreshStarted := make(chan struct{})
	finishRefresh := make(chan struct{})
	var once sync.Once
	f.server.onRefresh = func() {
		once.Do(func() { close(refreshStarted) })
		<-finishRefresh
	}

	var wg sync.WaitGroup
	errs := make([]error, 3)
	wg.Go(func() { errs[0] = f.uploadPart(1) })
	// Parts 2 and 3 wait for the refresh call of part 1.
	<-refreshStarted
	wg.Go(func() { errs[1] = f.uploadPart(2) })
	wg.Go(func() { errs[2] = f.uploadPart(3) })
	// Give them time to be rejected and to wait for the call.
	time.Sleep(50 * time.Millisecond)
	close(finishRefresh)
	wg.Wait()

	for _, err := range errs {
		assert.ErrorContains(t, err, "artifact is COMMITTED")
	}
	assert.Len(t, f.server.refreshRequests(), 1)
}

// With the real file transfer and its retry policy, storage that answers
// 429 until the HTTP client gives up does not start a refresh.
func TestMultipartPartTask_RealTransferDoesNotRefreshAfter429(t *testing.T) {
	requests := 0
	storage := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`<Error><Code>SlowDown</Code></Error>`))
		}))
	t.Cleanup(storage.Close)

	f := newRefreshFixture(t, 2, time.Hour)
	f.refresher.urls[0].url = storage.URL + "/first/part-1"
	f.transfers = &filetransfer.FileTransfers{
		Default: filetransfer.NewDefaultFileTransfer(
			api.NewClient(api.ClientOptions{
				RetryMax:     2,
				RetryWaitMin: time.Millisecond,
				RetryWaitMax: 2 * time.Millisecond,
				RetryPolicy:  filetransfer.FileTransferRetryPolicy,
			}),
			observabilitytest.NewTestLogger(t),
			filetransfer.NewFileTransferStats(),
		),
	}
	path := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))
	task := &multipartPartTask{
		upload:    &filetransfer.DefaultUploadTask{Name: "big.bin", Path: path, Size: 7},
		refresher: f.refresher,
		index:     0,
	}

	err := task.Execute(f.transfers)

	assert.ErrorContains(t, err, "HTTP 429")
	assert.Equal(t, 3, requests)
	assert.Empty(t, f.server.refreshRequests())
}

// uploadMultipartWith runs ArtifactSaver.uploadMultipart for a three part
// upload against fake storage and a fake server.
func uploadMultipartWith(
	t *testing.T,
	serverRefreshesURLs bool,
	storage *fakeStorage,
	server *fakeServer,
	editFileInfo ...func(*serverFileResponse),
) uploadResult {
	t.Helper()
	return uploadMultipartWithContext(
		t, context.Background(), serverRefreshesURLs, storage, server, editFileInfo...)
}

// uploadMultipartWithContext is uploadMultipartWith for an artifact save
// with the given context.
func uploadMultipartWithContext(
	t *testing.T,
	ctx context.Context,
	serverRefreshesURLs bool,
	storage *fakeStorage,
	server *fakeServer,
	editFileInfo ...func(*serverFileResponse),
) uploadResult {
	t.Helper()

	path := filepath.Join(t.TempDir(), "big.bin")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))

	logger := observabilitytest.NewTestLogger(t)
	transferManager := filetransfer.NewFileTransferManager(
		filetransfer.FileTransferManagerOptions{
			Logger:        logger,
			FileTransfers: &filetransfer.FileTransfers{Default: storage},
		})
	t.Cleanup(transferManager.Close)

	saver := &ArtifactSaver{
		ctx:                                ctx,
		logger:                             logger,
		graphqlClient:                      server,
		fileTransferManager:                transferManager,
		serverRefreshesMultipartUploadURLs: serverRefreshesURLs,
	}

	storagePath := "wandb_artifacts/1/2/abc"
	singleUploadURL := "first/whole-file"
	fileInfo := serverFileResponse{
		name:            "big.bin",
		birthArtifactID: "birth-artifact-id",
		artifactID:      "artifact-id",
		uploadUrl:       &singleUploadURL,
		uploadID:        "upload-id",
		storagePath:     &storagePath,
		receivedAt:      time.Now().Add(-time.Hour),
	}
	fileInfo.multipartUploadInfo = firstPartURLs(3)
	var parts []gql.UploadPartsInput
	for partNumber := int64(1); partNumber <= 3; partNumber++ {
		parts = append(parts, gql.UploadPartsInput{
			PartNumber: partNumber,
			HexMD5:     "0123456789abcdef0123456789abcdef",
		})
	}

	for _, edit := range editFileInfo {
		edit(&fileInfo)
	}
	return saver.uploadMultipart(path, fileInfo, parts)
}

func TestUploadMultipart_RefreshesExpiredURLsAndCompletes(t *testing.T) {
	storage := &fakeStorage{respond: func(url string) error {
		if url == "first/part-2" || url == "first/part-3" {
			return httpError(403, s3RequestExpiredBody)
		}
		return nil
	}}
	server := &fakeServer{}

	result := uploadMultipartWith(t, true, storage, server)

	require.NoError(t, result.err)
	require.Len(t, server.completedParts, 3)
	assert.Contains(t, server.completedParts[1].HexMD5, "etag-of-refresh-")
	assert.Contains(t, server.completedParts[2].HexMD5, "etag-of-refresh-")
	// Part 1 is uploaded once and keeps the ETag of that upload. If it
	// starts after a rejection, that upload is with a new URL.
	var urlsOfPart1 []string
	for _, url := range storage.urls() {
		if strings.HasSuffix(url, "/part-1") {
			urlsOfPart1 = append(urlsOfPart1, url)
		}
	}
	require.Len(t, urlsOfPart1, 1)
	assert.Equal(t, "etag-of-"+urlsOfPart1[0], server.completedParts[0].HexMD5)
}

func TestUploadMultipart_FailsAsBeforeWhenServerCannotRefresh(t *testing.T) {
	expired := httpError(403, s3RequestExpiredBody)
	storage := &fakeStorage{respond: func(url string) error {
		if url == "first/part-2" {
			return expired
		}
		return nil
	}}
	server := &fakeServer{}

	result := uploadMultipartWith(t, false, storage, server)

	assert.Equal(t, expired, result.err)
	assert.Empty(t, server.refreshRequests())
	assert.Nil(t, server.completedParts)
}

func TestUploadMultipart_UploadsWithoutRefreshWhenURLsDoNotMatchParts(t *testing.T) {
	storage := &fakeStorage{}
	server := &fakeServer{}

	result := uploadMultipartWith(t, true, storage, server, func(fileInfo *serverFileResponse) {
		fileInfo.multipartUploadInfo[0].PartNumber = 7
	})

	require.NoError(t, result.err)
	assert.Len(t, server.completedParts, 3)
	assert.Empty(t, server.refreshRequests())
}

func TestUploadMultipart_UploadsWithoutRefreshWhenArtifactIDIsMissing(t *testing.T) {
	storage := &fakeStorage{}
	server := &fakeServer{}

	result := uploadMultipartWith(t, true, storage, server, func(fileInfo *serverFileResponse) {
		fileInfo.artifactID = ""
	})

	require.NoError(t, result.err)
	assert.Len(t, server.completedParts, 3)
	assert.Empty(t, server.refreshRequests())
}

// A part that is retried is shown once in the progress display: the retry
// takes the place of the first try.
func TestUploadMultipart_RetriedPartHasOneProgressItem(t *testing.T) {
	operations := wboperation.NewOperations()
	operation := operations.New("uploading artifact")
	defer operation.Finish()

	var mu sync.Mutex
	var shownDuringRetry []string
	storage := &fakeStorage{respond: func(url string) error {
		if url == "first/part-2" {
			return httpError(403, s3RequestExpiredBody)
		}
		// Part 2 uploads with a new URL once: its retry.
		if strings.HasPrefix(url, "refresh-") && strings.HasSuffix(url, "/part-2") {
			mu.Lock()
			defer mu.Unlock()
			for _, subtask := range operations.ToProto().Operations[0].Subtasks {
				shownDuringRetry = append(shownDuringRetry, subtask.Desc)
			}
		}
		return nil
	}}
	server := &fakeServer{}

	result := uploadMultipartWithContext(
		t, operation.Context(context.Background()), true, storage, server)

	require.NoError(t, result.err)
	mu.Lock()
	defer mu.Unlock()
	partsShown := 0
	for _, desc := range shownDuringRetry {
		if desc == "big.bin (2/3)" {
			partsShown++
		}
	}
	assert.Equal(t, 1, partsShown, "shown during the retry: %v", shownDuringRetry)
}
