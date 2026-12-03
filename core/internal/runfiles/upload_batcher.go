package runfiles

import (
	"sync"
	"time"

	"github.com/wandb/wandb/core/internal/paths"
)

// uploadBatch maps each path to the cleanup version reserved for that upload.
// Zero means no version was reserved; savedFile tracks whether to keep the file.
type uploadBatch map[paths.RelativePath]uint64

// uploadBatcher helps batch many simultaneous upload operations.
type uploadBatcher struct {
	mu sync.Mutex

	// uploadMu is held to cut and upload a batch.
	uploadMu sync.Mutex

	// done is closed when Wait is called to stop batching.
	done chan struct{}

	// Wait group for Add-ed files to get uploaded.
	addWG *sync.WaitGroup

	// Files collected so far.
	runPaths uploadBatch

	// Whether an upload is queued to happen soon.
	isQueued bool

	// How long to wait to collect a batch before sending it.
	delay time.Duration

	// Callback to upload a list of files with their publication versions.
	upload func([]paths.RelativePath, uploadBatch)
}

func newUploadBatcher(
	delay time.Duration,
	upload func([]paths.RelativePath, uploadBatch),
) *uploadBatcher {
	return &uploadBatcher{
		done:     make(chan struct{}),
		addWG:    &sync.WaitGroup{},
		runPaths: make(uploadBatch),

		delay:  delay,
		upload: upload,
	}
}

// Add adds files to the next upload batch, scheduling one if necessary.
func (b *uploadBatcher) Add(runPaths uploadBatch) {
	if len(runPaths) == 0 {
		return
	}
	if b.delay == 0 {
		b.send(runPaths)
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	for path, version := range runPaths {
		b.runPaths[path] = version
	}

	if !b.isQueued {
		b.isQueued = true

		b.addWG.Add(1)
		go func() {
			defer b.addWG.Done()

			select {
			case <-time.After(b.delay):
			case <-b.done:
			}

			b.uploadBatch()
		}()
	}
}

// Close stops batching and flushes any Add calls.
//
// Unlike Wait, it may only be called once.
func (b *uploadBatcher) Close() {
	close(b.done)
}

// Wait blocks until all files from previous Add calls are uploaded.
func (b *uploadBatcher) Wait() {
	b.addWG.Wait()
}

func (b *uploadBatcher) uploadBatch() {
	// Block and keep batching until the previous batch goes through.
	b.uploadMu.Lock()
	defer b.uploadMu.Unlock()

	// Cut the batch.
	b.mu.Lock()
	b.isQueued = false
	batch := b.runPaths
	b.runPaths = make(uploadBatch)
	b.mu.Unlock()

	b.send(batch)
}

func (b *uploadBatcher) send(batch uploadBatch) {
	runPaths := make([]paths.RelativePath, 0, len(batch))
	for runPath := range batch {
		runPaths = append(runPaths, runPath)
	}
	b.upload(runPaths, batch)
}
