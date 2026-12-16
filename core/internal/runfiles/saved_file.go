package runfiles

import (
	"context"
	"crypto/rand"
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

type uploadURLState uint8

const (
	uploadURLIdle uploadURLState = iota
	uploadURLPending
	uploadURLRepublished // Another NOW arrived while waiting for a URL.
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
	cleanup  *mediaCleanup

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

	// Whether a successful upload may remove the local file.
	// Once a path is marked keep-local, it stays protected for the rest of the run.
	cleanupPolicy cleanupPolicy

	// URL scheduling for cleanup-eligible media, independent of any active transfer.
	uploadURLState uploadURLState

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
	cleanup *mediaCleanup,
) *savedFile {
	return &savedFile{
		beforeRunEndCtx: beforeRunEndCtx,
		fs:              fs,
		ftm:             ftm,
		logger:          logger,
		operations:      operations,
		filesDir:        filesDir,
		cleanup:         cleanup,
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

// shouldRequestUploadURL records a media publication and reports
// whether a new upload URL is needed.
func (f *savedFile) shouldRequestUploadURL() bool {
	f.Lock()
	defer f.Unlock()

	if f.cleanupPolicy == keepPermanently {
		return true
	}
	if f.uploadURLState != uploadURLIdle {
		f.uploadURLState = uploadURLRepublished
		return false
	}
	if f.reuploadScheduled {
		return false
	}

	// An older transfer must not delete this publication, even if scheduling fails.
	f.cleanupPolicy = cleanupUndecided
	f.uploadURLState = uploadURLPending
	return true
}

// retryAfterURLFailure reports whether a coalesced publication still needs a URL.
func (f *savedFile) retryAfterURLFailure() bool {
	f.Lock()
	defer f.Unlock()

	if f.uploadURLState == uploadURLRepublished {
		f.uploadURLState = uploadURLPending
		return true
	}
	f.uploadURLState = uploadURLIdle
	return false
}

func (f *savedFile) keepLocal() {
	f.Lock()
	defer f.Unlock()

	f.cleanupPolicy = keepPermanently
	if f.cleanup != nil {
		f.cleanup.mu.Lock()
		f.cleanup.kept[f.realPath] = struct{}{}
		f.cleanup.mu.Unlock()
	}
}

// Upload schedules an upload of savedFile.
//
// If there is an ongoing upload operation for the file, the new upload
// is scheduled to happen after the previous one completes. Files kept locally
// are only reuploaded if their bytes differ from the last upload.
func (f *savedFile) Upload(url string, headers http.Header) {
	f.Lock()
	defer f.Unlock()

	if f.isFinished {
		return
	}
	if f.uploadURLState != uploadURLIdle && f.cleanupPolicy != keepPermanently {
		f.cleanupPolicy = cleanupAfterUpload
	}
	f.uploadURLState = uploadURLIdle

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

	var source cleanupSource
	var currentB64MD5 string
	// For deletion, remember the entry the transfer is about to read.
	if f.cleanupPolicy == cleanupAfterUpload {
		var err error
		source.entry, err = os.Lstat(f.realPath)
		if source.entry != nil && source.entry.Mode()&os.ModeSymlink != 0 {
			// A leaf symlink may refer to a source outside the run directory.
			source.target, err = os.Stat(f.realPath)
		}
		f.warnCleanup(err)
	} else {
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
		f.onFinishUpload(task, currentB64MD5, source)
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
		f.doUpload(f.reuploadURL, f.reuploadHeaders)
	}
}

// onFinishUpload marks an upload completed and triggers another if scheduled.
//
// On success, it removes eligible files and reports the upload to filestream.
func (f *savedFile) onFinishUpload(
	task *filetransfer.DefaultUploadTask,
	preflightB64MD5 string,
	source cleanupSource,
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
		if f.cleanupPolicy == cleanupAfterUpload && !f.reuploadScheduled {
			f.removeLocalFile(source)
		}
	}
	f.maybeReupload()
	f.Unlock()
}

// mediaCleanup serializes retention with removal across different run paths.
type mediaCleanup struct {
	mu   sync.Mutex
	kept map[string]struct{}
}

type cleanupSource struct {
	entry  os.FileInfo
	target os.FileInfo // only set for a symlink
}

// removeLocalFile unlinks only the entry seen before transfer, within the run root.
// The caller holds the file lock to exclude newer publications.
func (f *savedFile) removeLocalFile(source cleanupSource) {
	if source.entry == nil {
		return
	}
	root, err := os.OpenRoot(f.filesDir)
	if err != nil {
		f.warnCleanup(err)
		return
	}
	defer root.Close()
	path := string(f.runPath)
	current, err := root.Lstat(path)
	if err != nil {
		f.warnCleanup(err)
		return
	}
	if !sameFileVersion(source.entry, current) {
		return
	}
	if current.Mode()&os.ModeSymlink != 0 {
		current, err = os.Stat(f.realPath)
		if err != nil || source.target == nil || !sameFileVersion(source.target, current) {
			return
		}
	}
	if !current.Mode().IsRegular() {
		return
	}

	// A directory symlink can make a media path name an unrelated run file.
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return
		}
	}

	f.cleanup.mu.Lock()
	defer f.cleanup.mu.Unlock()
	// Resolve at cleanup, not registration: an END link may have been retargeted.
	for kept := range f.cleanup.kept {
		if info, err := os.Stat(kept); err == nil && os.SameFile(info, current) {
			return
		}
	}
	f.warnCleanup(removeIfUnchanged(root, path, source.entry))
}

// The SDK can replace path without taking our lock. Only unlink a private
// entry, checking its identity after the atomic move.
func removeIfUnchanged(root *os.Root, path string, uploaded os.FileInfo) (err error) {
	dir := ".wandb-cleanup-" + rand.Text()
	if err := root.Mkdir(dir, 0o700); err != nil {
		return err
	}

	// Never recursively delete an unrestored replacement.
	defer func() {
		if removeErr := root.Remove(dir); err == nil {
			err = removeErr
		}
	}()

	claimed := filepath.Join(dir, "file")
	if err := root.Rename(path, claimed); err != nil {
		return err
	}
	info, err := root.Lstat(claimed)
	if err != nil || !sameFileVersion(uploaded, info) {
		// Link restores the entry without overwriting a still newer publication.
		if err := root.Link(claimed, path); err != nil {
			return fmt.Errorf("replacement preserved at %s: %w", claimed, err)
		}
	}

	return root.Remove(claimed)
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
