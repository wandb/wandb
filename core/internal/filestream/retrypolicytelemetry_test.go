package filestream

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/analyticstest"
	"github.com/wandb/wandb/core/internal/observability"
)

var allUnmarked404Events = []string{
	eventUnmarked404Recovered,
	eventUnmarked404DeadlineExceeded,
	eventUnmarked404StoppedByServer,
}

// newTelemetryLogger returns a logger that exports telemetry to a test
// OTLP collector, plus the collector to read the events back from.
func newTelemetryLogger(
	t *testing.T,
) (*observability.CoreLogger, *analyticstest.OpenTelemetryProxyTest) {
	t.Helper()

	proxy := analyticstest.NewOpenTelemetryProxyTest(t)
	logger := observability.NewCoreLogger(
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		analytics.NewTelemetryRecorder(
			proxy.OpenTelemetryProxy,
			analytics.NewTelemetryContext(),
		),
	)
	return logger, proxy
}

// recordedEvents flushes the exporter and returns the counter value and
// log record of each named event that was recorded.
func recordedEvents(
	t *testing.T,
	proxy *analyticstest.OpenTelemetryProxyTest,
) (map[string]int64, map[string]analyticstest.Log) {
	t.Helper()
	require.NoError(t, proxy.Shutdown(context.Background()))

	counts := make(map[string]int64)
	logs := make(map[string]analyticstest.Log)
	for _, name := range allUnmarked404Events {
		if counter, ok := proxy.FindMetric(name); ok {
			counts[name] = counter.Value
		}
		if log, ok := proxy.FindLog(name); ok {
			logs[name] = log
		}
	}
	return counts, logs
}

// outcomeAttributes returns the attributes an outcome event sets, without
// the ones every telemetry event carries.
func outcomeAttributes(log analyticstest.Log) map[string]string {
	attributes := make(map[string]string)
	for _, key := range []string{
		"unmarked_404s",
		"duration_seconds",
		"deadline_seconds",
	} {
		if value, ok := log.Attributes[key]; ok {
			attributes[key] = value
		}
	}
	return attributes
}

// withAllowedUnmarked404Retry returns a request context with the header-less
// 404 rule, whose check always allows it.
func withAllowedUnmarked404Retry(
	t *testing.T,
	deadline time.Duration,
	logger *observability.CoreLogger,
	deferred *deferredTelemetry,
) context.Context {
	t.Helper()
	return withUnmarked404Retry(
		t.Context(),
		deadline,
		func(context.Context) bool { return true },
		logger,
		deferred,
	)
}

// policyStep is one attempt's result passed to RetryPolicy: a response, or a
// transport error if err is set.
type policyStep struct {
	status int
	marked bool
	err    error
}

var (
	unmarked404Step = policyStep{status: http.StatusNotFound}
	marked404Step   = policyStep{status: http.StatusNotFound, marked: true}
	marked503Step   = policyStep{status: http.StatusServiceUnavailable, marked: true}
	markedOKStep    = policyStep{status: http.StatusOK, marked: true}
	transportStep   = policyStep{err: io.ErrUnexpectedEOF}
)

func (s policyStep) apply(ctx context.Context) bool {
	if s.err != nil {
		retry, _ := RetryPolicy(ctx, nil, s.err)
		return retry
	}
	retry, _ := RetryPolicy(ctx, response(s.status, s.marked), nil)
	return retry
}

// A request records one outcome when the server answers again, covering all
// of its header-less 404s, even if other failures came in between.
func TestTelemetry_Outcome(t *testing.T) {
	for _, tc := range []struct {
		name         string
		steps        []policyStep
		event        string
		unmarked404s string
	}{
		{
			name:         "success",
			steps:        []policyStep{unmarked404Step, unmarked404Step, unmarked404Step, markedOKStep},
			event:        eventUnmarked404Recovered,
			unmarked404s: "3",
		},
		{
			name:         "server 404",
			steps:        []policyStep{unmarked404Step, marked404Step},
			event:        eventUnmarked404StoppedByServer,
			unmarked404s: "1",
		},
		{
			name: "success after other failures",
			steps: []policyStep{
				unmarked404Step, marked503Step,
				unmarked404Step, transportStep,
				unmarked404Step, markedOKStep,
			},
			event:        eventUnmarked404Recovered,
			unmarked404s: "3",
		},
		{
			name:         "server 404 after a transport error",
			steps:        []policyStep{unmarked404Step, transportStep, marked404Step},
			event:        eventUnmarked404StoppedByServer,
			unmarked404s: "1",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger, proxy := newTelemetryLogger(t)
			ctx := withAllowedUnmarked404Retry(t, time.Hour, logger,
				&deferredTelemetry{})

			for _, step := range tc.steps {
				step.apply(ctx)
			}

			counts, logs := recordedEvents(t, proxy)
			assert.Equal(t, map[string]int64{tc.event: 1}, counts)
			assert.Equal(t, map[string]string{
				"unmarked_404s":    tc.unmarked404s,
				"duration_seconds": "0",
				"deadline_seconds": "3600",
			}, outcomeAttributes(logs[tc.event]))
		})
	}
}

// While header-less 404s keep arriving, the server is likely unreachable and
// telemetry sent then would be dropped, so a deadline that runs out is
// recorded only when the filestream finishes. The event covers the whole
// request, including 404s before a 503 that restarted the deadline.
func TestTelemetry_PastDeadline_RecordedOnlyAtFinish(t *testing.T) {
	for _, finished := range []bool{false, true} {
		name := "before finish"
		if finished {
			name = "at finish"
		}
		t.Run(name, func(t *testing.T) {
			logger, proxy := newTelemetryLogger(t)
			deferred := &deferredTelemetry{}
			var lastRetried bool

			// The telemetry collector stays outside the bubble, since it uses
			// the network; only the policy runs on the bubble's clock.
			synctest.Test(t, func(t *testing.T) {
				ctx := withAllowedUnmarked404Retry(t, time.Hour, logger, deferred)

				unmarked404Step.apply(ctx)
				marked503Step.apply(ctx)
				unmarked404Step.apply(ctx)
				time.Sleep(time.Hour)
				lastRetried = unmarked404Step.apply(ctx)
			})
			if finished {
				deferred.flush(logger)
			}

			counts, logs := recordedEvents(t, proxy)
			assert.False(t, lastRetried)
			if !finished {
				assert.Empty(t, counts)
				return
			}
			assert.Equal(t, map[string]int64{
				eventUnmarked404DeadlineExceeded: 1,
			}, counts)
			assert.Equal(t, map[string]string{
				"unmarked_404s":    "3",
				"duration_seconds": "3600",
				"deadline_seconds": "3600",
			}, outcomeAttributes(logs[eventUnmarked404DeadlineExceeded]))
		})
	}
}

// A 404 that the rule's check doesn't allow is not retried or counted, so
// nothing is recorded for it, even when the filestream finishes.
func TestTelemetry_NotAllowed_RecordsNothing(t *testing.T) {
	logger, proxy := newTelemetryLogger(t)
	deferred := &deferredTelemetry{}
	ctx := withUnmarked404Retry(
		t.Context(),
		time.Hour,
		func(context.Context) bool { return false },
		logger,
		deferred,
	)

	retry := unmarked404Step.apply(ctx)
	deferred.flush(logger)

	counts, _ := recordedEvents(t, proxy)
	assert.False(t, retry)
	assert.Empty(t, counts)
}

// Each new run of header-less 404s logs a warning, so the local log shows
// when the deadline restarted.
func TestLogs_RestartedStreak_LogsWarningAgain(t *testing.T) {
	var logs bytes.Buffer
	logger := observability.NewCoreLogger(
		slog.New(slog.NewJSONHandler(&logs, nil)),
		analytics.NewTelemetryRecorder(nil, analytics.NewTelemetryContext()),
	)
	ctx := withAllowedUnmarked404Retry(t, time.Hour, logger, &deferredTelemetry{})

	for _, step := range []policyStep{
		unmarked404Step, unmarked404Step,
		marked503Step,
		unmarked404Step, unmarked404Step,
	} {
		step.apply(ctx)
	}

	assert.Equal(t, 1, strings.Count(
		logs.String(), "likely from a load balancer or proxy; retrying"))
	assert.Equal(t, 1, strings.Count(
		logs.String(), "resumed after a different response"))
}

// A request canceled as its response arrives fails with the context's error,
// not the response, so it records no outcome, even for a success or a 404
// from the server.
func TestTelemetry_CanceledRequest_RecordsNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		last policyStep
	}{
		{"success", markedOKStep},
		{"marked 404", marked404Step},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger, proxy := newTelemetryLogger(t)
			deferred := &deferredTelemetry{}
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := withUnmarked404Retry(
				parent,
				time.Hour,
				func(context.Context) bool { return true },
				logger,
				deferred,
			)

			require.True(t, unmarked404Step.apply(ctx))
			cancel()
			retry, err := RetryPolicy(ctx, response(tc.last.status, tc.last.marked), nil)
			deferred.flush(logger)

			counts, _ := recordedEvents(t, proxy)
			assert.False(t, retry)
			assert.ErrorIs(t, err, context.Canceled)
			assert.Empty(t, counts)
		})
	}
}

// End to end through the real retry client: header-less 404s, a 503, then
// success record one recovery, and every row arrives.
func TestTelemetry_EndToEnd_RecordsRecovery(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	logger, proxy := newTelemetryLogger(t)
	opts := defaultOriginOptions()
	opts.logger = logger
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)

	s.then(
		unmarkedNotFound,
		unmarkedNotFound,
		scriptedResponse{http.StatusServiceUnavailable, true},
	)
	logStep(fs, 1)
	fs.FinishWithoutExit()

	counts, logs := recordedEvents(t, proxy)
	assert.ElementsMatch(t, []int64{0, 1}, s.acceptedSteps())
	assert.Equal(t, map[string]int64{
		eventUnmarked404Recovered: 1,
	}, counts)
	assert.Equal(t, "2", logs[eventUnmarked404Recovered].Attributes["unmarked_404s"])
}

// End to end: header-less 404s past the deadline stop uploads, and finishing
// the filestream records the deadline event.
func TestTelemetry_EndToEnd_RecordsDeadlineExceeded(t *testing.T) {
	s := newOriginTestServer(t, unmarkedNotFound)
	logger, proxy := newTelemetryLogger(t)
	opts := defaultOriginOptions()
	opts.deadline = 100 * time.Millisecond
	opts.logger = logger
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)

	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	counts, _ := recordedEvents(t, proxy)
	assert.Equal(t, map[string]int64{
		eventUnmarked404DeadlineExceeded: 1,
	}, counts)
}
