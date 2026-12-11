package artifacts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/hashicorp/go-retryablehttp"

	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
)

const (
	BATCH_SIZE  int = 5000
	MAX_BACKLOG int = 5000
)

// ArtifactDownloader downloads artifact manifest and files.
type ArtifactDownloader struct {
	// Resources
	Ctx             context.Context
	GraphqlClient   graphql.Client
	DownloadManager filetransfer.FileTransferManager // Download files
	FileCache       Cache
	// Input
	ArtifactID             string
	DownloadRoot           string
	AllowMissingReferences bool   // Currently unused
	SkipCache              bool   // Currently unused
	PathPrefix             string // Currently unused

	// HTTP client for downloading manifest json.
	httpClient   *retryablehttp.Client
	logger       *observability.CoreLogger
	extraHeaders http.Header
}

func NewArtifactDownloader(
	ctx context.Context,
	graphQLClient graphql.Client,
	downloadManager filetransfer.FileTransferManager,
	logger *observability.CoreLogger,
	extraHeaders http.Header,
	artifactID string,
	downloadRoot string,
	allowMissingReferences bool,
	skipCache bool,
	pathPrefix string,
) *ArtifactDownloader {
	var fileCache Cache
	if !skipCache {
		fileCache = NewFileCache(UserCacheDir())
	} else {
		fileCache = NewHashOnlyCache()

	}

	// Apply config from filetransfer for retry policy
	// TODO: Use filetransfer directly when it supports synchronous download.
	client := retryablehttp.NewClient()
	client.Logger = logger
	client.CheckRetry = filetransfer.FileTransferRetryPolicy
	client.RetryMax = filetransfer.DefaultRetryMax
	client.RetryWaitMin = filetransfer.DefaultRetryWaitMin
	client.RetryWaitMax = filetransfer.DefaultRetryWaitMax
	client.HTTPClient.Timeout = filetransfer.DefaultNonRetryTimeout
	client.Backoff = clients.ExponentialBackoffWithJitter

	return &ArtifactDownloader{
		Ctx:                    ctx,
		GraphqlClient:          graphQLClient,
		DownloadManager:        downloadManager,
		ArtifactID:             artifactID,
		DownloadRoot:           downloadRoot,
		AllowMissingReferences: allowMissingReferences,
		SkipCache:              skipCache,
		PathPrefix:             pathPrefix,
		FileCache:              fileCache,
		httpClient:             client,
		logger:                 logger,
		extraHeaders:           extraHeaders,
	}
}

func (ad *ArtifactDownloader) getArtifactManifest(artifactID string) (Manifest, error) {
	// Get manifest json download (presigned) url
	response, err := gql.ArtifactManifest(
		ad.Ctx,
		ad.GraphqlClient,
		artifactID,
	)
	if err != nil {
		return Manifest{}, err
	} else if response == nil {
		return Manifest{}, fmt.Errorf("could not get manifest download url for artifact")
	}
	artifact := response.Artifact
	if artifact == nil {
		return Manifest{}, fmt.Errorf("could not access artifact")
	}
	artifactManifest := artifact.CurrentManifest
	if artifactManifest == nil {
		return Manifest{}, fmt.Errorf("could not access manifest for artifact")
	}
	directURL := artifactManifest.GetFile().DirectUrl

	// Download and decode
	return ad.downloadManifestFromURL(directURL)
}

func (ad *ArtifactDownloader) downloadManifestFromURL(
	url string,
) (Manifest, error) {
	req, err := retryablehttp.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return Manifest{}, fmt.Errorf("create request failed: %v", err)
	}
	maps.Copy(req.Header, ad.extraHeaders)

	resp, err := ad.httpClient.Do(req)
	if err != nil {
		return Manifest{}, fmt.Errorf("http request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return Manifest{}, fmt.Errorf(
			"download failed: status: %s, body: %s",
			resp.Status,
			string(body),
		)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Manifest{}, fmt.Errorf("read response body failed: %v", err)
	}

	var manifest Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest JSON failed: %v", err)
	}

	return manifest, nil
}

// getBatchEntriesWithFileUrls fetches file urls for the entries in
// entriesToFetch and returns a list of the formatted manifest entries to
// download in the current batch.
func (ad *ArtifactDownloader) getBatchEntriesWithFileUrls(
	artifactID string,
	entriesToFetch []gql.ArtifactManifestEntryInput,
	manifest Manifest,
	manifestEntries map[string]ManifestEntry,
	nameToScheduledTime map[string]time.Time,
) ([]ManifestEntry, error) {
	var entries []ManifestEntry
	now := time.Now()
	response, err := gql.ArtifactFileURLsByManifestEntries(
		ad.Ctx,
		ad.GraphqlClient,
		artifactID,
		entriesToFetch,
		manifest.StoragePolicyConfig.StorageLayout,
		strconv.Itoa(int(manifest.Version)),
		nil,
	)
	if err != nil {
		return nil, err
	}
	for _, edge := range response.GetArtifact().GetFilesByManifestEntries().Edges {
		filePath := edge.GetNode().Name
		if !filepath.IsLocal(filePath) {
			return nil, fmt.Errorf("artifact file path %q is outside the download root", filePath)
		}
		entry, err := manifest.GetManifestEntryFromArtifactFilePath(filePath)
		if err != nil {
			return nil, err
		}
		node := edge.GetNode()
		if node == nil {
			return nil, fmt.Errorf("error reading entry from fetched file urls")
		}
		entry.DownloadURL = &node.DirectUrl
		entry.LocalPath = &filePath
		nameToScheduledTime[*entry.LocalPath] = now
		entries = append(entries, entry)
		delete(manifestEntries, filePath)
	}
	return entries, nil
}

// addEntriesToBatch fetches file urls for the entries in entriesToFetch and returns the formatted manifest entries to
// download in the current batch, the number of entries skipped, and a boolean indicating if there are more pages to fetch.
func (ad *ArtifactDownloader) addEntriesToBatch(
	artifactID string,
	manifest Manifest,
	manifestEntriesCopy map[string]ManifestEntry,
	nameToScheduledTime map[string]time.Time,
) (entries []ManifestEntry, numSkipped int, hasNextPage bool, err error) {
	curBatchSize, numSkipped := 0, 0
	var entriesToFetch []gql.ArtifactManifestEntryInput
	for filePath, entry := range manifestEntriesCopy {
		if _, ok := nameToScheduledTime[filePath]; ok {
			continue
		}
		if entry.Ref != nil {
			// Reference artifacts will temporarily be handled by the python user process
			numSkipped++
			delete(manifestEntriesCopy, filePath)
			continue
		} else {
			entryInput := gql.ArtifactManifestEntryInput{
				Name:            filePath,
				Digest:          entry.Digest,
				BirthArtifactID: entry.BirthArtifactID,
				Size:            &entry.Size,
			}
			entriesToFetch = append(entriesToFetch, entryInput)
		}
		curBatchSize += 1
		if curBatchSize >= BATCH_SIZE {
			break
		}
	}
	entries = []ManifestEntry{}
	if len(entriesToFetch) > 0 {
		var err error
		entries, err = ad.getBatchEntriesWithFileUrls(
			artifactID,
			entriesToFetch,
			manifest,
			manifestEntriesCopy,
			nameToScheduledTime,
		)
		if err != nil {
			return nil, 0, false, err
		}
	}
	hasNextPage = len(manifestEntriesCopy) > 0
	return entries, numSkipped, hasNextPage, nil
}

func (ad *ArtifactDownloader) downloadFiles(artifactID string, manifest Manifest) error {
	// retrieve from "WANDB_ARTIFACT_FETCH_FILE_URL_BATCH_SIZE"?
	batchSize := BATCH_SIZE

	type TaskResult struct {
		Path string
		Err  error
		Name string
	}

	// Fetch URLs and download files in batches
	manifestEntries := manifest.Contents
	numInProgress, numDone := 0, 0
	nameToScheduledTime := map[string]time.Time{}
	taskResultsChan := make(chan TaskResult, MAX_BACKLOG)
	manifestEntriesBatch := make([]ManifestEntry, 0, batchSize)
	manifestEntriesCopy := map[string]ManifestEntry{}
	maps.Copy(manifestEntriesCopy, manifestEntries)

	for numDone < len(manifestEntries) {
		hasNextPage := true
		for hasNextPage {
			// Prepare a batch
			manifestEntriesBatch = manifestEntriesBatch[:0]

			var entries []ManifestEntry
			var numSkipped int
			var err error
			entries, numSkipped, hasNextPage, err = ad.addEntriesToBatch(
				artifactID,
				manifest,
				manifestEntriesCopy,
				nameToScheduledTime,
			)
			if err != nil {
				return err
			}
			manifestEntriesBatch = append(manifestEntriesBatch, entries...)
			numDone += numSkipped

			// Schedule downloads
			if len(manifestEntriesBatch) > 0 {
				for _, entry := range manifestEntriesBatch {
					// Add function that returns download path?
					downloadLocalPath := filepath.Join(ad.DownloadRoot, *entry.LocalPath)
					// If we're skipping the cache, the HashOnlyCache still checks the destination
					// and returns true if the file is there and has the correct hash.
					if success := ad.FileCache.WithDigestAlgorithm(digestAlgorithmOf(entry)).
						RestoreTo(entry, downloadLocalPath); success {
						numDone++
						continue
					}
					if entry.Ref != nil {
						task := &filetransfer.ReferenceArtifactDownloadTask{
							FileKind:     filetransfer.RunFileKindArtifact,
							PathOrPrefix: downloadLocalPath,
							Reference:    *entry.Ref,
							Digest:       entry.Digest,
							Size:         entry.Size,
						}
						versionId, ok := entry.Extra["versionID"]
						if ok {
							err := task.SetVersionID(versionId)
							if err != nil {
								return fmt.Errorf("error setting version id: %v", err)
							}
						}

						task.OnComplete = func() {
							taskResultsChan <- TaskResult{downloadLocalPath, task.Err, *entry.LocalPath}
						}
						ad.DownloadManager.AddTask(task)
					} else {
						task := &filetransfer.DefaultDownloadTask{
							FileKind: filetransfer.RunFileKindArtifact,
							Path:     downloadLocalPath,
							Url:      *entry.DownloadURL,
							Size:     entry.Size,
						}

						task.OnComplete = func() {
							taskResultsChan <- TaskResult{downloadLocalPath, task.Err, *entry.LocalPath}
						}
						ad.DownloadManager.AddTask(task)
					}
					numInProgress++
				}
			}
			// Wait for downloader to catch up. If there's nothing more to schedule, wait for all in progress tasks.
			for numInProgress > MAX_BACKLOG || (len(manifestEntriesBatch) == 0 && numInProgress > 0) {
				numInProgress--
				result := <-taskResultsChan
				if result.Err != nil {
					// We want to retry when the signed URL expires. However, distinguishing that error from others is not
					// trivial. As a heuristic, we retry if the request failed more than an hour after we fetched the URL.
					if time.Since(nameToScheduledTime[result.Name]) < 1*time.Hour {
						return result.Err
					}
					delete(nameToScheduledTime, result.Name) // retry
					continue
				}
				numDone++
				entry := manifest.Contents[result.Name]
				if err := ad.checkDownload(entry, result.Path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// digestAlgorithmOf returns the algorithm of the entry's digest.
func digestAlgorithmOf(entry ManifestEntry) gql.ArtifactDigestAlgorithm {
	if entry.Extra[digestAlgorithmExtraKey] == "XXH128" {
		return gql.ArtifactDigestAlgorithmManifestXxh128
	}
	return gql.ArtifactDigestAlgorithmManifestMd5
}

// checkDownload adds a downloaded file to the cache and checks its digest.
//
// Failing to add the file to the cache is logged but is not an error.
func (ad *ArtifactDownloader) checkDownload(entry ManifestEntry, path string) error {
	algorithm := digestAlgorithmOf(entry)
	digest, err := ad.FileCache.WithDigestAlgorithm(algorithm).AddFile(path)
	if err != nil {
		ad.logger.Error("artifacts: failed to add file to cache", "path", path, "error", err)
		digest, err = NewHashOnlyCache().WithDigestAlgorithm(algorithm).AddFile(path)
	}
	if err != nil {
		return err
	}
	if digest != entry.Digest {
		return fmt.Errorf("file hash mismatch: expected %s, actual %s", entry.Digest, digest)
	}
	return nil
}

func (ad *ArtifactDownloader) Download() (rerr error) {
	artifactManifest, err := ad.getArtifactManifest(ad.ArtifactID)
	if err != nil {
		return err
	}

	if err := ad.downloadFiles(ad.ArtifactID, artifactManifest); err != nil {
		return err
	}
	return nil
}
