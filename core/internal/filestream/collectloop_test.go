package filestream_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"

	. "github.com/wandb/wandb/core/internal/filestream"
	"github.com/wandb/wandb/core/internal/filestream/metricsbatch"
	"github.com/wandb/wandb/core/internal/observability"
)

func TestCollectLoop_FirstTwoHistoryRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := CollectLoop{
			Logger:  observability.NewNoOpLogger(),
			Printer: observability.NewPrinter(0),
		}
		defer loop.Printer.Close()
		requests := make(chan *FileStreamRequest)
		defer close(requests)
		out := loop.Start(&FileStreamState{MaxRequestSizeBytes: 99999}, requests)
		start := time.Now()

		// Background traffic used the first transmission and queued another.
		requests <- &FileStreamRequest{Events: []Event{{Line: "{}"}}}
		out.NextRequest(nil)
		requests <- &FileStreamRequest{Events: []Event{{Line: "{}"}}}
		time.Sleep(3 * time.Second)

		var history metricsbatch.Builder
		history.Append(&metricsbatch.Row{})
		requests <- &FileStreamRequest{TypedHistory: &history}
		time.Sleep(time.Second)
		requests <- &FileStreamRequest{Events: []Event{{Line: "{}"}}}
		first, _ := out.NextRequest(nil)
		assert.NotNil(t, first.TypedHistory)
		assert.Equal(t, 5*time.Second, time.Since(start))

		time.Sleep(time.Second)
		requests <- &FileStreamRequest{HistoryLines: []string{"{}"}}
		second, _ := out.NextRequest(nil)
		assert.Equal(t, 1, second.Files[HistoryFileName].Offset)
		assert.Equal(t, 8*time.Second, time.Since(start))

		// The next row waits for the original 15-second deadline.
		time.Sleep(time.Second)
		requests <- &FileStreamRequest{HistoryLines: []string{"{}"}}
		out.NextRequest(nil)
		assert.WithinDuration(t, start.Add(15*time.Second), time.Now(), time.Millisecond)
	})
}

func TestCollectLoop_BatchesWhileWaiting(t *testing.T) {
	requests := make(chan *FileStreamRequest)
	defer close(requests)
	loop := CollectLoop{
		Logger:            observability.NewNoOpLogger(),
		Printer:           observability.NewPrinter(0),
		TransmitRateLimit: rate.NewLimiter(rate.Inf, 1),
	}
	state := &FileStreamState{MaxRequestSizeBytes: 99999}

	set := func(s string) map[string]struct{} {
		return map[string]struct{}{s: {}}
	}

	transmissions := loop.Start(state, requests)
	requests <- &FileStreamRequest{UploadedFiles: set("one")}
	requests <- &FileStreamRequest{UploadedFiles: set("two")}
	requests <- &FileStreamRequest{UploadedFiles: set("three")}

	req, _ := transmissions.NextRequest(make(<-chan time.Time))
	transmissions.IgnoreFutureRequests()

	assert.Len(t, req.Uploaded, 3)
	assert.Contains(t, req.Uploaded, "one")
	assert.Contains(t, req.Uploaded, "two")
	assert.Contains(t, req.Uploaded, "three")
}

func TestCollectLoop_SendsLastRequestImmediately(t *testing.T) {
	requests := make(chan *FileStreamRequest)
	// Use a rate limiter that never lets requests through.
	loop := CollectLoop{
		Logger:            observability.NewNoOpLogger(),
		Printer:           observability.NewPrinter(0),
		TransmitRateLimit: &rate.Limiter{},
	}
	state := &FileStreamState{MaxRequestSizeBytes: 99999}

	transmissions := loop.Start(state, requests)
	close(requests)
	request1, ok1 := transmissions.NextRequest(make(<-chan time.Time))
	request2, ok2 := transmissions.NextRequest(make(<-chan time.Time))

	assert.True(t, ok1)
	assert.NotNil(t, request1)
	assert.False(t, ok2)
	assert.Nil(t, request2)
}

func TestCollectLoop_BlocksOnceAtMaxSize(t *testing.T) {
	requests := make(chan *FileStreamRequest)
	loop := CollectLoop{
		Logger:            observability.NewNoOpLogger(),
		Printer:           observability.NewPrinter(0),
		TransmitRateLimit: rate.NewLimiter(rate.Inf, 1),
	}
	state := &FileStreamState{MaxRequestSizeBytes: 5}

	transmissions := loop.Start(state, requests)
	requests <- &FileStreamRequest{HistoryLines: []string{`{"x": "12345"}`}}

	// Verify that the loop blocks since the above request is above max size.
	select {
	case requests <- &FileStreamRequest{}:
		t.Error("accepted update beyond max size")
	case <-time.After(10 * time.Millisecond):
	}

	close(requests)
	transmissions.IgnoreFutureRequests()
}
