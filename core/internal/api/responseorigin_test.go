package api_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/clients"
)

func TestHasServerHeader(t *testing.T) {
	marked := &http.Response{Header: http.Header{}}
	marked.Header.Set(api.ServerHeader, api.ServerHeaderValue)
	otherValue := &http.Response{Header: http.Header{}}
	otherValue.Header.Set(api.ServerHeader, "proxy")

	assert.True(t, api.HasServerHeader(marked))
	assert.False(t, api.HasServerHeader(otherValue))
	assert.False(t, api.HasServerHeader(&http.Response{Header: http.Header{}}))
	assert.False(t, api.HasServerHeader(nil))
}

func TestWithResponseObserver_SeesFinalResponseOnly(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			attempts++
			if attempts == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set(api.ServerHeader, api.ServerHeaderValue)
			w.WriteHeader(http.StatusOK)
		}))
	defer server.Close()
	client := api.NewClient(api.ClientOptions{
		RetryPolicy:  clients.RetryMostFailures,
		RetryMax:     1,
		RetryWaitMin: time.Millisecond,
		RetryWaitMax: time.Millisecond,
	})

	var observed []*http.Response
	ctx := api.WithResponseObserver(t.Context(), func(resp *http.Response) {
		observed = append(observed, resp)
	})
	req, err := retryablehttp.NewRequestWithContext(
		ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()

	require.Len(t, observed, 1)
	assert.Equal(t, http.StatusOK, observed[0].StatusCode)
	assert.True(t, api.HasServerHeader(observed[0]))
}

// logRecords returns the JSON log records whose message is msg.
func logRecords(t *testing.T, logs *bytes.Buffer, msg string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.Lines(logs.String()) {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record["msg"] == msg {
			records = append(records, record)
		}
	}
	return records
}

// A failed response's log says whether the W&B server sent it, from
// ServerHeader, and includes no other response header.
func TestHTTPErrorLog_ResponseOrigin(t *testing.T) {
	long := strings.Repeat("x", 100)
	for _, tc := range []struct {
		name         string
		serverHeader []string
		wantOrigin   string
		wantValue    any // logged server_header, or nil if not logged
	}{
		{"server", []string{api.ServerHeaderValue}, "gorilla", nil},
		{"missing", nil, "missing", nil},
		{"unexpected", []string{"envoy"}, "unexpected", "envoy"},
		{"long unexpected", []string{long}, "unexpected", long[:64] + "..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if tc.serverHeader != nil {
						w.Header()[api.ServerHeader] = tc.serverHeader
					}
					w.Header().Set("Set-Cookie", "session=secret")
					w.WriteHeader(http.StatusNotFound)
				}))
			defer server.Close()
			var logs bytes.Buffer
			client := api.NewClient(api.ClientOptions{
				RetryPolicy: clients.RetryMostFailures,
				Logger:      slog.New(slog.NewJSONHandler(&logs, nil)),
			})

			req, err := retryablehttp.NewRequest(http.MethodGet, server.URL, nil)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			_ = resp.Body.Close()

			records := logRecords(t, &logs, "api: HTTP error")
			require.Len(t, records, 1)
			assert.Equal(t, tc.wantOrigin, records[0]["response_origin"])
			assert.Equal(t, tc.wantValue, records[0]["server_header"])
			assert.NotContains(t, logs.String(), "secret")
		})
	}
}

// Each retried failure's log says whether the W&B server sent it.
func TestRetryLog_ResponseOrigin(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			attempts++
			if attempts == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set(api.ServerHeader, api.ServerHeaderValue)
			w.WriteHeader(http.StatusOK)
		}))
	defer server.Close()
	var logs bytes.Buffer
	client := api.NewClient(api.ClientOptions{
		RetryPolicy:  clients.RetryMostFailures,
		RetryMax:     1,
		RetryWaitMin: time.Millisecond,
		RetryWaitMax: time.Millisecond,
		Logger:       slog.New(slog.NewJSONHandler(&logs, nil)),
	})

	req, err := retryablehttp.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()

	records := logRecords(t, &logs, "api: retrying HTTP error")
	require.Len(t, records, 1)
	assert.Equal(t, "missing", records[0]["response_origin"])
}
