package runfiles

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/hashencode"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/paths"
	"github.com/wandb/wandb/core/internal/wboperation"
)

// savedFile is a file in the run's files directory.
type savedFile struct {
	sync.Mutex

	beforeRunEndCtx context.Context
	fs              filestream.FileStream
	ftm             filetransfer.FileTransferManager
	logger          *observability.CoreLogger
	operations      *wboperation.WandbOperations

	// The run's files directory, used to confine deletion.
	filesDir string

	// The path to the actual file.
	realPath string

	// The path to the file relative to the run's files directory.
	runPath paths.RelativePath

	// The kind of file this is.
	category filetransfer.RunFileKind

	// Wait group for uploads of the file.
	wg *sync.WaitGroup

	// Whether Finish() has been called.
	isFinished bool

	// Whether to delete the local file once it has uploaded successfully.
	//
	// See SetDeleteAfterUpload.
	deleteAfterUpload bool

	// Whether an upload of the file is currently in-flight.
	isUploading bool

	// Whether the file should be reuploaded after the current upload.
	reuploadScheduled bool

	// The URL to which the file should be reuploaded if `reuploadScheduled`.
	reuploadURL string

	// HTTP headers to set on the reupload request for the file if
	// `reuploadScheduled`.
	reuploadHeaders http.Header

	// Hash of the last successfully uploaded content (base64 MD5).
	lastUploadedB64MD5 string

	// The current successful upload and whether the backend acknowledged it.
	uploadVersion      uint64
	uploadAcknowledged bool
}

func newSavedFile(
	beforeRunEndCtx context.Context,
	fs filestream.FileStream,
	ftm filetransfer.FileTransferManager,
	logger *observability.CoreLogger,
	operations *wboperation.WandbOperations,
	filesDir string,
	runPath paths.RelativePath,
) *savedFile {
	return &savedFile{
		beforeRunEndCtx: beforeRunEndCtx,
		fs:              fs,
		ftm:             ftm,
		logger:          logger,
		operations:      operations,
		filesDir:        filesDir,
		realPath:        filepath.Join(filesDir, string(runPath)),
		runPath:         runPath,

		wg: &sync.WaitGroup{},
	}
}

func (f *savedFile) SetCategory(category filetransfer.RunFileKind) {
	f.Lock()
	defer f.Unlock()
	f.category = category
}

// SetDeleteAfterUpload sets whether the local file is deleted after it has
// been uploaded successfully and the backend has been told about it.
//
// The file is only deleted if its contents still match what was uploaded and
// acknowledged, and no further upload of it is pending. The uploader only
// enables this for files that are uploaded once and never watched or
// re-uploaded at the end of the run, so that nothing needs the local copy
// afterward.
func (f *savedFile) SetDeleteAfterUpload(deleteAfterUpload bool) {
	f.Lock()
	defer f.Unlock()
	f.deleteAfterUpload = deleteAfterUpload
}

// Upload schedules an upload of savedFile.
//
// If there is an ongoing upload operation for the file, the new upload
// is scheduled to happen after the previous one completes, and only if
// the file bytes differ from the last successful upload.
func (f *savedFile) Upload(
	url string,
	headers http.Header,
) {
	f.Lock()
	defer f.Unlock()

	if f.isFinished {
		return
	}

	if f.isUploading {
		f.reuploadScheduled = true
		f.reuploadURL = url
		f.reuploadHeaders = headers
		return
	}

	f.doUpload(url, headers)
}

// doUpload sends an upload Task to the FileTransferManager.
//
// It must be called while a lock is held. It temporarily releases the lock.
func (f *savedFile) doUpload(uploadURL string, uploadHeaders http.Header) {
	// Mark as uploading first so concurrent f.Upload calls defer and queue.
	f.isUploading = true

	// Check if the file bytes differ from the last successful upload.
	currentB64MD5, isUnchanged := f.checkContentB64MD5()
	if isUnchanged {
		// The server already has this content, so there is nothing to upload,
		// but the local copy is just as redundant as after an upload. This
		// happens when media with identical content is logged more than once.
		//
		// If the backend hasn't acknowledged the earlier upload yet, then
		// the acknowledgement deletes the file.
		if f.deleteAfterUpload && !f.reuploadScheduled && f.uploadAcknowledged {
			f.deleteLocalFile()
		}
		f.maybeReupload()
		return
	}

	op := f.operations.New(fmt.Sprintf("uploading %s", string(f.runPath)))

	task := &filetransfer.DefaultUploadTask{
		Context:  op.Context(f.beforeRunEndCtx),
		FileKind: f.category,
		Path:     f.realPath,
		Name:     string(f.runPath),
		Url:      uploadURL,
		Headers:  uploadHeaders,
	}

	f.wg.Add(1)
	task.OnComplete = func() {
		op.Finish()
		f.onFinishUpload(task, currentB64MD5)
	}

	// Temporarily unlock while we run arbitrary code.
	f.Unlock()
	defer f.Lock()
	f.ftm.AddTask(task)
}

// checkContentB64MD5 computes the MD5 hash of the file and compares it
// with the hash at the last successful upload.
//
// It must be called while holding the lock, which it temporarily releases.
func (f *savedFile) checkContentB64MD5() (string, bool) {
	currentB64MD5, err := f.computeB64MD5Unlocked()
	if err != nil {
		currentB64MD5 = "" // treat file as "changed" below
	}
	isUnchanged := currentB64MD5 != "" && f.lastUploadedB64MD5 == currentB64MD5

	return currentB64MD5, isUnchanged
}

// maybeReupload clears the in-flight state and honors any queued reupload.
//
// It must be called while holding the lock.
func (f *savedFile) maybeReupload() {
	f.isUploading = false
	if f.reuploadScheduled {
		f.reuploadScheduled = false
		f.doUpload(f.reuploadURL, f.reuploadHeaders)
	}
}

// onFinishUpload marks an upload completed and triggers another if scheduled.
//
// If the upload succeeded, it tells the backend about it through the
// filestream. The local file is deleted later, if it is marked for deletion,
// once the backend acknowledges that; see onAcknowledged.
func (f *savedFile) onFinishUpload(
	task *filetransfer.DefaultUploadTask,
	uploadedB64MD5 string,
) {
	defer f.wg.Done()

	var onComplete func(error)
	f.Lock()
	if task.Err == nil {
		// Record what we believe the server now has.
		f.lastUploadedB64MD5 = uploadedB64MD5
		if f.deleteAfterUpload {
			f.uploadVersion++
			f.uploadAcknowledged = false
			version := f.uploadVersion
			onComplete = func(err error) { f.onAcknowledged(version, err) }
		}
	}
	f.maybeReupload()
	f.Unlock()

	// The notification must be queued after updating the state above, and
	// without holding the lock, because the acknowledgement may arrive
	// at any time after that, on another goroutine.
	if task.Err == nil {
		f.fs.StreamUpdate(&filestream.FilesUploadedUpdate{
			// Convert backslashes to forward slashes in the file path.
			// Since the backend API requires forward slashes.
			RelativePath: filepath.ToSlash(string(f.runPath)),

			OnComplete: onComplete,
		})
	}
}

// onAcknowledged is called when the filestream request that tells the backend
// about an upload completes.
//
// It is not necessarily called for every upload: it is skipped if the request
// is dropped, such as when the filestream has died. In all failure cases the
// local file is kept, so that `wandb sync` can upload it later.
//
// The callback may be called after Finish() and on any goroutine.
func (f *savedFile) onAcknowledged(version uint64, err error) {
	if err != nil {
		f.logger.Debug(
			"runfiles: not deleting file because the backend was not"+
				" notified of its upload",
			"path", f.realPath,
			"error", err,
		)
		return
	}

	f.Lock()
	defer f.Unlock()

	if version != f.uploadVersion {
		return
	}
	f.uploadAcknowledged = true

	// If an upload is in flight or queued, then the local file is newer than
	// the acknowledged upload or is about to be read. It is considered
	// for deletion once that upload is acknowledged.
	if !f.deleteAfterUpload || f.isUploading || f.reuploadScheduled {
		return
	}

	// The file may have been rewritten since it uploaded, in which case the
	// local copy has content the server doesn't have.
	currentB64MD5, err := f.computeB64MD5Unlocked()
	if err != nil || currentB64MD5 != f.lastUploadedB64MD5 {
		return
	}

	// The lock was released while hashing, so recheck for changes made by
	// concurrent calls to Upload or SetDeleteAfterUpload.
	if !f.deleteAfterUpload || f.isUploading || f.reuploadScheduled || version != f.uploadVersion {
		return
	}

	f.deleteLocalFile()
}

// deleteLocalFile removes the run-directory entry without following a final
// symlink or letting a parent symlink escape the run's files directory.
//
// A failure is logged as a warning: the file has been uploaded, so the run
// should not fail because it could not be cleaned up.
//
// It must be called while holding the lock.
func (f *savedFile) deleteLocalFile() {
	root, err := os.OpenRoot(f.filesDir)
	if err == nil {
		defer root.Close()
		err = root.Remove(string(f.runPath))
	}
	if err != nil && !os.IsNotExist(err) {
		f.logger.Warn(
			"runfiles: failed to delete file after upload",
			"path", f.realPath,
			"error", err,
		)
		return
	}

	f.logger.Debug("runfiles: deleted file after upload", "path", f.realPath)
}

// computeB64MD5Unlocked computes the MD5 hash of the file without holding
// the lock.
//
// It must be called while holding the lock, which it temporarily releases.
func (f *savedFile) computeB64MD5Unlocked() (string, error) {
	f.Unlock()
	defer f.Lock()
	return hashencode.ComputeFileB64MD5(f.realPath)
}

// Finish waits for all scheduled uploads of the file to complete.
func (f *savedFile) Finish() {
	f.Lock()
	f.isFinished = true
	f.Unlock()

	f.wg.Wait()
}
