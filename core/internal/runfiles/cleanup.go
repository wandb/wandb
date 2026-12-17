package runfiles

import (
	"os"
	"strings"
)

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
