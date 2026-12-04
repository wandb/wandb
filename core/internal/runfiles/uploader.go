package runfiles

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/runhandle"
	"github.com/wandb/wandb/core/internal/runwork"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/internal/watcher"
	"github.com/wandb/wandb/core/internal/wboperation"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// uploader is the implementation of the Uploader interface.
type uploader struct {
	extraWork  runwork.ExtraWork
	fs         filestream.FileStream
	ftm        filetransfer.FileTransferManager
	graphQL    graphql.Client
	logger     *observability.CoreLogger
	operations *wboperation.WandbOperations
	runHandle  *runhandle.RunHandle
	settings   *settings.Settings

	uploadBatcher *uploadBatcher
	cleanup       fileCleanup

	// Files in the run's files directory that we know.
	knownFiles map[paths.RelativePath]*savedFile

	// Files explicitly requested to be uploaded at the end of the run.
	uploadAtEnd map[paths.RelativePath]struct{}

	// Files that must never be deleted after upload.
	//
	// Set by Core or by a client 'live' or 'end' publication. A later 'now'
	// record for the same path does not make the file deletable again.
	keptFiles map[paths.RelativePath]struct{}

	// Whether 'Finish' was called.
	isFinished bool

	// Wait group for scheduling file uploads.
	uploadWG *sync.WaitGroup

	// Mutex that's locked whenever any state is being read or modified.
	stateMu *sync.Mutex

	// A watcher for 'live' mode files.
	watcher watcher.Watcher
}

func newUploader(
	f *UploaderFactory,
	batchDelay time.Duration,
	extraWork runwork.ExtraWork,
	fileStream filestream.FileStream,
) *uploader {
	switch {
	case extraWork == nil:
		panic("runfiles: ExtraWork is nil")
	case f.Logger == nil:
		panic("runfiles: Logger is nil")
	case f.Settings == nil:
		panic("runfiles: Settings is nil")
	case fileStream == nil:
		panic("runfiles: FileStream is nil")
	case f.FileTransfer == nil:
		panic("runfiles: FileTransfer is nil")
	case f.GraphQL == nil:
		panic("runfiles: GraphQL is nil")
	case f.FileWatcher == nil:
		panic("runfiles: FileWatcher is nil")
	}

	uploader := &uploader{
		extraWork:  extraWork,
		fs:         fileStream,
		ftm:        f.FileTransfer,
		graphQL:    f.GraphQL,
		logger:     f.Logger,
		operations: f.Operations,
		runHandle:  f.RunHandle,
		settings:   f.Settings,

		knownFiles:  make(map[paths.RelativePath]*savedFile),
		uploadAtEnd: make(map[paths.RelativePath]struct{}),
		keptFiles:   make(map[paths.RelativePath]struct{}),

		uploadWG: &sync.WaitGroup{},
		stateMu:  &sync.Mutex{},

		watcher: f.FileWatcher,
	}

	uploader.uploadBatcher = newUploadBatcher(
		batchDelay,
		uploader.upload,
	)

	return uploader
}

func (u *uploader) Process(record *spb.FilesRecord) {
	if err := u.lockForOperation("Process"); err != nil {
		u.logger.CaptureError(
			"runfiles",
			err,
			"record",
			record,
		)
		return
	}
	defer u.stateMu.Unlock()

	nowFiles := make([]paths.RelativePath, 0)

	for _, file := range record.GetFiles() {
		maybeRunPath, err := paths.Relative(file.GetPath())
		if err != nil {
			u.logger.CaptureError(
				"runfiles",
				fmt.Errorf("runfiles: file path is not relative: %v", err),
			)
			continue
		}
		runPath := *maybeRunPath

		category := filetransfer.RunFileKindFromProto(file.GetType())
		// Files under media/ count as media files in upload statistics, but
		// the client does not mark their type. This is only a statistic:
		// it plays no part in deciding whether a file is deleted.
		if category == filetransfer.RunFileKindOther &&
			strings.HasPrefix(file.GetPath(), "media") {
			category = filetransfer.RunFileKindMedia
		}
		savedFile := u.knownFile(runPath)
		savedFile.SetCategory(category)

		// The SDK never sets a file type, so run.log and run.save produce
		// files of type OTHER. Anything else was written by wandb itself
		// (requirements.txt, code, diff patches, TensorBoard media, ...)
		// and the user did not ask for it to be removed.
		if file.GetType() != spb.FilesItem_OTHER {
			u.keepFile(runPath, savedFile)
		}

		switch file.GetPolicy() {
		case spb.FilesItem_NOW:
			nowFiles = append(nowFiles, runPath)

			if u.shouldDeleteAfterUpload(runPath) {
				savedFile.SetDeleteAfterUpload(true)
			}

		case spb.FilesItem_LIVE:
			// Upload live files both immediately and at the end.
			nowFiles = append(nowFiles, runPath)
			u.uploadAtEnd[runPath] = struct{}{}
			u.keepFile(runPath, savedFile)

			if err := u.watcher.Watch(u.toRealPath(string(runPath)), func() {
				u.uploadBatcher.Add([]paths.RelativePath{runPath})
			}); err != nil {
				u.logger.CaptureError(
					"runfiles",
					fmt.Errorf(
						"runfiles: error watching file: %v",
						err,
					),
					"path", file.GetPath(),
				)
			}

		case spb.FilesItem_END:
			u.uploadAtEnd[runPath] = struct{}{}
			u.keepFile(runPath, savedFile)
		}
	}

	u.uploadBatcher.Add(nowFiles)
}

func (u *uploader) KeepLocal(path paths.RelativePath) {
	if !u.settings.IsDeleteMediaAfterUpload() {
		return
	}
	if err := u.lockForOperation("KeepLocal"); err != nil {
		u.logger.CaptureError("runfiles", err, "path", string(path))
		return
	}
	defer u.stateMu.Unlock()

	u.keepFile(path, u.knownFile(path))
}

// keepFile marks a file as one that is never deleted after upload.
//
// Must be called with stateMu locked.
func (u *uploader) keepFile(runPath paths.RelativePath, file *savedFile) {
	u.keptFiles[runPath] = struct{}{}
	file.SetDeleteAfterUpload(false)
}

// shouldDeleteAfterUpload returns whether a file published with the 'now'
// policy by the SDK should be deleted once the backend acknowledges it.
//
// Must be called with stateMu locked.
func (u *uploader) shouldDeleteAfterUpload(runPath paths.RelativePath) bool {
	if !u.settings.IsDeleteMediaAfterUpload() {
		return false
	}

	_, kept := u.keptFiles[runPath]
	return !kept
}

// toRealPath takes a path relative to the run's files directory and returns
// either an absolute path to that file or a path that's relative to the
// current working directory.
func (u *uploader) toRealPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}

	return filepath.Join(u.settings.GetFilesDir(), path)
}

func (u *uploader) UploadNow(
	path paths.RelativePath,
	category filetransfer.RunFileKind,
) {
	if err := u.lockForOperation("UploadNow"); err != nil {
		u.logger.CaptureError("runfiles", err, "path", string(path))
		return
	}
	defer u.stateMu.Unlock()

	savedFile := u.knownFile(path)
	savedFile.SetCategory(category)
	u.keepFile(path, savedFile)
	u.uploadBatcher.Add([]paths.RelativePath{path})
}

func (u *uploader) UploadAtEnd(
	path paths.RelativePath,
	category filetransfer.RunFileKind,
) {
	if err := u.lockForOperation("UploadAtEnd"); err != nil {
		u.logger.CaptureError("runfiles", err, "path", string(path))
		return
	}
	defer u.stateMu.Unlock()

	savedFile := u.knownFile(path)
	savedFile.SetCategory(category)
	u.keepFile(path, savedFile)
	u.uploadAtEnd[path] = struct{}{}
}

func (u *uploader) UploadRemaining() {
	if err := u.lockForOperation("UploadRemaining"); err != nil {
		u.logger.CaptureError("runfiles", err)
		return
	}
	defer u.stateMu.Unlock()

	runPaths := make([]paths.RelativePath, 0, len(u.uploadAtEnd))
	for k := range u.uploadAtEnd {
		runPaths = append(runPaths, k)
	}

	u.uploadBatcher.Add(runPaths)
}

func (u *uploader) Finish() {
	// Mark as isFinished to prevent new operations.
	u.stateMu.Lock()
	if u.isFinished {
		u.stateMu.Unlock()
		return
	}
	u.isFinished = true
	u.stateMu.Unlock()

	// Flush any remaining upload batches.
	u.uploadBatcher.Close()
	u.uploadBatcher.Wait()

	// Wait for all upload tasks to get scheduled.
	u.uploadWG.Wait()

	// Wait for all file uploads to complete.
	u.stateMu.Lock()
	knownFiles := maps.Clone(u.knownFiles)
	u.stateMu.Unlock()
	for _, file := range knownFiles {
		file.Finish()
	}
}

func (u *uploader) WaitForCleanup() {
	u.cleanup.worker.Wait()
}

func (u *uploader) FlushSchedulingForTest() {
	u.uploadBatcher.Wait()
	u.uploadWG.Wait()
}

// knownFile returns a savedFile or creates it if necessary.
func (u *uploader) knownFile(runPath paths.RelativePath) *savedFile {
	if u.knownFiles[runPath] == nil {
		u.knownFiles[runPath] = newSavedFile(
			u.extraWork.BeforeEndCtx(),
			u.fs,
			u.ftm,
			u.logger,
			u.operations,
			u.settings.GetFilesDir(),
			runPath,
			&u.cleanup,
		)
	}

	return u.knownFiles[runPath]
}

// fileCleanup serializes hashing without making filestream wait for disk I/O.
type fileCleanup struct {
	mu      sync.Mutex
	worker  sync.WaitGroup
	pending []func()
	running bool
}

func (q *fileCleanup) enqueue(clean func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, clean)
	if !q.running {
		q.running = true
		q.worker.Go(q.run)
	}
}

func (q *fileCleanup) run() {
	q.mu.Lock()
	for len(q.pending) > 0 {
		batch := q.pending
		q.pending = nil
		q.mu.Unlock()
		for _, clean := range batch {
			clean()
		}
		q.mu.Lock()
	}
	q.running = false
	q.mu.Unlock()
}

// Acquires the stateMu mutex if Finish() has not been called.
//
// On success, the mutex is locked and the caller is responsible for
// calling Unlock(). On failure, the mutex is not locked, an error is
// returned, and the caller must return immediately.
func (u *uploader) lockForOperation(method string) error {
	u.stateMu.Lock()

	if u.isFinished {
		u.stateMu.Unlock()

		return fmt.Errorf("runfiles: called %v() after Finish()", method)
	}

	return nil
}

// Uploads the given files unless we are offline.
//
// This increments `uploadWG` and returns immediately. The wait group is
// signalled as file uploads finish.
func (u *uploader) upload(runPaths []paths.RelativePath) {
	if u.settings.IsOffline() {
		return
	}

	u.logger.Debug("runfiles: uploading files", "files", runPaths)

	runUpserter, err := u.runHandle.Upserter()
	if err != nil {
		u.logger.CaptureError("runfiles", fmt.Errorf("runfiles: %v", err))
		return
	}
	runFullID := runUpserter.RunPath()

	runPaths = u.filterNonExistingAndWarn(runPaths)
	runPaths = u.filterIgnored(runPaths)
	u.uploadWG.Add(len(runPaths))

	runSlashPaths := make([]string, len(runPaths))
	for i, path := range runPaths {
		runSlashPaths[i] = filepath.ToSlash(string(path))
	}

	go func() {
		createRunFilesResponse, err := gql.CreateRunFiles(
			u.extraWork.BeforeEndCtx(),
			u.graphQL,
			runFullID.Entity,
			runFullID.Project,
			runFullID.RunID,
			runSlashPaths,
		)
		if err != nil {
			u.logger.CaptureError(
				"runfiles",
				fmt.Errorf("runfiles: CreateRunFiles returned error: %v", err),
			)
			u.uploadWG.Add(-len(runPaths))
			return
		}

		if len(createRunFilesResponse.CreateRunFiles.Files) != len(runPaths) {
			u.logger.CaptureError(
				"runfiles",
				errors.New(
					"runfiles: CreateRunFiles returned"+
						" unexpected number of files"),
				"actual", len(createRunFilesResponse.CreateRunFiles.Files),
				"expected", len(runPaths),
			)
			u.uploadWG.Add(-len(runPaths))
			return
		}

		for _, f := range createRunFilesResponse.CreateRunFiles.Files {
			if f.UploadUrl == nil {
				u.logger.CaptureWarn(
					"runfiles: CreateRunFiles has empty UploadUrl",
					"response", createRunFilesResponse)
				u.uploadWG.Done()
				continue
			}

			maybeRunPath, err := paths.Relative(filepath.FromSlash(f.Name))
			if err != nil || !maybeRunPath.IsLocal() {
				u.logger.CaptureError(
					"runfiles",
					fmt.Errorf(
						"runfiles: CreateRunFiles returned unexpected file name: %v",
						err,
					),
					"response", createRunFilesResponse,
				)
				u.uploadWG.Done()
				continue
			}
			runPath := *maybeRunPath

			u.scheduleUploadTask(
				runPath,
				*f.UploadUrl,
				createRunFilesResponse.CreateRunFiles.UploadHeaders,
			)
		}
	}()
}

// Warns for any non-existing files and returns a slice without them.
func (u *uploader) filterNonExistingAndWarn(
	runPaths []paths.RelativePath,
) []paths.RelativePath {
	existingPaths := make([]paths.RelativePath, 0)

	for _, runPath := range runPaths {
		realPath := u.toRealPath(string(runPath))

		if _, err := os.Stat(realPath); os.IsNotExist(err) {
			u.logger.Warn("runfiles: upload: file does not exist", "path", realPath)
		} else {
			existingPaths = append(existingPaths, runPath)
		}
	}

	return existingPaths
}

// Filters any paths that are ignored by the run settings.
func (u *uploader) filterIgnored(
	runPaths []paths.RelativePath,
) []paths.RelativePath {
	includedPaths := make([]paths.RelativePath, 0)

outerLoop:
	for _, runPath := range runPaths {
		for _, ignoreGlob := range u.settings.GetIgnoreGlobs() {
			if matched, _ := filepath.Match(ignoreGlob, string(runPath)); matched {
				continue outerLoop
			}
		}

		includedPaths = append(includedPaths, runPath)
	}

	return includedPaths
}

// Schedules a file upload task.
//
// Decrements `uploadWG` when the task is complete or fails.
func (u *uploader) scheduleUploadTask(
	runPath paths.RelativePath,
	uploadURL string,
	headers []string,
) {
	u.stateMu.Lock()
	defer u.stateMu.Unlock()

	parsedHeaders, err := filetransfer.ParseHeaders(headers)
	if err != nil {
		u.logger.Warn("runfiles: upload: error parsing headers", "error", err)
	}
	u.knownFile(runPath).Upload(uploadURL, parsedHeaders)
	u.uploadWG.Done()
}
