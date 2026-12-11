package stream

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
)

// StreamMux is a multiplexer for streams.
// It is thread-safe and is used to ensure that
// only one stream exists for a given streamId so that
// we can safely add responders to streams.
type StreamMux struct {
	mux   map[string]*Stream
	mutex sync.RWMutex
}

// NewStreamMux creates a new stream mux.
func NewStreamMux() *StreamMux {
	return &StreamMux{
		mux: make(map[string]*Stream),
	}
}

// AddStream reserves the run ID and starts the stream. Opening the transaction
// log can block on disk, so don't hold the mux lock while starting.
func (sm *StreamMux) AddStream(streamId string, stream *Stream) error {
	sm.mutex.Lock()
	if existing, ok := sm.mux[streamId]; ok {
		sm.mutex.Unlock()
		err := fmt.Errorf("run ID %s is in use", streamId)
		if existing != stream {
			stream.abortStart(err)
		}
		return err
	}
	sm.mux[streamId] = stream
	sm.mutex.Unlock()

	if err := stream.start(); err != nil {
		sm.mutex.Lock()
		if sm.mux[streamId] == stream {
			delete(sm.mux, streamId)
		}
		sm.mutex.Unlock()
		stream.abortStart(err)
		return err
	}
	close(stream.started)
	return nil
}

func (s *Stream) waitForStart() (*Stream, error) {
	<-s.started
	if s.startErr != nil {
		return nil, s.startErr
	}
	return s, nil
}

// GetStream gets a stream from the mux.
func (sm *StreamMux) GetStream(streamId string) (*Stream, error) {
	sm.mutex.RLock()
	stream, ok := sm.mux[streamId]
	sm.mutex.RUnlock()
	if !ok {
		return nil, fmt.Errorf("stream %s not found", streamId)
	}
	return stream.waitForStart()
}

// RemoveStream removes a stream from the mux.
func (sm *StreamMux) RemoveStream(streamId string) (*Stream, error) {
	sm.mutex.Lock()
	stream, ok := sm.mux[streamId]
	delete(sm.mux, streamId)
	sm.mutex.Unlock()
	if !ok {
		return nil, fmt.Errorf("stream not found %s", streamId)
	}
	return stream.waitForStart()
}

// popAllStreams removes all streams from the mux and returns them.
func (sm *StreamMux) popAllStreams() []*Stream {
	sm.mutex.Lock()
	defer sm.mutex.Unlock()

	streams := slices.Collect(maps.Values(sm.mux))
	clear(sm.mux)
	return streams
}

// FinishAndCloseAllStreams closes all streams in the mux.
//
// Blocks until all streams are done.
func (sm *StreamMux) FinishAndCloseAllStreams(exitCode int32) {
	wg := sync.WaitGroup{}
	for _, stream := range sm.popAllStreams() {
		wg.Go(func() {
			if _, err := stream.waitForStart(); err == nil {
				stream.FinishAndClose(exitCode)
			}
		})
	}
	wg.Wait()
	slog.Debug("all streams were closed")
}
