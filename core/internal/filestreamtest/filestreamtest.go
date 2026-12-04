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
	heldAcks         []func()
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

	var ack func()
	if uploaded, ok := update.(*filestream.FilesUploadedUpdate); ok &&
		uploaded.OnAcknowledged != nil {
		if fs.holdUploadedAcks {
			fs.heldAcks = append(fs.heldAcks, uploaded.OnAcknowledged)
		} else {
			ack = uploaded.OnAcknowledged
		}
	}
	fs.mu.Unlock()

	// Like the real filestream, call back without holding any lock.
	if ack != nil {
		ack()
	}
}

// HoldUploadedAcks holds back acknowledgment callbacks until AcknowledgeUploads
// is called, instead of running them as soon as an update is streamed.
func (fs *FakeFileStream) HoldUploadedAcks(hold bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.holdUploadedAcks = hold
}

// AcknowledgeUploads calls all held callbacks, simulating accepted requests.
func (fs *FakeFileStream) AcknowledgeUploads() {
	fs.mu.Lock()
	acks := fs.heldAcks
	fs.heldAcks = nil
	fs.mu.Unlock()

	for _, ack := range acks {
		ack()
	}
}

func (fs *FakeFileStream) IsStopped() bool {
	return false
}
