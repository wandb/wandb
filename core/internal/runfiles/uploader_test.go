package runfiles

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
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
