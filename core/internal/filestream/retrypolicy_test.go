package filestream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/pathtree"
	"github.com/wandb/wandb/core/internal/runhistory"
	"github.com/wandb/wandb/core/internal/settings"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// ---------------------------------------------------------------------------
// RetryPolicy unit tests
// ---------------------------------------------------------------------------

func response(status int, marked bool) *http.Response {
	resp := &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("")),
	}
	if marked {
		resp.Header.Set(api.ServerHeader, api.ServerHeaderValue)
	}
	return resp
}

func withRule(t *testing.T, deadline time.Duration) context.Context {
	t.Helper()
	return withAllowedUnmarked404Retry(
		t.Context(),
		deadline,
		observabilitytest.NewTestLogger(t),
		&deferredTelemetry{},
	)
}

// Without the rule, the filestream policy is exactly RetryMostFailures.
func TestRetryPolicy_WithoutRule_SameAsRetryMostFailures(t *testing.T) {
	for _, status := range []int{
		200, 300, 400, 401, 403, 404, 409, 410, 413, 415, 422, 429,
		500, 501, 502, 503, 504,
	} {
		for _, marked := range []bool{false, true} {
			resp := response(status, marked)

			got, gotErr := RetryPolicy(t.Context(), resp, nil)
			want, wantErr := clients.RetryMostFailures(t.Context(), resp, nil)

			assert.Equal(t, want, got, "status %d marked %v", status, marked)
			assert.Equal(t, wantErr, gotErr)
		}
	}
}

// Acceptance test 8: with the rule on, every response other than an unmarked
// 404 is handled as before, including 5xx and 429 retries.
func TestRetryPolicy_WithRule_OtherStatusesUnchanged(t *testing.T) {
	ctx := withRule(t, time.Hour)

	for _, status := range []int{
		200, 300, 400, 401, 403, 409, 410, 413, 415, 422, 429,
		500, 501, 502, 503, 504,
	} {
		for _, marked := range []bool{false, true} {
			resp := response(status, marked)

			got, _ := RetryPolicy(ctx, resp, nil)
			want, _ := clients.RetryMostFailures(ctx, resp, nil)

			assert.Equal(t, want, got, "status %d marked %v", status, marked)
		}
	}

	got, _ := RetryPolicy(ctx, response(404, true), nil)
	assert.False(t, got, "a marked 404 still stops")
}

func TestRetryPolicy_UnmarkedNotFound_RetriesUntilDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := withRule(t, time.Hour)

		first, _ := RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(59 * time.Minute)
		beforeDeadline, _ := RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(time.Minute)
		atDeadline, _ := RetryPolicy(ctx, response(404, false), nil)

		assert.True(t, first)
		assert.True(t, beforeDeadline)
		assert.False(t, atDeadline)
	})
}

// The rule's check, which may query the server's features, runs only when an
// unmarked 404 starts a streak, not on other responses or later 404s in it.
func TestRetryPolicy_ChecksAllowedOnlyAtUnmarkedNotFound(t *testing.T) {
	checks := 0
	ctx := withUnmarked404Retry(
		t.Context(),
		time.Hour,
		func(context.Context) bool { checks++; return true },
		observabilitytest.NewTestLogger(t),
		&deferredTelemetry{},
	)

	for _, resp := range []*http.Response{
		response(200, true),
		response(503, false),
		response(404, true),
	} {
		_, _ = RetryPolicy(ctx, resp, nil)
	}
	require.Zero(t, checks, "no unmarked 404 yet")

	first, _ := RetryPolicy(ctx, response(404, false), nil)
	second, _ := RetryPolicy(ctx, response(404, false), nil)

	assert.True(t, first)
	assert.True(t, second)
	assert.Equal(t, 1, checks, "checked once for the streak")
}

// If the check says no, an unmarked 404 is handled as before and stops.
func TestRetryPolicy_NotAllowed_SameAsRetryMostFailures(t *testing.T) {
	ctx := withUnmarked404Retry(
		t.Context(),
		time.Hour,
		func(context.Context) bool { return false },
		observabilitytest.NewTestLogger(t),
		&deferredTelemetry{},
	)
	resp := response(404, false)

	got, gotErr := RetryPolicy(ctx, resp, nil)
	want, wantErr := clients.RetryMostFailures(t.Context(), resp, nil)

	assert.False(t, got)
	assert.Equal(t, want, got)
	assert.Equal(t, wantErr, gotErr)
}

// The deadline includes the time the check takes, like a features query.
func TestRetryPolicy_DeadlineIncludesCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := withUnmarked404Retry(
			t.Context(),
			time.Hour,
			func(context.Context) bool {
				time.Sleep(30 * time.Minute)
				return true
			},
			observabilitytest.NewTestLogger(t),
			&deferredTelemetry{},
		)

		first, _ := RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(30 * time.Minute)
		atDeadline, _ := RetryPolicy(ctx, response(404, false), nil)

		assert.True(t, first)
		assert.False(t, atDeadline)
	})
}

// The check ends by the deadline, so a features query that doesn't finish
// can't keep the request past it.
func TestRetryPolicy_CheckEndsAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := withUnmarked404Retry(
			t.Context(),
			time.Hour,
			func(ctx context.Context) bool { <-ctx.Done(); return true },
			observabilitytest.NewTestLogger(t),
			&deferredTelemetry{},
		)

		start := time.Now()
		got, _ := RetryPolicy(ctx, response(404, false), nil)

		assert.Equal(t, time.Hour, time.Since(start))
		assert.False(t, got, "a streak that reached its deadline stops")
	})
}

func TestRetryPolicy_MarkedNotFoundStopsStreak(t *testing.T) {
	ctx := withRule(t, time.Hour)

	unmarked, _ := RetryPolicy(ctx, response(404, false), nil)
	marked, _ := RetryPolicy(ctx, response(404, true), nil)

	assert.True(t, unmarked)
	assert.False(t, marked)
}

// The deadline counts only an unbroken run of unmarked 404s. Time spent on
// other retried failures, like 503s, keeps their own budget.
func TestRetryPolicy_OtherResponseRestartsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := withRule(t, time.Hour)

		_, _ = RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(50 * time.Minute)
		retried503, _ := RetryPolicy(ctx, response(503, false), nil)
		time.Sleep(20 * time.Minute)
		afterGap, _ := RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(59 * time.Minute)
		stillWithin, _ := RetryPolicy(ctx, response(404, false), nil)
		time.Sleep(time.Minute)
		past, _ := RetryPolicy(ctx, response(404, false), nil)

		assert.True(t, retried503)
		assert.True(t, afterGap)
		assert.True(t, stillWithin)
		assert.False(t, past)
	})
}

func TestRetryPolicy_CancelledContextStops(t *testing.T) {
	ctx, cancel := context.WithCancel(withRule(t, time.Hour))
	cancel()

	retry, err := RetryPolicy(ctx, response(404, false), nil)

	assert.False(t, retry)
	assert.ErrorIs(t, err, context.Canceled)
}

// Backoff caps the wait only right after an unmarked 404, and only at the
// time left before the deadline. Other waits, like Retry-After on a 503,
// are unchanged.
func TestBackoff_CapsWaitAfterUnmarkedNotFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := withRule(t, time.Hour)
		withRetryAfter := func(
			ctx context.Context,
			status int,
			marked bool,
		) *http.Response {
			resp := response(status, marked)
			resp.Header.Set("Retry-After", "7200")
			resp.Request, _ = http.NewRequestWithContext(
				ctx, http.MethodPost, "http://test/", http.NoBody)
			return resp
		}
		backoff := func(resp *http.Response) time.Duration {
			return Backoff(time.Second, time.Minute, 0, resp)
		}

		notFound := withRetryAfter(ctx, 404, false)
		_, _ = RetryPolicy(ctx, notFound, nil)
		time.Sleep(45 * time.Minute)
		afterNotFound := backoff(notFound)

		unavailable := withRetryAfter(ctx, 503, false)
		_, _ = RetryPolicy(ctx, unavailable, nil)
		afterUnavailable := backoff(unavailable)

		withoutRule := backoff(withRetryAfter(t.Context(), 404, false))

		assert.Equal(t, 15*time.Minute, afterNotFound)
		assert.Equal(t, 2*time.Hour, afterUnavailable)
		assert.Equal(t, 2*time.Hour, withoutRule)
	})
}

// ---------------------------------------------------------------------------
// End-to-end acceptance tests
// ---------------------------------------------------------------------------

type scriptedResponse struct {
	status int
	marked bool
}

var (
	markedOK         = scriptedResponse{http.StatusOK, true}
	unmarkedOK       = scriptedResponse{http.StatusOK, false}
	markedNotFound   = scriptedResponse{http.StatusNotFound, true}
	unmarkedNotFound = scriptedResponse{http.StatusNotFound, false}
)

// originTestServer is a filestream endpoint that replies from a script.
type originTestServer struct {
	mu sync.Mutex

	// script is the responses to give, in order.
	script []scriptedResponse

	// fallback is the response once the script is used up.
	fallback scriptedResponse

	// served is the status of every response given.
	served []int

	// steps is the _step of every history row accepted with a 2xx.
	steps []int64

	// retryAfter is the Retry-After header for every response, if not empty.
	retryAfter string

	server *httptest.Server
}

func newOriginTestServer(t *testing.T, fallback scriptedResponse) *originTestServer {
	t.Helper()

	s := &originTestServer{fallback: fallback}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

func (s *originTestServer) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var request FileStreamRequestJSON
	_ = json.Unmarshal(body, &request)

	s.mu.Lock()
	next := s.fallback
	if len(s.script) > 0 {
		next, s.script = s.script[0], s.script[1:]
	}
	s.served = append(s.served, next.status)
	if next.status/100 == 2 {
		for _, line := range request.Files[HistoryFileName].Content {
			var row struct {
				Step int64 `json:"_step"`
			}
			_ = json.Unmarshal([]byte(line), &row)
			s.steps = append(s.steps, row.Step)
		}
	}
	retryAfter := s.retryAfter
	s.mu.Unlock()

	if next.marked {
		w.Header().Set(api.ServerHeader, api.ServerHeaderValue)
	}
	if retryAfter != "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	w.WriteHeader(next.status)
	if next.status/100 == 2 {
		_, _ = w.Write([]byte("{}"))
	}
}

// setRetryAfter sets the Retry-After header for every later response.
func (s *originTestServer) setRetryAfter(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryAfter = value
}

// then appends responses to the script.
func (s *originTestServer) then(responses ...scriptedResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.script = append(s.script, responses...)
}

// count returns how many responses with the status were served.
func (s *originTestServer) count(status int) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := 0
	for _, served := range s.served {
		if served == status {
			n++
		}
	}
	return n
}

func (s *originTestServer) acceptedSteps() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int64(nil), s.steps...)
}

// featuresTestServer is a GraphQL endpoint that serves the server features
// with the response-origin header, or fails without it, like a load balancer
// would during an outage.
type featuresTestServer struct {
	mu sync.Mutex

	// failStatus, if nonzero, is the status it fails with.
	failStatus int

	// failFirst, if nonzero, is the status the first request fails with,
	// in place of failStatus.
	failFirst int

	requests int

	server *httptest.Server
}

func newFeaturesTestServer(t *testing.T) *featuresTestServer {
	t.Helper()

	s := &featuresTestServer{}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

func (s *featuresTestServer) handle(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.requests++
	failStatus := s.failStatus
	if s.requests == 1 && s.failFirst != 0 {
		failStatus = s.failFirst
	}
	s.mu.Unlock()

	if failStatus != 0 {
		w.WriteHeader(failStatus)
		return
	}

	w.Header().Set(api.ServerHeader, api.ServerHeaderValue)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"data": {"serverInfo": {"features": [` +
		`{"name": "RESPONSE_ORIGIN_HEADER", "isEnabled": true}]}}}`))
}

// setFailStatus makes later requests fail with the status, or succeed if it
// is zero.
func (s *featuresTestServer) setFailStatus(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failStatus = status
}

// failStartupLoad makes the feature load that filestream makes when it
// starts fail at once, so that the features stay uncached.
//
// Filestream loads the features at start to check for summary deltas, and
// Start waits for that load. A 404 fails it without retries, whereas a
// retried failure would hold Start for summaryDeltaQueryTimeout.
//
// It must be called before the filestream starts.
func (s *featuresTestServer) failStartupLoad() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failFirst = http.StatusNotFound
}

func (s *featuresTestServer) requestCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// provider returns a feature provider for this server with nothing cached.
func (s *featuresTestServer) provider(
	t *testing.T,
) *featurechecker.FeatureProvider {
	t.Helper()
	return s.providerWithClient(t, api.ClientOptions{
		RetryPolicy: clients.RetryMostFailures,
	})
}

// providerRetryingHourly is like provider, but its GraphQL client waits an
// hour before retrying a failure. A load that fails once then holds the
// provider's lock until its context ends.
func (s *featuresTestServer) providerRetryingHourly(
	t *testing.T,
) *featurechecker.FeatureProvider {
	t.Helper()
	return s.providerWithClient(t, api.ClientOptions{
		RetryPolicy:  clients.RetryMostFailures,
		RetryMax:     10,
		RetryWaitMin: time.Hour,
		RetryWaitMax: time.Hour,
	})
}

func (s *featuresTestServer) providerWithClient(
	t *testing.T,
	opts api.ClientOptions,
) *featurechecker.FeatureProvider {
	t.Helper()

	httpClient := api.NewClient(opts)
	gqlClient := graphql.NewClient(
		s.server.URL+"/graphql",
		api.AsStandardClient(httpClient),
	)
	return featurechecker.New(gqlClient, observabilitytest.NewTestLogger(t))
}

type originTestOptions struct {
	// featureOn is whether the server lists RESPONSE_ORIGIN_HEADER as on.
	//
	// It is ignored if featureProvider is set.
	featureOn bool

	// featureProvider replaces the preloaded feature provider if set.
	featureProvider *featurechecker.FeatureProvider

	// featurePrefetchTimeout replaces the feature prefetch timeout if set.
	featurePrefetchTimeout time.Duration

	// featurePrefetchCooldown replaces the cooldown after a failed feature
	// prefetch if set.
	featurePrefetchCooldown time.Duration

	// featureLookupTimeout replaces the timeout of the feature lookup on a
	// header-less 404 if set.
	featureLookupTimeout time.Duration

	// deadline is the unmarked-404 deadline.
	deadline time.Duration

	// retryWait is the wait between retries.
	retryWait time.Duration

	// retryPolicy replaces RetryPolicy if set.
	retryPolicy func(context.Context, *http.Response, error) (bool, error)

	// logger is the filestream's logger, or nil for a test logger.
	logger *observability.CoreLogger
}

// startOriginTestFileStream starts a filestream that talks to the server
// through the same retry policy as real runs.
func startOriginTestFileStream(
	t *testing.T,
	ctx context.Context,
	s *originTestServer,
	opts originTestOptions,
) (*fileStream, *observability.Printer) {
	t.Helper()

	baseURL, err := url.Parse(s.server.URL)
	require.NoError(t, err)

	retryPolicy := opts.retryPolicy
	if retryPolicy == nil {
		retryPolicy = RetryPolicy
	}

	client := api.NewClient(api.ClientOptions{
		RetryPolicy:     retryPolicy,
		Backoff:         Backoff,
		RetryMax:        10000,
		RetryWaitMin:    opts.retryWait,
		RetryWaitMax:    opts.retryWait,
		NonRetryTimeout: 10 * time.Second,
	})

	featureProvider := opts.featureProvider
	if featureProvider == nil {
		features := map[spb.ServerFeature]bool{}
		if opts.featureOn {
			features[spb.ServerFeature_RESPONSE_ORIGIN_HEADER] = true
		}
		featureProvider = featurechecker.NewPreloaded(features)
	}

	logger := opts.logger
	if logger == nil {
		logger = observabilitytest.NewTestLogger(t)
	}

	printer := observability.NewPrinter(10)
	factory := &FileStreamFactory{
		BaseURL:         baseURL,
		FeatureProvider: featureProvider,
		Logger:          logger,
		Printer:         printer,
		// Gzip is off by default in the Python SDK. Keeping it off here
		// also keeps the gzip feature check from loading features.
		Settings: settings.From(&spb.Settings{
			XFileStreamNoGzip: wrapperspb.Bool(true),
		}),
	}

	fs := factory.New(
		client,
		ctx,
		time.Hour, // no heartbeats during the test
		rate.NewLimiter(rate.Inf, 1),
	).(*fileStream)
	fs.unmarked404RetryDeadline = opts.deadline
	if opts.featurePrefetchTimeout > 0 {
		fs.featurePrefetchTimeout = opts.featurePrefetchTimeout
	}
	if opts.featurePrefetchCooldown > 0 {
		fs.featurePrefetchCooldown = opts.featurePrefetchCooldown
	}
	if opts.featureLookupTimeout > 0 {
		fs.featureLookupTimeout = opts.featureLookupTimeout
	}
	fs.Start("entity", "project", "run", "", nil)

	return fs, printer
}

func logStep(fs *fileStream, step int64) {
	row := runhistory.New()
	row.SetInt(pathtree.PathOf("_step"), step)
	fs.StreamUpdate(&HistoryUpdate{Row: row})
}

// startWithMarkedSuccess starts a filestream and waits until its first
// request succeeds, so that it has seen the server's header.
func startWithMarkedSuccess(
	t *testing.T,
	ctx context.Context,
	s *originTestServer,
	opts originTestOptions,
) (*fileStream, *observability.Printer) {
	t.Helper()

	s.then(markedOK)
	fs, printer := startOriginTestFileStream(t, ctx, s, opts)
	logStep(fs, 0)
	require.Eventually(t,
		func() bool { return len(s.acceptedSteps()) == 1 },
		5*time.Second, time.Millisecond)

	return fs, printer
}

func defaultOriginOptions() originTestOptions {
	return originTestOptions{
		featureOn: true,
		deadline:  time.Hour,
		retryWait: time.Millisecond,
	}
}

func requireDead(t *testing.T, fs *fileStream) {
	t.Helper()
	require.Eventually(t, fs.isDead, 5*time.Second, time.Millisecond)
}

// Acceptance test 1: header-less 404s, then a success: uploads resume, every
// history row arrives, and one recovery is recorded.
func TestResponseOrigin_UnmarkedNotFoundThenSuccess_Resumes(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	logger, proxy := newTelemetryLogger(t)
	opts := defaultOriginOptions()
	opts.logger = logger
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)

	s.then(unmarkedNotFound, unmarkedNotFound, unmarkedNotFound)
	for step := int64(1); step < 10; step++ {
		logStep(fs, step)
	}
	fs.FinishWithoutExit()

	counts, logs := recordedEvents(t, proxy)
	assert.False(t, fs.isDead())
	assert.Equal(t, 3, s.count(http.StatusNotFound))
	assert.ElementsMatch(t,
		[]int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
		s.acceptedSteps())
	assert.Equal(t, map[string]int64{eventUnmarked404Recovered: 1}, counts)
	assert.Equal(t, "3",
		logs[eventUnmarked404Recovered].Attributes["unmarked_404s"])
}

// Acceptance test 2: a marked 404 stops uploads at once.
func TestResponseOrigin_MarkedNotFound_StopsAtOnce(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	fs, printer := startWithMarkedSuccess(t, t.Context(), s, defaultOriginOptions())

	s.then(markedNotFound)
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.Equal(t, 1, s.count(http.StatusNotFound))
	assert.Equal(t, []int64{0}, s.acceptedSteps())
	assertFatalErrorPrinted(t, printer)
}

// Acceptance test 3: header-less 404s past the deadline: retries stop, the
// SDK reports the failure, and finishing the filestream records the deadline
// event. Unsent data stays in the run's .wandb file, which the filestream
// never deletes.
func TestResponseOrigin_UnmarkedNotFoundPastDeadline_Stops(t *testing.T) {
	s := newOriginTestServer(t, unmarkedNotFound)
	logger, proxy := newTelemetryLogger(t)
	opts := defaultOriginOptions()
	opts.deadline = 100 * time.Millisecond
	opts.logger = logger
	fs, printer := startWithMarkedSuccess(t, t.Context(), s, opts)

	start := time.Now()
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	counts, _ := recordedEvents(t, proxy)
	assert.GreaterOrEqual(t, time.Since(start), opts.deadline)
	assert.Greater(t, s.count(http.StatusNotFound), 1)
	assert.Equal(t, []int64{0}, s.acceptedSteps())
	assertFatalErrorPrinted(t, printer)
	assert.Equal(t, map[string]int64{eventUnmarked404DeadlineExceeded: 1}, counts)
}

// A Retry-After longer than the time left doesn't keep a request waiting
// past the deadline: the next attempt comes at the deadline, and another
// header-less 404 then stops uploads.
func TestResponseOrigin_LongRetryAfter_StopsAtDeadline(t *testing.T) {
	s := newOriginTestServer(t, unmarkedNotFound)
	opts := defaultOriginOptions()
	opts.deadline = 200 * time.Millisecond
	fs, printer := startWithMarkedSuccess(t, t.Context(), s, opts)

	s.setRetryAfter("3600")
	start := time.Now()
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.GreaterOrEqual(t, time.Since(start), opts.deadline)
	assert.Equal(t, 2, s.count(http.StatusNotFound))
	assert.Equal(t, []int64{0}, s.acceptedSteps())
	assertFatalErrorPrinted(t, printer)
}

// Acceptance test 4: shutdown or cancellation during the retry wait ends it.
func TestResponseOrigin_CancelDuringRetryWait_EndsWait(t *testing.T) {
	s := newOriginTestServer(t, unmarkedNotFound)
	ctx, cancel := context.WithCancel(t.Context())
	opts := defaultOriginOptions()
	opts.retryWait = time.Hour // the only way out is cancellation

	// Signal once the client has the 404 and decided to retry it, so that
	// the cancellation below lands in the retry wait, not in the request.
	retrying := make(chan struct{}, 1)
	opts.retryPolicy = func(
		ctx context.Context,
		resp *http.Response,
		err error,
	) (bool, error) {
		retry, err := RetryPolicy(ctx, resp, err)
		if retry && resp != nil && resp.StatusCode == http.StatusNotFound {
			select {
			case retrying <- struct{}{}:
			default:
			}
		}
		return retry, err
	}
	fs, _ := startWithMarkedSuccess(t, ctx, s, opts)

	logStep(fs, 1)
	select {
	case <-retrying:
	case <-time.After(5 * time.Second):
		t.Fatal("filestream did not retry the 404")
	}
	cancel()

	finished := make(chan struct{})
	go func() {
		fs.FinishWithoutExit()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("filestream did not stop after cancellation")
	}
	assert.Equal(t, 1, s.count(http.StatusNotFound))
}

// Acceptance test 5: mixed releases (marked success, header-less 404, marked
// 404): retries stop at the marked 404.
func TestResponseOrigin_MixedReleases_StopAtMarkedNotFound(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, defaultOriginOptions())

	s.then(unmarkedNotFound, unmarkedNotFound, markedNotFound)
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.Equal(t, 3, s.count(http.StatusNotFound))
	assert.Equal(t, []int64{0}, s.acceptedSteps())
}

// Acceptance test 6: a proxy strips the header everywhere: today's behavior.
func TestResponseOrigin_HeaderStripped_StopsOnNotFound(t *testing.T) {
	s := newOriginTestServer(t, unmarkedOK)
	s.then(unmarkedOK)
	fs, _ := startOriginTestFileStream(t, t.Context(), s, defaultOriginOptions())
	logStep(fs, 0)
	require.Eventually(t,
		func() bool { return len(s.acceptedSteps()) == 1 },
		5*time.Second, time.Millisecond)

	s.then(unmarkedNotFound)
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.Equal(t, 1, s.count(http.StatusNotFound))
}

// Acceptance test 7: an old server without the feature: today's behavior.
func TestResponseOrigin_FeatureOff_StopsOnNotFound(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	opts := defaultOriginOptions()
	opts.featureOn = false
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)

	s.then(unmarkedNotFound)
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.Equal(t, 1, s.count(http.StatusNotFound))
}

// With nothing cached, the first marked upload loads the server features.
// A later outage that also returns header-less 404s for GraphQL is then
// still retried, because the retry rule doesn't need GraphQL to decide.
func TestResponseOrigin_FeaturesLoadedBeforeOutage(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.failStartupLoad()
	opts := defaultOriginOptions()
	opts.featureProvider = features.provider(t)
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		fs.featuresCached.Load,
		5*time.Second, time.Millisecond)
	require.Equal(t, 2, features.requestCount(), "startup and the prefetch")

	features.setFailStatus(http.StatusNotFound)
	s.then(unmarkedNotFound, unmarkedNotFound, unmarkedNotFound)
	for step := int64(1); step < 10; step++ {
		logStep(fs, step)
	}
	fs.FinishWithoutExit()

	assert.False(t, fs.isDead())
	assert.Equal(t, 2, features.requestCount(), "no GraphQL in the outage")
	assert.Equal(t, 3, s.count(http.StatusNotFound))
	assert.ElementsMatch(t,
		[]int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
		s.acceptedSteps())
}

// When the startup feature load succeeds, the features are cached before the
// first upload, and nothing queries GraphQL again. A later outage is still
// retried.
func TestResponseOrigin_FeaturesLoadedAtStart(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	opts := defaultOriginOptions()
	opts.featureProvider = features.provider(t)
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Equal(t, 1, features.requestCount(), "the startup load")

	features.setFailStatus(http.StatusNotFound)
	s.then(unmarkedNotFound, unmarkedNotFound, unmarkedNotFound)
	for step := int64(1); step < 10; step++ {
		logStep(fs, step)
	}
	fs.FinishWithoutExit()

	assert.False(t, fs.isDead())
	assert.Equal(t, 1, features.requestCount(), "only the startup load")
	assert.Equal(t, 3, s.count(http.StatusNotFound))
	assert.ElementsMatch(t,
		[]int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
		s.acceptedSteps())
}

// The feature prefetch gives up after its timeout. Loading holds the feature
// provider's lock through GraphQL retry waits, so a prefetch that never gave
// up would keep other lookups, like the console log format check, waiting
// until its next attempt, even after GraphQL recovered.
func TestResponseOrigin_FeaturePrefetchGivesUp(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.failStartupLoad()
	features.setFailStatus(http.StatusServiceUnavailable)
	provider := features.providerRetryingHourly(t)
	opts := defaultOriginOptions()
	opts.featureProvider = provider
	opts.featurePrefetchTimeout = 100 * time.Millisecond
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		func() bool { return features.requestCount() == 2 },
		5*time.Second, time.Millisecond)

	// GraphQL recovers while the prefetch waits to retry.
	features.setFailStatus(0)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	enabled := provider.Enabled(ctx, spb.ServerFeature_RESPONSE_ORIGIN_HEADER)
	fs.FinishWithoutExit()

	assert.True(t, enabled, "loaded once the prefetch gave up")
	assert.Equal(t, 3, features.requestCount(), "startup, prefetch, then the lookup above")
}

// A prefetch that gives up is started again by a later marked upload, so a
// GraphQL failure at the first one doesn't leave the features uncached. A
// later outage that also returns header-less 404s for GraphQL is then still
// retried.
func TestResponseOrigin_FailedPrefetchRetriedOnNextSuccess(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.failStartupLoad()
	features.setFailStatus(http.StatusServiceUnavailable)
	opts := defaultOriginOptions()
	opts.featureProvider = features.providerRetryingHourly(t)
	opts.featurePrefetchTimeout = 100 * time.Millisecond
	opts.featurePrefetchCooldown = time.Nanosecond
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		func() bool {
			return features.requestCount() == 2 && !fs.prefetching.Load()
		},
		5*time.Second, time.Millisecond)

	features.setFailStatus(0)
	logStep(fs, 1)
	require.Eventually(t,
		fs.featuresCached.Load,
		5*time.Second, time.Millisecond)

	features.setFailStatus(http.StatusNotFound)
	s.then(unmarkedNotFound, unmarkedNotFound, unmarkedNotFound)
	for step := int64(2); step < 10; step++ {
		logStep(fs, step)
	}
	fs.FinishWithoutExit()

	assert.False(t, fs.isDead())
	assert.Equal(t, 3, features.requestCount(), "startup and two prefetches")
	assert.Equal(t, 3, s.count(http.StatusNotFound))
	assert.ElementsMatch(t,
		[]int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
		s.acceptedSteps())
}

// After a failed prefetch, marked uploads don't start another until the
// cooldown passes, so a GraphQL failure that uploads don't share doesn't get
// a features query after every upload.
func TestResponseOrigin_FailedPrefetchWaitsForCooldown(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.setFailStatus(http.StatusNotFound)
	opts := defaultOriginOptions()
	opts.featureProvider = features.provider(t)
	opts.featurePrefetchCooldown = time.Hour
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		func() bool {
			return features.requestCount() == 2 && !fs.prefetching.Load()
		},
		5*time.Second, time.Millisecond)

	for step := int64(1); step < 5; step++ {
		logStep(fs, step)
		require.Eventually(t,
			func() bool { return len(s.acceptedSteps()) == int(step)+1 },
			5*time.Second, time.Millisecond)
	}
	fs.FinishWithoutExit()

	assert.Equal(t, 2, features.requestCount(),
		"startup and one prefetch, none in the cooldown")
	assert.False(t, fs.featuresCached.Load())
}

// The feature lookup on a header-less 404 ends at the deadline, even in a
// GraphQL retry wait, and uploads then stop instead of waiting for it.
func TestResponseOrigin_FeatureLookupEndsAtDeadline(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.failStartupLoad()
	features.setFailStatus(http.StatusServiceUnavailable)
	opts := defaultOriginOptions()
	opts.featureProvider = features.providerRetryingHourly(t)
	opts.featurePrefetchTimeout = 100 * time.Millisecond
	opts.deadline = 200 * time.Millisecond
	fs, printer := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		func() bool {
			return features.requestCount() == 2 && !fs.prefetching.Load()
		},
		5*time.Second, time.Millisecond)

	s.then(unmarkedNotFound)
	start := time.Now()
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.GreaterOrEqual(t, time.Since(start), opts.deadline)
	assert.Equal(t, 3, features.requestCount(), "the lookup queried GraphQL")
	assert.Equal(t, 1, s.count(http.StatusNotFound))
	assert.Equal(t, []int64{0}, s.acceptedSteps())
	assertFatalErrorPrinted(t, printer)
}

// The feature lookup on a header-less 404 also gives up after its own
// timeout, well before a long deadline. Otherwise GraphQL retries could hold
// the request for their whole retry sequence.
func TestResponseOrigin_FeatureLookupTimesOut(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	features := newFeaturesTestServer(t)
	features.failStartupLoad()
	features.setFailStatus(http.StatusServiceUnavailable)
	opts := defaultOriginOptions()
	opts.featureProvider = features.providerRetryingHourly(t)
	opts.featurePrefetchTimeout = 100 * time.Millisecond
	opts.featureLookupTimeout = 200 * time.Millisecond
	fs, printer := startWithMarkedSuccess(t, t.Context(), s, opts)
	require.Eventually(t,
		func() bool {
			return features.requestCount() == 2 && !fs.prefetching.Load()
		},
		5*time.Second, time.Millisecond)

	s.then(unmarkedNotFound)
	start := time.Now()
	logStep(fs, 1)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, opts.featureLookupTimeout)
	assert.Less(t, elapsed, opts.deadline)
	assert.Equal(t, 3, features.requestCount(), "the lookup queried GraphQL")
	assert.Equal(t, 1, s.count(http.StatusNotFound))
	assert.Equal(t, []int64{0}, s.acceptedSteps())
	assertFatalErrorPrinted(t, printer)
}

// A run whose first request gets a header-less 404 has never seen the header,
// so it stops as before.
func TestResponseOrigin_NoSuccessYet_StopsOnNotFound(t *testing.T) {
	s := newOriginTestServer(t, unmarkedNotFound)
	fs, _ := startOriginTestFileStream(t, t.Context(), s, defaultOriginOptions())

	logStep(fs, 0)
	requireDead(t, fs)
	fs.FinishWithoutExit()

	assert.Equal(t, 1, s.count(http.StatusNotFound))
}

// Acceptance test 8 (end to end): 5xx retries are unchanged with the rule on.
func TestResponseOrigin_ServerErrorsStillRetried(t *testing.T) {
	s := newOriginTestServer(t, markedOK)
	fs, _ := startWithMarkedSuccess(t, t.Context(), s, defaultOriginOptions())

	s.then(
		scriptedResponse{http.StatusServiceUnavailable, false},
		scriptedResponse{http.StatusBadGateway, true},
		scriptedResponse{http.StatusTooManyRequests, true},
	)
	logStep(fs, 1)
	fs.FinishWithoutExit()

	assert.False(t, fs.isDead())
	assert.ElementsMatch(t, []int64{0, 1}, s.acceptedSteps())
}

func assertFatalErrorPrinted(t *testing.T, printer *observability.Printer) {
	t.Helper()

	var contents []string
	for _, msg := range printer.Read() {
		contents = append(contents, msg.Content)
	}
	assert.Contains(t,
		strings.Join(contents, "\n"),
		"Fatal error while uploading data")
}
