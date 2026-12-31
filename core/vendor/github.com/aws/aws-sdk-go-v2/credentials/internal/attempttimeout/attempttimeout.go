// Package attempttimeout limits how long a credential provider waits for its
// credential source to answer a request.
package attempttimeout

import (
	"context"
	"time"

	"github.com/aws/smithy-go/middleware"
)

// Timeout is the limit on a single request attempt. It is a variable so tests
// can shorten it.
var Timeout = time.Minute

// AddMiddleware limits each attempt of an operation to Timeout, unless the
// context already has a deadline. An attempt that times out is not retried.
//
// The limit is applied in the Deserialize step, so it does not cover resolving
// the credentials used to sign the request, which may wait on user input.
func AddMiddleware(stack *middleware.Stack) error {
	return stack.Deserialize.Add(attemptTimeout{}, middleware.Before)
}

type attemptTimeout struct{}

func (attemptTimeout) ID() string {
	return "CredentialAttemptTimeout"
}

func (attemptTimeout) HandleDeserialize(ctx context.Context, in middleware.DeserializeInput, next middleware.DeserializeHandler) (
	middleware.DeserializeOutput, middleware.Metadata, error,
) {
	if _, ok := ctx.Deadline(); ok {
		return next.HandleDeserialize(ctx, in)
	}

	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	return next.HandleDeserialize(ctx, in)
}
