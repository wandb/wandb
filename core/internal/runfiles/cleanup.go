package runfiles

import "os"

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

	return root.Remove(path)
}
