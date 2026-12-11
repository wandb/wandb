package featurechecker

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/wandb/wandb/core/internal/api"
	"github.com/wandb/wandb/core/internal/gql"
	"github.com/wandb/wandb/core/internal/observability"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// FeatureProvider fetches server and organization feature values.
//
// It is not guaranteed that current server feature values are returned.
// Server features may change at runtime, like if a server update happens,
// but callers may assume that these changes are backward compatible
// and that acting according to old feature values is okay.
//
// See the documentation on the FeaturesRequest proto for more detail.
type FeatureProvider struct {
	// mu is a mutex implemented using a binary semaphore (1-buffered channel).
	//
	// A channel is used instead of an actual mutex for compatibility with
	// context cancellation. Specifically, it is necessary for this:
	//
	// 	go fp.Enabled(ctx1, feat1) // makes query with ctx1
	// 	go fp.Enabled(ctx2, feat2) // blocks while query is running
	// 	cancelCtx1() // first call fails; second call queries with ctx2
	//
	// This is not perfect (ideally the request would not be cancelled),
	// but it is an edge case and this approach is sufficient for correctness.
	mu chan struct{}

	// Readers can use known flags even if a refresh is stuck in GraphQL.
	cache atomic.Pointer[featureCache]

	graphqlClient graphql.Client
	logger        *observability.CoreLogger
}

// A featureCache is immutable once published.
type featureCache struct {
	flags map[spb.ServerFeature]bool

	// Zero for a complete list. Otherwise, limit queries for missing flags
	// to one per minute, even when a flag is checked on every upload.
	retryAfter time.Time
}

func New(
	graphqlClient graphql.Client,
	logger *observability.CoreLogger,
) *FeatureProvider {
	return &FeatureProvider{
		mu: make(chan struct{}, 1),

		graphqlClient: graphqlClient,
		logger:        logger,
	}
}

// NewPreloaded returns a feature checker with preloaded values.
//
// Used for testing.
func NewPreloaded(features map[spb.ServerFeature]bool) *FeatureProvider {
	sf := New(nil, observability.NewNoOpLogger())
	sf.cache.Store(&featureCache{flags: maps.Clone(features)})
	return sf
}

// queryFeatures returns the flags the server supplied and whether the list
// was complete. A nil map means the query failed.
func (fp *FeatureProvider) queryFeatures(
	ctx context.Context,
) (map[spb.ServerFeature]bool, bool) {
	if fp.graphqlClient == nil {
		fp.logger.Warn(
			"featurechecker: GraphQL client is nil, skipping feature loading",
		)
		return nil, false
	}

	// Record whether the server marked this response with its origin header.
	// See verifyResponseOriginHeader.
	featuresResponseMarked := false
	ctx = api.WithResponseObserver(ctx, func(resp *http.Response) {
		featuresResponseMarked = api.HasServerHeader(resp)
	})

	resp, err := gql.ServerFeaturesQuery(ctx, fp.graphqlClient)
	if err != nil {
		fp.logger.Error(
			"featurechecker: failed to load features",
			"error", err)
		return nil, false
	}

	if resp.ServerInfo == nil {
		fp.logger.Error("featurechecker: response serverInfo nil")
		return nil, false
	}

	features := make(map[spb.ServerFeature]bool)
	complete := resp.ServerInfo.Features != nil
	for _, f := range resp.ServerInfo.Features {
		if f == nil {
			complete = false
			continue
		}

		// Unrecognized names map to SERVER_FEATURE_UNSPECIFIED.
		feature := spb.ServerFeature(spb.ServerFeature_value[f.Name])
		if feature == spb.ServerFeature_SERVER_FEATURE_UNSPECIFIED {
			continue
		}

		enabled := f.IsEnabled
		if feature == spb.ServerFeature_RESPONSE_ORIGIN_HEADER {
			enabled = fp.verifyResponseOriginHeader(
				enabled, featuresResponseMarked)
		}
		features[feature] = enabled
	}

	if !complete {
		fp.logger.Error("featurechecker: nil feature in response or missing feature list")
	}
	return features, complete
}

// verifyResponseOriginHeader returns false for RESPONSE_ORIGIN_HEADER if the
// server says it marks every response, but the features response itself
// arrived without the mark.
//
// That happens when something between the client and the server, like a
// proxy, strips the header. Trusting the feature then would make every
// server response look like it came from in front of the server, so that
// a 404 for a deleted run would be retried as if the server were unreachable.
func (fp *FeatureProvider) verifyResponseOriginHeader(
	enabled, featuresResponseMarked bool,
) bool {
	if !enabled || featuresResponseMarked {
		return enabled
	}

	fp.logger.Warn(
		"featurechecker: server lists RESPONSE_ORIGIN_HEADER but its"+
			" response lacked the header; treating the feature as off",
		"header", api.ServerHeader,
	)
	return false
}

// Load reports whether the full feature list is cached after loading.
//
// It lets a caller load the features ahead of time, so that later lookups
// don't need GraphQL.
func (fp *FeatureProvider) Load(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false

	case fp.mu <- struct{}{}:
		defer func() { <-fp.mu }()
	}

	previous := fp.cache.Load()
	if previous != nil {
		if previous.retryAfter.IsZero() {
			return true
		}
		if time.Now().Before(previous.retryAfter) {
			return false
		}
	}

	flags, complete := fp.queryFeatures(ctx)
	if complete {
		fp.cache.Store(&featureCache{flags: flags})
		return true
	}

	// Missing flags may be in the unreadable part of the response.
	// Only a complete list can retire previously reported flags.
	if previous != nil {
		merged := maps.Clone(previous.flags)
		maps.Copy(merged, flags)
		flags = merged
	}
	if flags != nil {
		fp.cache.Store(&featureCache{
			flags:      flags,
			retryAfter: time.Now().Add(time.Minute),
		})
	}
	return false
}

// Enabled returns whether a named feature is enabled.
//
// Returns false if the feature is absent or couldn't be loaded.
func (fp *FeatureProvider) Enabled(
	ctx context.Context,
	feature spb.ServerFeature,
) bool {
	if cache := fp.cache.Load(); cache != nil {
		if value, ok := cache.flags[feature]; ok || cache.retryAfter.IsZero() {
			return value
		}
	}

	fp.Load(ctx)
	cache := fp.cache.Load()
	return cache != nil && cache.flags[feature]
}

// OrgFeatures returns requested feature values that exist for an organization.
//
// Organization feature values are not cached.
func (fp *FeatureProvider) OrgFeatures(
	ctx context.Context,
	org string,
	features []string,
) (map[string]bool, error) {
	result := make(map[string]bool)
	if len(features) == 0 {
		return result, nil
	}
	if fp.graphqlClient == nil {
		return nil, errors.New("featurechecker: GraphQL client is nil")
	}

	response, err := gql.OrgFeatureFlags(ctx, fp.graphqlClient, org)
	if err != nil {
		return nil, err
	}

	requested := make(map[string]struct{}, len(features))
	for _, feature := range features {
		requested[feature] = struct{}{}
	}

	if response.Organization != nil {
		for _, feature := range response.Organization.FeatureFlags {
			if feature == nil {
				continue
			}

			if _, ok := requested[feature.RampKey]; ok {
				result[feature.RampKey] = feature.IsEnabled
			}
		}
	}

	return result, nil
}
