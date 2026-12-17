package runfiles

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

	// True only if cleanup is enabled and every publication of this path permits it.
	deleteAfterUpload bool

	// Whether any publication of this path has ruled out deletion.
	keepLocal bool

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
		wg:              &sync.WaitGroup{},
	}
}

func (f *savedFile) SetCategory(category filetransfer.RunFileKind) {
	f.Lock()
	defer f.Unlock()
	f.category = category
}

// SetDeleteAfterUpload records a publication's permission to delete the file.
// Once a publication requires retention, later ones cannot override it.
func (f *savedFile) SetDeleteAfterUpload(requested bool) {
	f.Lock()
	defer f.Unlock()
	f.keepLocal = f.keepLocal || !requested
	f.deleteAfterUpload = requested && !f.keepLocal
}

// Upload schedules an upload of savedFile.
//
// If there is an ongoing upload operation for the file, the new upload
// is scheduled to happen after the previous one completes. Files are only
// reuploaded if their bytes differ from the last successful upload.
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
		// Only a verified copy can be removed; a missing file may reappear.
		f.maybeReupload(currentB64MD5 != "")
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
	f.Unlock()
	currentB64MD5, err := hashencode.ComputeFileB64MD5(f.realPath)
	f.Lock()

	// A late URL can arrive after a successful upload removed the file.
	isUnchanged := f.lastUploadedB64MD5 != "" &&
		(currentB64MD5 == f.lastUploadedB64MD5 || (f.deleteAfterUpload && os.IsNotExist(err)))
	return currentB64MD5, isUnchanged
}

// maybeReupload clears the in-flight state and honors any queued reupload.
//
// It must be called while holding the lock.
func (f *savedFile) maybeReupload(upToDate bool) {
	f.isUploading = false
	if f.reuploadScheduled {
		f.reuploadScheduled = false
		f.doUpload(f.reuploadURL, f.reuploadHeaders)
	} else if upToDate && f.deleteAfterUpload {
		if err := f.removeUploadedMedia(); err != nil && !os.IsNotExist(err) {
			f.logger.Warn("runfiles: media cleanup failed", "path", f.realPath, "error", err)
		}
	}
}

// onFinishUpload marks an upload completed and triggers another if scheduled.
func (f *savedFile) onFinishUpload(
	task *filetransfer.DefaultUploadTask,
	uploadedB64MD5 string,
) {
	if task.Err == nil {
		f.fs.StreamUpdate(&filestream.FilesUploadedUpdate{
			// Convert backslashes to forward slashes in the file path.
			// Since the backend API requires forward slashes.
			RelativePath: filepath.ToSlash(string(f.runPath)),
		})
	}

	f.Lock()
	if task.Err == nil {
		f.lastUploadedB64MD5 = uploadedB64MD5
	}
	f.maybeReupload(task.Err == nil)
	f.Unlock()

	f.wg.Done()
}

// The SDK owns this digest-named entry and can only replace it with the same
// bytes. The caller holds the file lock to exclude new retention requests.
func (f *savedFile) removeUploadedMedia() error {
	root, err := os.OpenRoot(f.filesDir)
	if err != nil {
		return err
	}
	defer root.Close()

	// A relative symlink below media/ can still escape into the rest of the run.
	dir, path, _ := strings.Cut(string(f.runPath), string(os.PathSeparator))
	info, err := root.Lstat(dir)
	if err != nil || !info.IsDir() {
		return err
	}
	media, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer media.Close()

	file, err := media.Lstat(path)
	if err != nil || !file.Mode().IsRegular() {
		return err
	}

	return media.Remove(path)
}

// Finish waits for all scheduled uploads of the file to complete.
func (f *savedFile) Finish() {
	f.Lock()
	f.isFinished = true
	f.Unlock()

	f.wg.Wait()
}
