// Package evaltables is a client for EvalTables in the CoreWeave Evaluation Service (CES).
package evaltables

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	ces "github.com/wandb/cwevals-go"
	"github.com/wandb/cwevals-go/option"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/clients"
	"github.com/wandb/wandb/core/internal/httplayers"
	"github.com/wandb/wandb/core/internal/settings"
)

// NewEvalTableService returns a CoreWeave Evaluation Service API using
// our credential provider and HTTP Client instead of the CES SDK defaults.
func NewEvalTableService(
	credentialProvider api.CredentialProvider,
	logger *slog.Logger,
	s *settings.Settings,
) (*ces.EvalTableService, error) {
	cesBaseURL, err := parseCESBaseURL(s)
	if err != nil {
		return nil, err
	}

	// Unlike ces.NewClient, this ignores the CES SDK's environment
	// variables. The HTTP client adds our credentials from the run, limited
	// to CES URL requests.
	return ces.NewEvalTableService(
		option.WithBaseURL(cesBaseURL.String()),
		option.WithNamespace("wandb"),
		option.WithHTTPClient(
			newCESHTTPClient(cesBaseURL, credentialProvider, logger, s)),
		option.WithMaxRetries(0),
	), nil
}

func parseCESBaseURL(s *settings.Settings) (*url.URL, error) {
	rawURL := s.GetCESBaseURL()
	if rawURL == "" {
		return nil, errors.New("evaltables: no CES URL in settings")
	}

	cesBaseURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("evaltables: invalid CES URL: %v", err)
	}
	if cesBaseURL.Scheme == "" || cesBaseURL.Host == "" {
		return nil, fmt.Errorf("evaltables: invalid CES URL %q", rawURL)
	}

	return cesBaseURL, nil
}

// cesRequestTimeout limits each attempt of a CES request. Row append
// bodies can be up to 16 MiB, so it allows for slow uplinks.
const cesRequestTimeout = 2 * time.Minute

func newCESHTTPClient(
	cesBaseURL *url.URL,
	credentialProvider api.CredentialProvider,
	logger *slog.Logger,
	s *settings.Settings,
) api.HTTPDoer {
	retryClient := api.NewClient(api.ClientOptions{
		RetryPolicy:        clients.RetryMostFailures,
		RetryMax:           api.DefaultRetryMax,
		RetryWaitMin:       api.DefaultRetryWaitMin,
		RetryWaitMax:       api.DefaultRetryWaitMax,
		NonRetryTimeout:    cesRequestTimeout,
		Proxy:              s.GetProxyFn(),
		ProxyConnectHeader: s.GetProxyConnectHeader(),
		InsecureDisableSSL: s.IsInsecureDisableSSL(),
		Logger:             logger,
		PreRetryLayers: httplayers.Concat(
			httplayers.DefaultHeaders(s.GetExtraHTTPHeaders()),
			httplayers.LimitTo(cesBaseURL, credentialProvider),
		),
	})

	return api.AsStandardClient(retryClient)
}
