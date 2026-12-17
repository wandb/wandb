package runfiles

import (
	"os"
	"path/filepath"
	"sync"
)

// localRetention serializes retention with removal across different run paths.
type localRetention struct {
	mu        sync.Mutex
	keptPaths map[string]struct{}
}

func (f *savedFile) keepLocal() {
	f.Lock()
	defer f.Unlock()

	if f.retention != nil {
		f.retention.mu.Lock()
		f.retention.keptPaths[f.realPath] = struct{}{}
		f.retention.mu.Unlock()
		f.retention = nil
	}
}

// The SDK owns this digest-named entry and can only replace it with the same
// bytes. The caller holds the file lock to exclude new retention requests.
func (f *savedFile) removeUploadedMedia() {
	if err := f.removeLocalFile(); err != nil && !os.IsNotExist(err) {
		f.logger.Warn("runfiles: media cleanup failed", "path", f.realPath, "error", err)
	}
}

func (f *savedFile) removeLocalFile() error {
	root, err := os.OpenRoot(f.filesDir)
	if err != nil {
		return err
	}
	defer root.Close()
	path := string(f.runPath)
	// A directory symlink can make a media path name an unrelated run file.
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return err
		}
	}
	file, err := root.Lstat(path)
	if err != nil || !file.Mode().IsRegular() {
		return err
	}

	f.retention.mu.Lock()
	defer f.retention.mu.Unlock()
	for kept := range f.retention.keptPaths {
		if info, err := os.Lstat(kept); err == nil && os.SameFile(info, file) {
			return nil
		}
	}
	return root.Remove(path)
}
