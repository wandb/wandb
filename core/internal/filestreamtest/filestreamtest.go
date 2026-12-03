package filestreamtest

import (
	"slices"
	"sync"

	"github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/settings"
)

// A fake implementation of FileStream.
//
// By default, it acknowledges every [filestream.FilesUploadedUpdate] as
// successfully sent as soon as it is streamed. Call [HoldUploadedAcks] to
// control that.
type FakeFileStream struct {
	mu      sync.Mutex
	updates []filestream.Update

	holdUploadedAcks bool
	heldAcks         []func(error)
}

func NewFakeFileStream() *FakeFileStream {
	return &FakeFileStream{
		updates: make([]filestream.Update, 0),
	}
}

// GetUpdates returns all updates passed to `StreamUpdate`.
func (fs *FakeFileStream) GetUpdates() []filestream.Update {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return slices.Clone(fs.updates)
}

// GetRequest returns a request accumulated from applying all updates.
func (fs *FakeFileStream) GetRequest(
	s *settings.Settings,
) *filestream.FileStreamRequest {
	fullRequest := &filestream.FileStreamRequest{}

	for _, update := range fs.GetUpdates() {
		_ = update.Apply(filestream.UpdateContext{
			MakeRequest: func(request *filestream.FileStreamRequest) {
				fullRequest.Merge(request)
			},

			Settings: s,
			Logger:   observability.NewNoOpLogger(),
			Printer:  observability.NewPrinter(0),
		})
	}

	return fullRequest
}

// Prove that we implement the interface.
var _ filestream.FileStream = &FakeFileStream{}

func (fs *FakeFileStream) Start(
	entity string,
	project string,
	runID string,
	segmentID string,
	offsetMap filestream.FileStreamOffsetMap,
) {
}

func (fs *FakeFileStream) FinishWithExit(int32) {}
func (fs *FakeFileStream) FinishWithoutExit()   {}

func (fs *FakeFileStream) StreamUpdate(update filestream.Update) {
	fs.mu.Lock()
	fs.updates = append(fs.updates, update)

	var ack func(error)
	if uploaded, ok := update.(*filestream.FilesUploadedUpdate); ok &&
		uploaded.OnComplete != nil {
		if fs.holdUploadedAcks {
			fs.heldAcks = append(fs.heldAcks, uploaded.OnComplete)
		} else {
			ack = uploaded.OnComplete
		}
	}
	fs.mu.Unlock()

	// Like the real filestream, call back without holding any lock.
	if ack != nil {
		ack(nil)
	}
}

// HoldUploadedAcks sets whether to hold back the completion callbacks of
// [filestream.FilesUploadedUpdate] instead of calling them when the update is
// streamed.
//
// Held callbacks are called by [FakeFileStream.CompleteUploadedAcks].
func (fs *FakeFileStream) HoldUploadedAcks(hold bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.holdUploadedAcks = hold
}

// CompleteUploadedAcks calls all held completion callbacks with the error,
// simulating the filestream request that carried them finishing.
//
// A nil error simulates a successful request.
func (fs *FakeFileStream) CompleteUploadedAcks(err error) {
	fs.mu.Lock()
	acks := fs.heldAcks
	fs.heldAcks = nil
	fs.mu.Unlock()

	for _, ack := range acks {
		ack(err)
	}
}

func (fs *FakeFileStream) IsStopped() bool {
	return false
}
