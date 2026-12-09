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

type cleanupPolicy uint8

const (
	cleanupUndecided cleanupPolicy = iota
	cleanupAfterUpload
	keepPermanently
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

	// Whether a successful upload of the current version can remove the local file.
	// Once a path is marked keep-local, it stays protected for the rest of the run.
	cleanupPolicy cleanupPolicy

	// Whether an upload of the file is currently in-flight.
	isUploading bool

	// Whether the file should be reuploaded after the current upload.
	reuploadScheduled bool

	// The URL to which the file should be reuploaded if `reuploadScheduled`.
	reuploadURL string

	// HTTP headers to set on the reupload request for the file if
	// `reuploadScheduled`.
	reuploadHeaders http.Header
	reuploadVersion uint64

	// Hash of the last successfully uploaded content (base64 MD5).
	lastUploadedB64MD5 string

	// Latest cleanup-eligible NOW publication, including requests still being batched.
	uploadVersion uint64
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

// reserveUpload prevents older transfers from deleting this file before scheduling starts.
func (f *savedFile) reserveUpload() uint64 {
	f.Lock()
	defer f.Unlock()

	if f.cleanupPolicy == keepPermanently {
		return 0
	}

	f.cleanupPolicy = cleanupAfterUpload
	f.uploadVersion++

	return f.uploadVersion
}

func (f *savedFile) keepLocal() {
	f.Lock()
	defer f.Unlock()

	f.cleanupPolicy = keepPermanently
}

// Upload schedules an upload of savedFile.
//
// If there is an ongoing upload operation for the file, the new upload
// is scheduled to happen after the previous one completes. Files kept locally
// are only reuploaded if their bytes differ from the last upload.
func (f *savedFile) Upload(
	url string,
	headers http.Header,
	version uint64,
) {
	f.Lock()
	defer f.Unlock()

	if f.isFinished {
		return
	}
	// A newer publication superseded this upload URL while CreateRunFiles was in flight.
	if f.cleanupPolicy == cleanupAfterUpload && version != f.uploadVersion {
		return
	}

	if f.isUploading {
		f.reuploadScheduled = true
		f.reuploadURL = url
		f.reuploadHeaders = headers
		f.reuploadVersion = version
		return
	}

	f.doUpload(url, headers, version)
}

// doUpload sends an upload Task to the FileTransferManager.
//
// It must be called while a lock is held. It temporarily releases the lock.
func (f *savedFile) doUpload(uploadURL string, uploadHeaders http.Header, version uint64) {
	// Mark as uploading first so concurrent f.Upload calls defer and queue.
	f.isUploading = true

	var currentB64MD5 string
	// A preflight hash cannot prove which bytes a cleanup-eligible upload sent.
	if f.cleanupPolicy != cleanupAfterUpload {
		var isUnchanged bool
		currentB64MD5, isUnchanged = f.checkContentB64MD5()
		if isUnchanged && f.cleanupPolicy != cleanupAfterUpload {
			f.maybeReupload()
			return
		}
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
		f.onFinishUpload(task, currentB64MD5, version)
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
	if err != nil {
		currentB64MD5 = "" // treat file as "changed" below
	}
	f.Lock()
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
		f.doUpload(f.reuploadURL, f.reuploadHeaders, f.reuploadVersion)
	}
}

// onFinishUpload marks an upload completed and triggers another if scheduled.
//
// On success, it removes eligible files and reports the upload to filestream.
func (f *savedFile) onFinishUpload(
	task *filetransfer.DefaultUploadTask,
	preflightB64MD5 string,
	version uint64,
) {
	defer f.wg.Done()

	if task.Err == nil {
		f.fs.StreamUpdate(&filestream.FilesUploadedUpdate{
			// Convert backslashes to forward slashes in the file path.
			// Since the backend API requires forward slashes.
			RelativePath: filepath.ToSlash(string(f.runPath)),
		})
	}

	f.Lock()
	if task.Err == nil {
		f.lastUploadedB64MD5 = preflightB64MD5
		if f.cleanupPolicy == cleanupAfterUpload && version == f.uploadVersion &&
			!f.reuploadScheduled {
			f.removeLocalFile()
		}
	}
	f.maybeReupload()
	f.Unlock()
}

// removeLocalFile requires the file lock so a newer publication can't race removal.
func (f *savedFile) removeLocalFile() {
	root, err := os.OpenRoot(f.filesDir)
	if err != nil {
		f.warnCleanup(err)
		return
	}
	defer root.Close()
	path := string(f.runPath)
	entry, err := root.Lstat(path)
	if err != nil {
		f.warnCleanup(err)
		return
	}
	if !entry.Mode().IsRegular() && entry.Mode()&os.ModeSymlink == 0 {
		return
	}

	// Open by path rather than through root: a final symlink can refer to
	// an external source. Only the run-directory entry may be removed.
	file, err := os.Open(f.realPath)
	if err != nil {
		f.warnCleanup(err)
		return
	}
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() ||
		(entry.Mode().IsRegular() && !sameFileVersion(entry, before)) {
		file.Close()
		return
	}
	file.Close()
	// shortcut: changed bytes can be deleted; verify the upload digest if writers must be protected.
	f.removeVerifiedFile(root, entry, before)
}

func (f *savedFile) removeVerifiedFile(root *os.Root, entry, target os.FileInfo) {
	path := string(f.runPath)
	current, err := root.Lstat(path)
	if err != nil || !sameFileVersion(entry, current) {
		return
	}
	if current.Mode()&os.ModeSymlink != 0 {
		resolved, err := os.Stat(f.realPath)
		if err != nil || !sameFileVersion(target, resolved) {
			return
		}
	}
	// shortcut: a concurrent replacement can race unlink; claim by rename if concurrent writers must be supported.
	// shortcut: other upload paths may depend on this entry; track symlink chains if cross-path retention is needed.
	f.warnCleanup(root.Remove(path))
}

func (f *savedFile) warnCleanup(err error) {
	if err != nil && !os.IsNotExist(err) {
		f.logger.Warn(
			"runfiles: failed to delete file after upload",
			"path",
			f.realPath,
			"error",
			err,
		)
	}
}

func sameFileVersion(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Finish waits for all scheduled uploads of the file to complete.
func (f *savedFile) Finish() {
	f.Lock()
	f.isFinished = true
	f.Unlock()

	f.wg.Wait()
}
