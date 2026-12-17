package runfiles

import (
	"os"
	"sync"
)

// localRetention serializes retention with removal across different run paths.
type localRetention struct {
	mu        sync.Mutex
	keptPaths map[string]struct{}
}

func (r *localRetention) keep(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keptPaths[path] = struct{}{}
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
