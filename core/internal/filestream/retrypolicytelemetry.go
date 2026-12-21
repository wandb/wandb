package filestream

import (
	"strconv"
	"sync/atomic"
	"time"

	"github.com/wandb/wandb/core/internal/observability"
)

// Telemetry events for requests that retried 404s lacking the server's
// response-origin header. See RetryPolicy.
//
// Something in front of the W&B server sends these 404s, so the server never
// sees them, and these events are the only way to tell whether the retries
// help. Each is a counter plus a log record with the request's
// duration_seconds, unmarked_404s and deadline_seconds.
const (
	// eventUnmarked404Recovered counts requests that retried header-less 404s
	// and then succeeded, even if other retried failures came in between.
	eventUnmarked404Recovered = "filestream_unmarked_404_recovered"

	// eventUnmarked404DeadlineExceeded counts requests whose unbroken run of
	// header-less 404s outlasted the deadline, which stops uploads.
	//
	// It is recorded when the filestream finishes. See deferredTelemetry.
	eventUnmarked404DeadlineExceeded = "filestream_unmarked_404_deadline_exceeded"

	// eventUnmarked404StoppedByServer counts requests that retried header-less
	// 404s and then got a 404 from the server itself, which stops uploads.
	eventUnmarked404StoppedByServer = "filestream_unmarked_404_stopped_by_server"
)

// recordRecovered reports a successful upload after header-less 404s.
func (s *unmarked404Retry) recordRecovered() {
	elapsed := time.Since(s.firstRetryAt)
	s.logger.Info(
		"filestream: upload succeeded after 404s without the server's"+
			" response-origin header",
		"after", elapsed,
		"unmarked_404s", s.unmarked404s)
	s.logger.RecordTelemetry(eventUnmarked404Recovered, s.attributes(elapsed))
}

// recordDeadlineExceeded reports giving up on header-less 404s.
func (s *unmarked404Retry) recordDeadlineExceeded() {
	elapsed := time.Since(s.firstRetryAt)
	s.logger.Error(
		"filestream: 404s without the server's response-origin header"+
			" lasted past the deadline; stopping",
		"after", elapsed,
		"deadline", s.deadline,
		"unmarked_404s", s.unmarked404s)
	s.deferred.set(s.attributes(elapsed))
}

// recordStoppedByServer reports a server 404 after header-less 404s.
func (s *unmarked404Retry) recordStoppedByServer() {
	elapsed := time.Since(s.firstRetryAt)
	s.logger.Warn(
		"filestream: got a 404 from the server after 404s from"+
			" something in front of it; stopping",
		"after", elapsed,
		"unmarked_404s", s.unmarked404s)
	s.logger.RecordTelemetry(eventUnmarked404StoppedByServer, s.attributes(elapsed))
}

// attributes describes the request's header-less 404s for an outcome event.
//
// elapsed is the time since the request's first such 404. Every outcome
// covers the whole request, including any other failures in between.
func (s *unmarked404Retry) attributes(elapsed time.Duration) map[string]string {
	return map[string]string{
		"duration_seconds": wholeSeconds(elapsed),
		"unmarked_404s":    strconv.Itoa(s.unmarked404s),
		"deadline_seconds": wholeSeconds(s.deadline),
	}
}

// wholeSeconds formats a duration as a whole number of seconds.
func wholeSeconds(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Second), 10)
}

// deferredTelemetry holds the deadline event until the filestream finishes.
//
// Telemetry goes to the same W&B server, through the same load balancer or
// proxy, so an event recorded while header-less 404s are still arriving is
// likely dropped. Waiting until the filestream finishes gives the outage time
// to end, after which the stream sends pending telemetry before it shuts
// down. The event is still lost if the outage outlasts the run or the
// process exits without finishing the filestream.
//
// A filestream stops uploading at its first exceeded deadline, so there is
// at most one event. It is safe for concurrent use, and the zero value is
// ready to use.
type deferredTelemetry struct {
	deadlineExceeded atomic.Pointer[map[string]string]
}

// set holds the deadline event's attributes.
func (d *deferredTelemetry) set(attributes map[string]string) {
	d.deadlineExceeded.Store(&attributes)
}

// flush records the held event, if any.
func (d *deferredTelemetry) flush(logger *observability.CoreLogger) {
	if attributes := d.deadlineExceeded.Swap(nil); attributes != nil {
		logger.RecordTelemetry(eventUnmarked404DeadlineExceeded, *attributes)
	}
}
