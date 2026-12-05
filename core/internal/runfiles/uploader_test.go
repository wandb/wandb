package runfiles

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitForCleanup_DrainsWorkQueuedDuringCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var uploader uploader
		unblock := make(chan struct{})
		var cleaned []string
		uploader.cleanup.enqueue(func() {
			<-unblock
			cleaned = append(cleaned, "first")
		})
		synctest.Wait()

		uploader.cleanup.enqueue(func() { cleaned = append(cleaned, "second") })
		done := make(chan struct{})
		go func() {
			uploader.WaitForCleanup()
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Error("WaitForCleanup returned before cleanup finished")
		default:
		}

		close(unblock)
		<-done
		synctest.Wait()
		assert.Equal(t, []string{"first", "second"}, cleaned)
	})
}

func TestCleanupKeepsLinkToReplacedTarget(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	parent := t.TempDir()
	target := filepath.Join(parent, "target")
	replacement := filepath.Join(parent, "replacement")
	require.NoError(t, os.WriteFile(target, []byte("uploaded"), 0o600))
	require.NoError(t, os.WriteFile(replacement, []byte("new bytes"), 0o600))
	require.NoError(t, root.Symlink(target, "file"))
	entry, err := root.Lstat("file")
	require.NoError(t, err)
	verifiedTarget, err := os.Stat(target)
	require.NoError(t, err)

	require.NoError(t, os.Rename(replacement, target))
	file := &savedFile{
		runPath:  "file",
		realPath: filepath.Join(root.Name(), "file"),
	}
	file.removeVerifiedFile(root, entry, verifiedTarget)

	content, err := os.ReadFile(file.realPath)
	require.NoError(t, err)
	assert.Equal(t, "new bytes", string(content))
}
