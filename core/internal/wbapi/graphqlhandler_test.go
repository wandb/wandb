package wbapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/apitest"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/observabilitytest"
	"github.com/wandb/wandb/core/internal/wbapi"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

type recordingGraphQLClient struct {
	request *graphql.Request
	data    string
	err     error
}

func (c *recordingGraphQLClient) MakeRequest(
	ctx context.Context,
	request *graphql.Request,
	response *graphql.Response,
) error {
	c.request = request
	if c.err != nil {
		return c.err
	}
	return json.Unmarshal([]byte(c.data), response.Data)
}

func TestGraphQLHandlerExecutesRequest(t *testing.T) {
	client := &recordingGraphQLClient{
		data: `{"viewer":{"id":"user-id"}}`,
	}
	handler := wbapi.NewGraphQLHandler(client)

	response := handler.HandleRequest(context.Background(), &spb.GraphQLRequest{
		Query:         "query Viewer($step: Int64!) { viewer { id } }",
		VariablesJson: `{"step":9007199254740993}`,
	})

	require.NotNil(t, response.GetGraphqlResponse())
	assert.JSONEq(t,
		`{"viewer":{"id":"user-id"}}`,
		response.GetGraphqlResponse().GetDataJson(),
	)
	require.NotNil(t, client.request)
	assert.Equal(t, "query Viewer($step: Int64!) { viewer { id } }", client.request.Query)

	variables, ok := client.request.Variables.(map[string]any)
	require.True(t, ok)
	step, ok := variables["step"].(json.Number)
	require.True(t, ok)
	assert.Equal(t, "9007199254740993", step.String())
}

func TestGraphQLHandlerRejectsInvalidVariables(t *testing.T) {
	handler := wbapi.NewGraphQLHandler(&recordingGraphQLClient{})

	response := handler.HandleRequest(context.Background(), &spb.GraphQLRequest{
		Query:         "query Viewer { viewer { id } }",
		VariablesJson: "{",
	})

	require.NotNil(t, response.GetApiErrorResponse())
	assert.Contains(t, response.GetApiErrorResponse().GetMessage(), "decode GraphQL variables")
}

func TestGraphQLHandlerReturnsGraphQLError(t *testing.T) {
	handler := wbapi.NewGraphQLHandler(&recordingGraphQLClient{
		err: errors.New("server unavailable"),
	})

	response := handler.HandleRequest(context.Background(), &spb.GraphQLRequest{
		Query: "query Viewer { viewer { id } }",
	})

	require.NotNil(t, response.GetApiErrorResponse())
	assert.Equal(t, "server unavailable", response.GetApiErrorResponse().GetMessage())
}

func TestGraphQLHandlerReturnsHTTPGraphQLErrorMessage(t *testing.T) {
	handler := wbapi.NewGraphQLHandler(&recordingGraphQLClient{
		err: &graphql.HTTPError{
			StatusCode: 400,
			Response: graphql.Response{
				Errors: gqlerror.List{
					{Message: "first GraphQL error"},
					{Message: "second GraphQL error"},
				},
			},
		},
	})

	response := handler.HandleRequest(context.Background(), &spb.GraphQLRequest{
		Query: "query Viewer { viewer { id } }",
	})

	require.NotNil(t, response.GetApiErrorResponse())
	assert.Equal(t,
		"[first GraphQL error; second GraphQL error]",
		response.GetApiErrorResponse().GetMessage(),
	)
	assert.Equal(t, int32(400), response.GetApiErrorResponse().GetHttpStatus())
}

func TestGraphQLHandlerLeavesHttpStatusZeroForNonHTTPError(t *testing.T) {
	handler := wbapi.NewGraphQLHandler(&recordingGraphQLClient{
		err: errors.New("server unavailable"),
	})

	response := handler.HandleRequest(context.Background(), &spb.GraphQLRequest{
		Query: "query Viewer { viewer { id } }",
	})

	require.NotNil(t, response.GetApiErrorResponse())
	assert.Equal(t, int32(0), response.GetApiErrorResponse().GetHttpStatus())
}

func TestGraphQLHandlerPreservesHTTPStatusAfterRetryExhaustion(t *testing.T) {
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"errors":[{"message":"temporarily unavailable"}]}`))
		},
	))
	defer server.Close()
	client := api.NewClient(api.ClientOptions{RetryMax: 1})
	handler := wbapi.NewGraphQLHandler(graphql.NewClient(
		server.URL, api.AsStandardClient(client),
	))

	response := handler.HandleRequest(t.Context(), &spb.GraphQLRequest{
		Query: "query LaunchAgent { launchAgent(id: \"test\") { stopPolling } }",
	})

	require.Len(t, server.Requests(), 2)
	require.NotNil(t, response.GetApiErrorResponse())
	assert.Equal(t,
		int32(http.StatusServiceUnavailable),
		response.GetApiErrorResponse().GetHttpStatus(),
	)
	assert.Contains(t, response.GetApiErrorResponse().GetMessage(), "temporarily unavailable")
}

func TestGraphQLHandlerLeavesHTTPStatusZeroAfterTransportRetryExhaustion(t *testing.T) {
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			connection, _, err := http.NewResponseController(w).Hijack()
			if assert.NoError(t, err) {
				_ = connection.Close()
			}
		},
	))
	defer server.Close()
	client := api.NewClient(api.ClientOptions{RetryMax: 1})
	handler := wbapi.NewGraphQLHandler(graphql.NewClient(
		server.URL, api.AsStandardClient(client),
	))

	response := handler.HandleRequest(t.Context(), &spb.GraphQLRequest{
		Query: "query LaunchAgent { launchAgent(id: \"test\") { stopPolling } }",
	})

	require.Len(t, server.Requests(), 2)
	require.NotNil(t, response.GetApiErrorResponse())
	assert.Zero(t, response.GetApiErrorResponse().GetHttpStatus())
}

func TestGraphQLHandlerPrefersTerminalOAuthRejectionAfterHTTP503(t *testing.T) {
	var tokenRequests atomic.Int32
	server := apitest.NewRecordingServer(apitest.WithHandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/oidc/token" {
				if tokenRequests.Add(1) == 1 {
					// Usable for the first request, but refreshes before its retry.
					_, _ = w.Write([]byte(`{"access_token":"short-lived","expires_in":60}`))
				} else {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				}
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"errors":[{"message":"temporarily unavailable"}]}`))
		},
	))
	defer server.Close()
	tokenFile := filepath.Join(t.TempDir(), "identity-token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("test-identity-token"), 0o600))
	credentials, err := api.NewOAuth2CredentialProvider(
		server.URL,
		tokenFile,
		filepath.Join(t.TempDir(), "credentials.json"),
		api.NewClient(api.ClientOptions{RetryPolicy: api.TokenExchangeRetryPolicy}),
		observabilitytest.NewTestLogger(t).Logger,
	)
	require.NoError(t, err)
	client := api.NewClient(api.ClientOptions{
		RetryMax:       1,
		RetryPolicy:    clients.CheckRetry,
		PreRetryLayers: credentials,
	})
	handler := wbapi.NewGraphQLHandler(graphql.NewClient(
		server.URL+"/graphql", api.AsStandardClient(client),
	))

	response := handler.HandleRequest(t.Context(), &spb.GraphQLRequest{
		Query: "query LaunchAgent { launchAgent(id: \"test\") { stopPolling } }",
	})

	requests := server.Requests()
	require.Len(t, requests, 3)
	assert.Equal(t, "/oidc/token", requests[0].URL.Path)
	assert.Equal(t, "/graphql", requests[1].URL.Path)
	assert.Equal(t, "/oidc/token", requests[2].URL.Path)
	require.NotNil(t, response.GetApiErrorResponse())
	assert.Equal(t, int32(http.StatusUnauthorized), response.GetApiErrorResponse().GetHttpStatus())
	assert.Contains(t, response.GetApiErrorResponse().GetMessage(), "invalid_grant")
}

type permanentCredentialError struct{}

func (permanentCredentialError) Error() string        { return "credentials removed; log in again" }
func (permanentCredentialError) PermanentError() bool { return true }

func TestGraphQLHandlerDoesNotMaskPermanentErrorWithEarlierHTTPStatus(t *testing.T) {
	handler := wbapi.NewGraphQLHandler(&recordingGraphQLClient{
		err: &api.RetryError{
			Inner:          fmt.Errorf("request failed: %w", permanentCredentialError{}),
			LastStatus:     "HTTP 503: temporarily unavailable",
			LastHTTPStatus: http.StatusServiceUnavailable,
		},
	})

	response := handler.HandleRequest(t.Context(), &spb.GraphQLRequest{
		Query: "query LaunchAgent { launchAgent(id: \"test\") { stopPolling } }",
	})

	require.NotNil(t, response.GetApiErrorResponse())
	assert.Zero(t, response.GetApiErrorResponse().GetHttpStatus())
	assert.Contains(t, response.GetApiErrorResponse().GetMessage(), "log in again")
}
