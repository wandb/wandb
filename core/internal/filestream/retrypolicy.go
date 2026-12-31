package filestream

import (
	"context"
	"net/http"
	"time"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/observability"
)

// DefaultUnmarked404RetryDeadline is how long a filestream request retries
// an unbroken run of 404s that lack the server's response-origin header.
//
// It is meant to outlast a load balancer or ingress outage, while bounding
// how long a real 404 that lost its header keeps a run retrying. It applies
// only to these 404s; every other retried failure keeps the filestream retry
// budget.
//
// The value is a judgment call, not a measured limit. A longer deadline rides
// out longer outages, but in the bad case costs more: the filestream backoff
// waits at most DefaultRetryWaitMax between attempts, so a run sends about
// 120 requests in 2 hours, and finishing the run waits for the deadline.
const DefaultUnmarked404RetryDeadline = 2 * time.Hour

// RetryPolicy is the retry policy for filestream requests.
//
// It is clients.RetryMostFailures, except that a request whose context was
// prepared by withUnmarked404Retry also retries 404s without the
// api.ServerHeader header, for up to a deadline, if the context's check
// allows it when the first such 404 arrives.
//
// The W&B server marks every response with that header. A 404 without it
// likely came from a load balancer, ingress or proxy in front of the server,
// for example while the server is unreachable, and not from the server saying
// the run doesn't exist. A marked 404 still stops uploads.
//
// This is only used for filestream: other clients share
// clients.RetryMostFailures, and file uploads go to storage that never sends
// the header.
func RetryPolicy(
	ctx context.Context,
	resp *http.Response,
	err error,
) (bool, error) {
	if state, ok := ctx.Value(unmarked404RetryKey{}).(*unmarked404Retry); ok {
		if state.shouldRetry(ctx, resp, err) {
			return true, nil
		}
	}

	return clients.RetryMostFailures(ctx, resp, err)
}

// Backoff is the retry backoff for filestream requests.
//
// It is clients.ExponentialBackoffWithJitter, except that after a 404 that
// RetryPolicy retries for lacking the response-origin header, the wait ends
// by that rule's deadline. Without this, a long Retry-After on such a 404
// would keep the request waiting past the deadline, and finishing a run
// waits for it. If the next attempt gets another such 404, RetryPolicy
// stops.
func Backoff(
	minimum, maximum time.Duration,
	attemptNum int,
	resp *http.Response,
) time.Duration {
	wait := clients.ExponentialBackoffWithJitter(
		minimum,
		maximum,
		attemptNum,
		resp,
	)

	if resp == nil || resp.Request == nil {
		return wait
	}

	ctx := resp.Request.Context()
	if state, ok := ctx.Value(unmarked404RetryKey{}).(*unmarked404Retry); ok {
		return state.capWait(wait)
	}

	return wait
}

type unmarked404RetryKey struct{}

// unmarked404Retry tracks the 404s without the response-origin header that a
// single filestream request has received.
//
// The streak is the current unbroken run of unmarked 404s. The deadline
// measures it, and any other response ends it. firstRetryAt and unmarked404s
// cover the whole request instead, so that the outcome telemetry describes
// the whole request even if another failure, like a 503, came in between.
//
// It is used by one request in one goroutine, so it is not lock-protected.
type unmarked404Retry struct {
	deadline time.Duration
	logger   *observability.CoreLogger

	// allowed reports whether to retry unmarked 404s at all.
	//
	// It is called only when an unmarked 404 starts a streak, because it may
	// make a network request. Its context ends at the streak's deadline.
	allowed func(context.Context) bool

	// deferred holds the deadline event until the filestream finishes.
	deferred *deferredTelemetry

	// streakStart is when the current unbroken run of unmarked 404s began.
	//
	// It is zero if the last response was not an unmarked 404.
	streakStart time.Time

	// firstRetryAt is when the request first retried an unmarked 404.
	//
	// It is zero if the request has not retried one. Other responses
	// don't reset it.
	firstRetryAt time.Time

	// unmarked404s counts the unmarked 404s the request retried, plus one
	// that hit the deadline.
	unmarked404s int
}

// withUnmarked404Retry returns a context in which RetryPolicy retries
// 404s without the response-origin header for up to the deadline, if
// allowed returns true when the first such 404 arrives.
//
// The deadline is measured from the first such 404 in an unbroken run of
// them. Any other response, like a success or a 503, ends the run.
//
// A deadline that runs out is reported through deferred.
func withUnmarked404Retry(
	ctx context.Context,
	deadline time.Duration,
	allowed func(context.Context) bool,
	logger *observability.CoreLogger,
	deferred *deferredTelemetry,
) context.Context {
	return context.WithValue(
		ctx,
		unmarked404RetryKey{},
		&unmarked404Retry{
			deadline: deadline,
			logger:   logger,
			allowed:  allowed,
			deferred: deferred,
		},
	)
}

// capWait shortens a retry wait so that it ends by the deadline of the
// current run of unmarked 404s, if the last response was one.
func (s *unmarked404Retry) capWait(wait time.Duration) time.Duration {
	if s.streakStart.IsZero() {
		return wait
	}

	remaining := s.deadline - time.Since(s.streakStart)
	return max(0, min(wait, remaining))
}

// shouldRetry reports whether to retry a response because it is an
// unmarked 404 within the deadline.
//
// A false result means the default policy decides.
func (s *unmarked404Retry) shouldRetry(
	ctx context.Context,
	resp *http.Response,
	err error,
) bool {
	isUnmarked404 := err == nil &&
		resp != nil &&
		resp.StatusCode == http.StatusNotFound &&
		!api.HasServerHeader(resp)

	if !isUnmarked404 {
		s.streakStart = time.Time{}
		s.recordOutcome(ctx, resp)
		return false
	}

	if ctx.Err() != nil {
		return false
	}

	if s.streakStart.IsZero() {
		// Start the deadline before the check, which may take time if it
		// queries the server's features, and end the check by the deadline.
		// A check that finishes at the deadline doesn't start a streak.
		start := time.Now()
		checkCtx, cancel := context.WithDeadline(ctx, start.Add(s.deadline))
		allowed := s.allowed(checkCtx) && checkCtx.Err() == nil
		cancel()
		if !allowed {
			return false
		}

		s.unmarked404s++
		s.startStreak(start)
		return true
	}

	s.unmarked404s++
	if time.Since(s.streakStart) >= s.deadline {
		s.recordDeadlineExceeded()
		return false
	}

	return true
}

// startStreak starts a run of unmarked 404s at start, which starts the
// deadline, and logs it.
//
// The request's first run also sets firstRetryAt.
func (s *unmarked404Retry) startStreak(start time.Time) {
	s.streakStart = start

	if s.firstRetryAt.IsZero() {
		s.firstRetryAt = start
		s.logger.Warn(
			"filestream: got a 404 without the server's response-origin"+
				" header, likely from a load balancer or proxy; retrying",
			"header", api.ServerHeader,
			"deadline", s.deadline)
		return
	}

	s.logger.Warn(
		"filestream: 404s without the server's response-origin header"+
			" resumed after a different response; retrying with a new deadline",
		"header", api.ServerHeader,
		"deadline", s.deadline,
		"since_first", time.Since(s.firstRetryAt),
		"unmarked_404s", s.unmarked404s)
}

// recordOutcome records a success or a server 404 after retried unmarked
// 404s; both end the request.
//
// Transport errors, other statuses and canceled requests record nothing.
// The default policy fails a canceled request with ctx.Err(), even on a
// success.
func (s *unmarked404Retry) recordOutcome(
	ctx context.Context,
	resp *http.Response,
) {
	if s.firstRetryAt.IsZero() || resp == nil || ctx.Err() != nil {
		return
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		s.recordRecovered()
	case resp.StatusCode == http.StatusNotFound:
		s.recordStoppedByServer()
	}
}
