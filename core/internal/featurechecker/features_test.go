package featurechecker_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/analyticstest"
	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/gqlmock"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

func stubServerFeaturesQuery(mockGQL *gqlmock.MockClient) {
	mockGQL.StubMatchOnce(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		`{
			"serverInfo": {
				"features": [
					{
						"name": "CLIENT_IDS",
						"isEnabled": true
					},
					{
						"name": "ARTIFACT_TAGS",
						"isEnabled": false
					}
				]
			}
		}`,
	)
}

func TestEnabled(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	stubServerFeaturesQuery(mockGQL)
	featureProvider := featurechecker.New(
		mockGQL,
		observabilitytest.NewTestLogger(t),
	)

	clientIDs := featureProvider.Enabled(
		t.Context(), spb.ServerFeature_CLIENT_IDS)
	artifactTags := featureProvider.Enabled(
		t.Context(), spb.ServerFeature_ARTIFACT_TAGS)
	largeFilenames := featureProvider.Enabled(
		t.Context(), spb.ServerFeature_LARGE_FILENAMES)

	assert.True(t, clientIDs)       // explicitly enabled
	assert.False(t, artifactTags)   // explicitly disabled
	assert.False(t, largeFilenames) // not in response
}

func TestFilestreamProtoFeature(t *testing.T) {
	for _, tc := range []struct {
		name     string
		features string
		enabled  bool
	}{
		{"enabled", `{"name":"FILESTREAM_PROTO_V1","isEnabled":true},`, true},
		{"disabled", `{"name":"FILESTREAM_PROTO_V1","isEnabled":false},`, false},
		{"absent", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockGQL := gqlmock.NewMockClient()
			mockGQL.StubMatchOnce(
				gqlmock.WithOpName("ServerFeaturesQuery"),
				`{"serverInfo":{"features":[`+tc.features+`{"name":"UNKNOWN_FEATURE","isEnabled":true}]}}`,
			)
			provider := featurechecker.New(mockGQL, observabilitytest.NewTestLogger(t))

			for range 2 {
				enabled := provider.Enabled(t.Context(), spb.ServerFeature_FILESTREAM_PROTO_V1)
				assert.Equal(t, tc.enabled, enabled)
			}
			assert.Len(t, mockGQL.AllRequests(), 1)
		})
	}
}

func TestCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx1, cancel1 := context.WithCancel(t.Context())
		mockGQL := gqlmock.NewMockClient()
		featureProvider := featurechecker.New(
			mockGQL,
			observabilitytest.NewTestLogger(t),
		)

		// Hang on the first request.
		mockGQL.StubAnyHang()
		go featureProvider.Enabled(ctx1, spb.ServerFeature_CLIENT_IDS)
		synctest.Wait()

		// Make the second request, which will block while the first is hanging.
		stubServerFeaturesQuery(mockGQL) // succeed on second request
		result2 := make(chan bool)
		go func() {
			result2 <- featureProvider.Enabled(t.Context(), spb.ServerFeature_CLIENT_IDS)
		}()
		synctest.Wait()

		// Cancel the first request's context.
		cancel1()

		// Second request should make a GraphQL query with its own context.
		assert.True(t, <-result2)
	})
}

func TestNilClient(t *testing.T) {
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	featureProvider := featurechecker.New(nil, logger)

	enabled := featureProvider.Enabled(t.Context(), spb.ServerFeature_CLIENT_IDS)

	assert.False(t, enabled)
	assert.Contains(t, logs.String(), "GraphQL client is nil, skipping")
}

func TestError(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchWithError(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		fmt.Errorf("GraphQL Error: Internal Server Error"),
	)
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	featureProvider := featurechecker.New(mockGQL, logger)

	enabled := featureProvider.Enabled(t.Context(), spb.ServerFeature_CLIENT_IDS)

	assert.False(t, enabled)
	assert.Contains(t, logs.String(), "GraphQL Error: Internal Server Error")
}

func TestInvalidResponse_NilServerInfo(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubAnyOnce(`{}`)
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	featureProvider := featurechecker.New(mockGQL, logger)

	enabled := featureProvider.Enabled(t.Context(), spb.ServerFeature_CLIENT_IDS)

	assert.False(t, enabled)
	assert.Contains(t, logs.String(), "response serverInfo nil")
}

func TestInvalidResponse_NilFeature(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubAnyOnce(`{ "serverInfo": { "features": [ null ] } }`)
	logger, logs := observabilitytest.NewRecordingTestLogger(t)
	featureProvider := featurechecker.New(mockGQL, logger)

	enabled := featureProvider.Enabled(t.Context(), spb.ServerFeature_CLIENT_IDS)

	assert.False(t, enabled)
	assert.Contains(t, logs.String(), "nil feature in response")
}

func TestLoad_CachesFeatures(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	stubServerFeaturesQuery(mockGQL)
	featureProvider := featurechecker.New(
		mockGQL,
		observabilitytest.NewTestLogger(t),
	)

	loaded := featureProvider.Load(t.Context())
	clientIDs := featureProvider.Enabled(
		t.Context(), spb.ServerFeature_CLIENT_IDS)

	assert.True(t, loaded)
	assert.True(t, clientIDs)
	assert.Len(t, mockGQL.AllRequests(), 1, "Enabled used the cache")
}

func TestLoad_AfterError_LoadsAgain(t *testing.T) {
	mockGQL := gqlmock.NewMockClient()
	mockGQL.StubMatchWithError(
		gqlmock.WithOpName("ServerFeaturesQuery"),
		fmt.Errorf("GraphQL Error: Internal Server Error"),
	)
	featureProvider := featurechecker.New(
		mockGQL,
		observabilitytest.NewTestLogger(t),
	)

	failed := featureProvider.Load(t.Context())
	stubServerFeaturesQuery(mockGQL)
	loaded := featureProvider.Load(t.Context())

	assert.False(t, failed)
	assert.True(t, loaded)
}

// newHTTPFeatureProvider returns a FeatureProvider that loads features over
// HTTP from a server returning the given features list.
//
// If marked, the server sets the response-origin header on its response.
// The provider's telemetry goes to proxy.
func newHTTPFeatureProvider(
	t *testing.T,
	featuresJSON string,
	marked bool,
	proxy *analyticstest.OpenTelemetryProxyTest,
) *featurechecker.FeatureProvider {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if marked {
				w.Header().Set(api.ServerHeader, api.ServerHeaderValue)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w,
				`{"data": {"serverInfo": {"features": %s}}}`,
				featuresJSON)
		}))
	t.Cleanup(server.Close)

	httpClient := api.NewClient(api.ClientOptions{
		RetryPolicy: clients.CheckRetry,
	})
	gqlClient := graphql.NewClient(
		server.URL+"/graphql",
		api.AsStandardClient(httpClient),
	)

	logger := observability.NewCoreLogger(
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		analytics.NewTelemetryRecorder(
			proxy.OpenTelemetryProxy,
			analytics.NewTelemetryContext(),
		),
	)
	return featurechecker.New(gqlClient, logger)
}

func TestResponseOriginHeader(t *testing.T) {
	const enabled = `[
		{"name": "RESPONSE_ORIGIN_HEADER", "isEnabled": true},
		{"name": "FILESTREAM_GZIP", "isEnabled": true}
	]`
	const disabled = `[
		{"name": "RESPONSE_ORIGIN_HEADER", "isEnabled": false},
		{"name": "FILESTREAM_GZIP", "isEnabled": true}
	]`
	const notListed = `[
		{"name": "FILESTREAM_GZIP", "isEnabled": true}
	]`
	// A null entry stops reading the list but keeps the features before it.
	const cutShort = `[
		{"name": "FILESTREAM_GZIP", "isEnabled": true},
		{"name": "RESPONSE_ORIGIN_HEADER", "isEnabled": true},
		null
	]`

	// reported means the unverified header is recorded as telemetry, which
	// counts clients behind something, like a proxy, that strips it.
	testCases := []struct {
		name     string
		features string
		marked   bool
		want     bool
		reported bool
	}{
		{"enabled and marked", enabled, true, true, false},
		{"enabled but response unmarked", enabled, false, false, true},
		{"turned off by the server's gate", disabled, true, false, false},
		{"old server without the feature", notListed, true, false, false},
		{"old server, unmarked", notListed, false, false, false},
		{"list cut short, marked", cutShort, true, true, false},
		{"list cut short, unmarked", cutShort, false, false, true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			proxy := analyticstest.NewOpenTelemetryProxyTest(t)
			fp := newHTTPFeatureProvider(t, tc.features, tc.marked, proxy)

			got := fp.Enabled(
				t.Context(), spb.ServerFeature_RESPONSE_ORIGIN_HEADER)
			gzip := fp.Enabled(
				t.Context(), spb.ServerFeature_FILESTREAM_GZIP)
			require.NoError(t, proxy.Shutdown(context.Background()))
			_, reported := proxy.FindMetric(
				"featurechecker_response_origin_header_unverified")

			assert.Equal(t, tc.want, got)
			assert.True(t, gzip, "other features must not change")
			assert.Equal(t, tc.reported, reported)
		})
	}
}
