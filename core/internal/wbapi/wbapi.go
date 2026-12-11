// Package wbapi implements logic for handling "API requests" from clients.
//
// API requests generally query a W&B backend. In practice, these are usually
// GraphQL operations, but some requests can involve more complex combinations
// of GraphQL and other network operations (like file downloads).
package wbapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/wandb/wandb/core/internal/analytics"
	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/featurechecker"
	"github.com/wandb/wandb/core/internal/filetransfer"
	"github.com/wandb/wandb/core/internal/httplayers"
	"github.com/wandb/wandb/core/internal/observability"
	"github.com/wandb/wandb/core/internal/settings"
	"github.com/wandb/wandb/core/pkg/artifacts"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const (
	// maxConcurrency is the maximum number of concurrent requests
	// we want to handle at any given time.
	maxConcurrency = 10
)

// WandbAPI processes API requests for a specific account on a W&B deployment.
type WandbAPI struct {
	// semaphore is a buffered channel limiting concurrent request handling
	semaphore chan struct{}

	// telemetryProxy records the logger's telemetry until Shutdown.
	telemetryProxy *analytics.OpenTelemetryProxy
	logger         *observability.CoreLogger

	settings *settings.Settings

	artifactHandler      *ArtifactHandler
	authHandler          *AuthHandler
	customChartHandler   *CustomChartHandler
	featuresHandler      *FeaturesHandler
	fileTransferHandler  *FileTransferHandler
	graphqlHandler       *GraphQLHandler
	opentelemetryHandler *OpenTelemetryHandler
	runFilesHandler      *RunFilesHandler
	runHandler           *RunHandler
	runQueueHandler      *RunQueueHandler
	runHistoryApiHandler *RunHistoryAPIHandler
}

// New returns a new WandbAPI.
func New(s *settings.Settings, serviceName string) (*WandbAPI, error) {
	baseURL, err := url.Parse(s.GetBaseURL())
	if err != nil {
		return nil, fmt.Errorf("error parsing base URL: %v", err)
	}

	credentialProvider, err := api.NewCredentialProvider(s, slog.Default())
	if err != nil {
		return nil, fmt.Errorf("error reading credentials: %v", err)
	}

	telemetryProxy := analytics.NewOpenTelemetryProxy(
		context.Background(),
		s,
		"wandb-core",
	)
	logger := observability.NewCoreLogger(
		slog.Default(),
		analytics.NewTelemetryRecorder(
			telemetryProxy,
			analytics.NewTelemetryContext(),
		),
	)

	graphqlClient := api.NewGQLClient(
		api.WBBaseURL(baseURL),
		"", /*clientID*/
		credentialProvider,
		logger.Logger,
		&observability.Peeker{},
		s,
		s.GetExtraHTTPHeaders(),
	)

	fileTransferClient := newFileTransferClient(
		baseURL,
		credentialProvider,
		logger,
		s,
	)
	fileTransferStats := filetransfer.NewFileTransferStats()
	fileTransfers := filetransfer.NewFileTransfers(
		fileTransferClient,
		logger,
		fileTransferStats,
	)
	fileTransferManager := filetransfer.NewFileTransferManager(
		filetransfer.FileTransferManagerOptions{
			Logger:            logger,
			FileTransfers:     fileTransfers,
			FileTransferStats: fileTransferStats,
		},
	)
	featureProvider := featurechecker.New(graphqlClient, logger)
	artifactSaver := artifacts.NewArtifactSaveManager(
		logger,
		observability.NewPrinter(32),
		graphqlClient,
		fileTransferManager,
		func() bool {
			return featureProvider.Enabled(
				context.Background(),
				spb.ServerFeature_USE_ARTIFACT_WITH_ENTITY_AND_PROJECT_INFORMATION,
			)
		},
		func() bool {
			return featureProvider.Enabled(
				context.Background(),
				spb.ServerFeature_ARTIFACT_DIGEST_ALGORITHM,
			)
		},
	)

	return &WandbAPI{
		semaphore:      make(chan struct{}, maxConcurrency),
		telemetryProxy: telemetryProxy,
		logger:         logger,
		settings:       s,

		artifactHandler:      NewArtifactHandler(artifactSaver),
		authHandler:          NewAuthHandler(graphqlClient, credentialProvider),
		featuresHandler:      NewFeaturesHandler(featureProvider),
		fileTransferHandler:  NewFileTransferHandler(fileTransferManager),
		graphqlHandler:       NewGraphQLHandler(graphqlClient),
		customChartHandler:   NewCustomChartHandler(graphqlClient),
		opentelemetryHandler: NewOpenTelemetryHandler(s, serviceName),
		runFilesHandler:      NewRunFilesHandler(graphqlClient),
		runHandler:           NewRunHandler(graphqlClient),
		runQueueHandler:      NewRunQueueHandler(graphqlClient),
		runHistoryApiHandler: NewRunHistoryAPIHandler(
			graphqlClient,
			fileTransferClient,
			logger,
		),
	}, nil
}

func newFileTransferClient(
	baseURL *url.URL,
	credentialProvider api.CredentialProvider,
	logger *observability.CoreLogger,
	s *settings.Settings,
) api.RetryableClient {
	httpOpts := api.ClientOptions{
		RetryPolicy: filetransfer.FileTransferRetryPolicy,
		Logger:      logger.Logger,

		RetryMax:        filetransfer.DefaultRetryMax,
		RetryWaitMin:    filetransfer.DefaultRetryWaitMin,
		RetryWaitMax:    filetransfer.DefaultRetryWaitMax,
		NonRetryTimeout: filetransfer.DefaultNonRetryTimeout,

		Proxy:              s.GetProxyFn(),
		ProxyConnectHeader: s.GetProxyConnectHeader(),

		InsecureDisableSSL: s.IsInsecureDisableSSL(),

		PreRetryLayers: httplayers.Concat(
			httplayers.DefaultHeaders(s.GetExtraHTTPHeaders()),
			httplayers.LimitTo(baseURL, credentialProvider),
		),
	}

	if retryMax := s.GetFileTransferMaxRetries(); retryMax > 0 {
		httpOpts.RetryMax = int(retryMax)
	}
	if retryWaitMin := s.GetFileTransferRetryWaitMin(); retryWaitMin > 0 {
		httpOpts.RetryWaitMin = retryWaitMin
	}
	if retryWaitMax := s.GetFileTransferRetryWaitMax(); retryWaitMax > 0 {
		httpOpts.RetryWaitMax = retryWaitMax
	}
	if timeout := s.GetFileTransferTimeout(); timeout > 0 {
		httpOpts.NonRetryTimeout = timeout
	}

	return api.NewClient(httpOpts)
}

// HandleRequest handles an API request and returns an API response,
// or nil if not response is needed.
//
// HandleRequest blocks until the request is processed.
func (p *WandbAPI) HandleRequest(
	ctx context.Context,
	id string,
	request *spb.ApiRequest,
) *spb.ApiResponse {
	if err := ctx.Err(); err != nil {
		return apiErrorResponse(err.Error(), 0)
	}

	// A save lasts as long as its uploads, so it must not hold a request slot.
	if req, ok := request.Request.(*spb.ApiRequest_SaveArtifactRequest); ok {
		return p.artifactHandler.HandleSaveArtifact(ctx, req.SaveArtifactRequest)
	}

	// Block until we are able to process more requests, unless the client is
	// tearing down and the request context is cancelled first.
	select {
	case p.semaphore <- struct{}{}:
	case <-ctx.Done():
		return apiErrorResponse(ctx.Err().Error(), 0)
	}
	defer func() { <-p.semaphore }()

	switch req := request.Request.(type) {
	case *spb.ApiRequest_AuthRequest:
		return p.authHandler.HandleRequest(ctx, req.AuthRequest)
	case *spb.ApiRequest_FeaturesRequest:
		return p.featuresHandler.HandleRequest(ctx, req.FeaturesRequest)
	case *spb.ApiRequest_DownloadFileRequest:
		return p.fileTransferHandler.HandleDownloadFile(ctx, req.DownloadFileRequest)
	case *spb.ApiRequest_UploadFileRequest:
		return p.fileTransferHandler.HandleUploadFile(ctx, req.UploadFileRequest)
	case *spb.ApiRequest_MarkRunFilesUploadedRequest:
		return p.runFilesHandler.HandleMarkRunFilesUploaded(ctx, req.MarkRunFilesUploadedRequest)
	case *spb.ApiRequest_StopRunRequest:
		return p.runHandler.HandleStopRun(ctx, req.StopRunRequest)
	case *spb.ApiRequest_ReadRunConsoleLogsRequest:
		return p.runHandler.HandleReadRunConsoleLogs(ctx, req.ReadRunConsoleLogsRequest)
	case *spb.ApiRequest_CreateCustomChartRequest:
		return p.customChartHandler.HandleCreateCustomChart(ctx, req.CreateCustomChartRequest)
	case *spb.ApiRequest_RunQueueOperationRequest:
		return p.runQueueHandler.HandleRequest(ctx, req.RunQueueOperationRequest)
	case *spb.ApiRequest_GraphqlRequest:
		return p.graphqlHandler.HandleRequest(ctx, req.GraphqlRequest)
	case *spb.ApiRequest_ReadRunHistoryRequest:
		return p.runHistoryApiHandler.HandleRequest(ctx, req.ReadRunHistoryRequest)
	case *spb.ApiRequest_OpenTelemetryRequest:
		return p.opentelemetryHandler.HandleRequest(ctx, req.OpenTelemetryRequest)
	default:
		return apiErrorResponse(fmt.Sprintf("unsupported API request type: %T", request.Request), 0)
	}
}

// Shutdown shuts down any resources held by the WandbAPI.
//
// It should be called once when the API is no longer needed.
func (p *WandbAPI) Shutdown(ctx context.Context) {
	if err := p.opentelemetryHandler.Shutdown(ctx); err != nil {
		p.logger.Error(
			"wbapi: error shutting down OpenTelemetry handler",
			"error",
			err,
		)
	}
	if err := p.telemetryProxy.Shutdown(ctx); err != nil {
		p.logger.Error(
			"wbapi: error shutting down telemetry proxy",
			"error",
			err,
		)
	}
}
