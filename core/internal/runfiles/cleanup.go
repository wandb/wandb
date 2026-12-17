package runfiles

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// localRetention serializes retention with removal across different run paths.
type localRetention struct {
	mu        sync.Mutex
	keptPaths map[string]struct{}
}

// cleanupSource identifies both the entry we may unlink and the file we upload.
type cleanupSource struct {
	entry os.FileInfo
	file  os.FileInfo
}

func (f *savedFile) keepLocal() {
	f.Lock()
	defer f.Unlock()

	if f.retention != nil {
		f.retention.mu.Lock()
		f.retention.keptPaths[f.realPath] = struct{}{}
		f.retention.mu.Unlock()
		f.retention = nil
		f.activeCleanup = nil
	}
}

// A leaf symlink may refer to a source outside the run directory.
func (f *savedFile) sourceFile(entry os.FileInfo) (os.FileInfo, error) {
	if entry.Mode()&os.ModeSymlink != 0 {
		return os.Stat(f.realPath)
	}
	return entry, nil
}

func (f *savedFile) captureCleanupSource() *cleanupSource {
	entry, err := os.Lstat(f.realPath)
	if err != nil {
		f.warnCleanup(err)
		return nil
	}
	file, err := f.sourceFile(entry)
	if err != nil {
		f.warnCleanup(err)
		return nil
	}
	return &cleanupSource{entry: entry, file: file}
}

// The caller holds the file lock to exclude newer publications.
func (f *savedFile) removeLocalFile(source *cleanupSource) error {
	root, err := os.OpenRoot(f.filesDir)
	if err != nil {
		return err
	}
	defer root.Close()
	path := string(f.runPath)
	entry, err := root.Lstat(path)
	if err != nil || !sameFileVersion(source.entry, entry) {
		return err
	}
	file, err := f.sourceFile(entry)
	if err != nil || !file.Mode().IsRegular() {
		return err
	}
	if entry.Mode()&os.ModeSymlink != 0 && !sameFileVersion(source.file, file) {
		return nil
	}

	// A directory symlink can make a media path name an unrelated run file.
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return err
		}
	}

	f.retention.mu.Lock()
	defer f.retention.mu.Unlock()
	for kept := range f.retention.keptPaths {
		if info, err := os.Stat(kept); err == nil && os.SameFile(info, file) {
			return nil
		}
	}
	return removeIfUnchanged(root, path, source.entry)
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
