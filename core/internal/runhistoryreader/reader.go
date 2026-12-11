package runhistoryreader

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Khan/genqlient/graphql"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/runhistoryreader/parquet"
	"github.com/wandb/wandb/core/internal/runhistoryreader/parquet/ffi"
)

// HistoryReader downloads and reads an existing run's logged metrics.
type HistoryReader struct {
	// mu serializes calls to GetHistorySteps and Release.
	// The Rust FFI readers are not safe for concurrent use.
	mu sync.Mutex

	// graphqlClient is the client to use to query the W&B backend.
	graphqlClient graphql.Client

	// httpClient is the client to use to download the history files.
	httpClient api.RetryableClient

	// entity is the entity to read history from.
	entity string

	// project is the project to read history from.
	project string

	// runId is the ID of the run to read history from.
	runId string

	// keys is the metrics to read from the history files.
	// If keys is empty, all metrics will be read.
	keys []string

	// Stores the minimum step where live (not yet exported) data starts.
	// This is used to determine if we need to query the W&B backend for data.
	minLiveStep int64

	// liveDataReader reads history that has not been exported to Parquet.
	liveDataReader *LiveDataReader

	// parquetReaders is the readers for the history files.
	parquetReaders []*ffi.RustArrowReader
}

// New returns a new HistoryReader.
func New(
	ctx context.Context,
	entity string,
	project string,
	runId string,
	graphqlClient graphql.Client,
	httpClient api.RetryableClient,
	keys []string,
	useCache bool,
	rustArrowWrapper *ffi.RustArrowWrapper,
) (*HistoryReader, error) {
	if len(keys) > 0 && !slices.Contains(keys, "_step") {
		keys = append([]string{"_step"}, keys...)
	}

	historyReader := &HistoryReader{
		entity:        entity,
		graphqlClient: graphqlClient,
		httpClient:    httpClient,
		project:       project,
		runId:         runId,
		keys:          keys,

		minLiveStep: math.MaxInt64,
		liveDataReader: NewLiveDataReader(
			entity,
			project,
			runId,
			graphqlClient,
			keys,
		),
	}

	filePaths, err := historyReader.getParquetFilePaths(ctx, useCache)
	if err != nil {
		return nil, err
	}

	for _, filePath := range filePaths {
		rustReader, err := ffi.CreateRustArrowReader(
			rustArrowWrapper,
			filePath,
			historyReader.keys,
		)
		if err != nil {
			return nil, err
		}
		historyReader.parquetReaders = append(historyReader.parquetReaders, rustReader)
	}
	return historyReader, nil
}

func (h *HistoryReader) GetEntity() string {
	return h.entity
}

func (h *HistoryReader) GetProject() string {
	return h.project
}

func (h *HistoryReader) GetRunId() string {
	return h.runId
}

// GetHistorySteps gets all history rows for HistoryReader's keys
// that fall between minStep and maxStep.
// Returns a list of KVMapLists, where each item in the list is a history row.
//
// It is safe to call from multiple goroutines.
func (h *HistoryReader) GetHistorySteps(
	ctx context.Context,
	minStep int64,
	maxStep int64,
) ([]parquet.KeyValueList, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	results := []parquet.KeyValueList{}
	for _, reader := range h.parquetReaders {
		resultsForPartition, err := reader.ScanStepRange(ctx, minStep, maxStep)
		if err != nil {
			return nil, err
		}
		results = append(results, resultsForPartition...)
	}

	livehistory, err := h.getLiveData(ctx, minStep, maxStep)
	if err != nil {
		return nil, err
	}
	results = append(results, livehistory...)

	steps := make([]int64, len(results))
	for i, row := range results {
		steps[i] = row.StepValue()
	}

	indices := make([]int, len(results))
	for i := range indices {
		indices[i] = i
	}
	slices.SortFunc(indices, func(a, b int) int {
		return int(steps[a] - steps[b])
	})

	sorted := make([]parquet.KeyValueList, len(results))
	for i, idx := range indices {
		sorted[i] = results[idx]
	}

	return sorted, nil
}

// Release calls the Release method on each partition's ParquetDataIterator
// and frees any Rust resources.
//
// It is safe to call from multiple goroutines.
func (h *HistoryReader) Release() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, reader := range h.parquetReaders {
		reader.Release()
	}
}

// getParquetFilePaths get the file paths for the run's history files.
// for each of the run's history files.
//
// It should be called before calling GetHistorySteps.
//
// Returns a list of file paths to the downloaded parquet files.
func (h *HistoryReader) getParquetFilePaths(
	ctx context.Context,
	useCache bool,
) ([]string, error) {
	signedUrls, liveData, err := parquet.GetSignedUrlsWithLiveSteps(
		ctx,
		h.graphqlClient,
		h.entity,
		h.project,
		h.runId,
	)
	if err != nil {
		return nil, err
	}

	if len(liveData) > 0 {
		h.minLiveStep = slices.Min(liveData)
	}

	dir, err := getUserRunHistoryCacheDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf(
			"failed to create runhistory cache directory: %s",
			err,
		)
	}

	filePaths := make([]string, 0, len(signedUrls))
	for _, signedURL := range signedUrls {
		// The listed objects can change after an export or appear in a different
		// order. Cache each object by identity so rows match the live boundary.
		cacheKey := fmt.Sprintf("%s\x00%s\x00%s\x00%s",
			h.entity, h.project, h.runId, parquetCacheIdentity(signedURL))
		fileName := fmt.Sprintf("%x.runhistory.parquet", sha256.Sum256([]byte(cacheKey)))
		parquetFilePath := filepath.Join(dir, fileName)

		if _, err := os.Stat(parquetFilePath); useCache && err == nil {
			filePaths = append(filePaths, parquetFilePath)
		} else if len(h.keys) == 0 {
			// When the user doesn't specify any keys,
			// It is faster to download the entire parquet file
			// and process it locally.
			err = parquet.DownloadRunHistoryFile(
				ctx,
				h.httpClient,
				signedURL,
				parquetFilePath,
			)
			if err != nil {
				return nil, err
			}
			filePaths = append(filePaths, parquetFilePath)
		} else {
			filePaths = append(filePaths, signedURL)
		}
	}

	return filePaths, nil
}

// parquetCacheIdentity removes signing parameters that can change between
// requests for the same object. Keep object selectors such as generation,
// versionId and snapshot, as well as any query parameters we don't recognize.
func parquetCacheIdentity(signedURL string) string {
	objectURL, err := url.Parse(signedURL)
	if err != nil {
		return signedURL
	}
	query, err := url.ParseQuery(objectURL.RawQuery)
	if err != nil {
		return signedURL
	}

	var signingParams []string
	switch {
	case query.Has("X-Goog-Signature"):
		signingParams = []string{"X-Goog-Algorithm", "X-Goog-Credential", "X-Goog-Date",
			"X-Goog-Expires", "X-Goog-SignedHeaders", "X-Goog-Signature"}
	case query.Has("X-Amz-Signature"):
		signingParams = []string{"X-Amz-Algorithm", "X-Amz-Credential", "X-Amz-Date",
			"X-Amz-Expires", "X-Amz-SignedHeaders", "X-Amz-Security-Token", "X-Amz-Signature"}
	case query.Has("Signature") && query.Has("GoogleAccessId"):
		signingParams = []string{"GoogleAccessId", "Expires", "Signature"}
	case query.Has("Signature") && query.Has("AWSAccessKeyId"):
		signingParams = []string{"AWSAccessKeyId", "Expires", "Signature", "x-amz-security-token"}
	case query.Has("sig") && query.Has("sv"):
		signingParams = []string{"sv", "ss", "srt", "sp", "st", "se", "spr", "sip", "si", "sr",
			"skoid", "sktid", "skt", "ske", "sks", "skv", "saoid", "suoid", "scid", "ses", "sig"}
	default:
		return signedURL
	}

	for _, name := range signingParams {
		query.Del(name)
	}
	objectURL.RawQuery = query.Encode()
	objectURL.ForceQuery = false
	return objectURL.String()
}

// getUserRunHistoryCacheDir returns the user's run history cache directory.
//
// returns the value of WANDB_CACHE_DIR environment variable if it is set.
// Otherwise it falls back to the OS provided cache directory.
func getUserRunHistoryCacheDir() (string, error) {
	dir := os.Getenv("WANDB_CACHE_DIR")
	if dir == "" {
		dir, _ = os.UserCacheDir()
		dir = filepath.Join(dir, "wandb", "runhistory")
	}
	if dir == "" {
		return "", fmt.Errorf("failed to get runhistory cache directory")
	}

	return dir, nil
}
