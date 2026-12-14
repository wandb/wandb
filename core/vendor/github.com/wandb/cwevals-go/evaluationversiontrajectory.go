// File generated from our OpenAPI spec by Stainless.

package cwevals

import (
	"github.com/wandb/cwevals-go/option"
)

// EvaluationVersionTrajectoryService contains methods and other services that help
// with interacting with the CoreWeave Evaluations API.
//
// Note, unlike clients, this service does not read variables from the environment
// automatically. You should not instantiate this service directly, and instead use
// the [NewEvaluationVersionTrajectoryService] method instead.
type EvaluationVersionTrajectoryService struct {
	Options  []option.RequestOption
	Turns    *EvaluationVersionTrajectoryTurnService
	Children *EvaluationVersionTrajectoryChildService
}

// NewEvaluationVersionTrajectoryService generates a new service that applies the
// given options to each request. These options are applied after the parent
// client's options (if there is one), and before any request-specific options.
func NewEvaluationVersionTrajectoryService(opts ...option.RequestOption) (r *EvaluationVersionTrajectoryService) {
	r = &EvaluationVersionTrajectoryService{}
	r.Options = opts
	r.Turns = NewEvaluationVersionTrajectoryTurnService(opts...)
	r.Children = NewEvaluationVersionTrajectoryChildService(opts...)
	return
}
