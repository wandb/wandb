package backoff

import (
	"math"
	"math/rand/v2"
	"time"
)

/*
ExponentialBackOff is a backoff implementation that increases the backoff
period for each retry attempt using a randomization function that grows exponentially.

NextBackOff() is calculated using the following formula:

	randomized interval =
	    RetryInterval * (random value in range [1 - RandomizationFactor, 1 + RandomizationFactor])

In other words NextBackOff() will range between the randomization factor
percentage below and above the retry interval.

For example, given the following parameters:

	RetryInterval = 2
	RandomizationFactor = 0.5
	Multiplier = 2

the actual backoff period used in the next retry attempt will range between 1 and 3 seconds,
multiplied by the exponential, that is, between 2 and 6 seconds.

RandomizationFactor is limited to [0, 1]: a larger value acts as 1, so the
randomized interval stays between 0 and twice the RetryInterval, and a negative
value disables randomization.

A Multiplier that is not above 1 acts as 1: the interval stays at
InitialInterval instead of shrinking or jumping to MaxInterval.

An InitialInterval that is not positive acts as DefaultInitialInterval,
so a struct literal that omits it still backs off. Use ZeroBackOff for no delay.

A MaxInterval that is not positive means no cap: the interval keeps
growing by Multiplier (up to the largest representable duration).

Note: MaxInterval caps the RetryInterval and not the randomized interval.

Example: Given the following default arguments, for 9 tries the sequence will be:

	Request #  RetryInterval (seconds)  Randomized Interval (seconds)

	 1          0.5                     [0.25,   0.75]
	 2          0.75                    [0.375,  1.125]
	 3          1.125                   [0.562,  1.687]
	 4          1.687                   [0.8435, 2.53]
	 5          2.53                    [1.265,  3.795]
	 6          3.795                   [1.897,  5.692]
	 7          5.692                   [2.846,  8.538]
	 8          8.538                   [4.269, 12.807]
	 9         12.807                   [6.403, 19.210]

Note: Implementation is not thread-safe.
*/
type ExponentialBackOff struct {
	InitialInterval     time.Duration
	RandomizationFactor float64
	Multiplier          float64
	MaxInterval         time.Duration

	currentInterval time.Duration
}

// Default values for ExponentialBackOff.
const (
	DefaultInitialInterval     = 500 * time.Millisecond
	DefaultRandomizationFactor = 0.5
	DefaultMultiplier          = 1.5
	DefaultMaxInterval         = 60 * time.Second
)

// NewExponentialBackOff creates an instance of ExponentialBackOff using default values.
func NewExponentialBackOff() *ExponentialBackOff {
	return &ExponentialBackOff{
		InitialInterval:     DefaultInitialInterval,
		RandomizationFactor: DefaultRandomizationFactor,
		Multiplier:          DefaultMultiplier,
		MaxInterval:         DefaultMaxInterval,
	}
}

// Reset the interval back to the initial retry interval and restarts the timer.
// Reset must be called before using b.
func (b *ExponentialBackOff) Reset() {
	b.currentInterval = b.InitialInterval
	if b.currentInterval <= 0 {
		b.currentInterval = DefaultInitialInterval
	}
	if b.MaxInterval > 0 && b.currentInterval > b.MaxInterval {
		b.currentInterval = b.MaxInterval
	}
}

// NextBackOff calculates the next backoff interval using the formula:
//
//	Randomized interval = RetryInterval * (1 ± RandomizationFactor)
func (b *ExponentialBackOff) NextBackOff() time.Duration {
	if b.currentInterval == 0 {
		b.Reset()
	}

	next := getRandomValueFromInterval(b.RandomizationFactor, rand.Float64(), b.currentInterval)
	b.incrementCurrentInterval()
	return next
}

// Increments the current interval by multiplying it with the multiplier.
func (b *ExponentialBackOff) incrementCurrentInterval() {
	// A Multiplier below 1 would shrink the interval toward zero (where
	// NextBackOff resets it), and a negative one jumps straight to
	// MaxInterval. Treat anything not above 1, including NaN, as 1.
	if !(b.Multiplier > 1) {
		return
	}
	// Non-positive MaxInterval means no cap, as in Reset.
	limit := b.MaxInterval
	if limit <= 0 {
		limit = math.MaxInt64
	}
	// Check for overflow, if overflow is detected set the current interval to the limit.
	if float64(b.currentInterval) >= float64(limit)/b.Multiplier {
		b.currentInterval = limit
	} else {
		next := time.Duration(float64(b.currentInterval) * b.Multiplier)
		// Truncation can leave a tiny interval unchanged (1ns * 1.5 is 1ns).
		if next <= b.currentInterval {
			next = b.currentInterval + 1
		}
		b.currentInterval = next
	}
}

// Returns a random value from the following interval:
//
//	[currentInterval - randomizationFactor * currentInterval, currentInterval + randomizationFactor * currentInterval].
func getRandomValueFromInterval(randomizationFactor, random float64, currentInterval time.Duration) time.Duration {
	// Limit the factor to [0, 1]. Above 1 the low end of the range would be
	// negative and clamp to zero, turning a share of the waits into immediate
	// retries; at 1 the range is [0, 2*currentInterval] with the same mean.
	// A negative factor means no jitter. NaN falls through both comparisons
	// and is caught by the clamp below.
	if randomizationFactor > 1 {
		randomizationFactor = 1
	} else if randomizationFactor < 0 {
		randomizationFactor = 0
	}
	if randomizationFactor == 0 {
		// Make sure no randomness is used when randomizationFactor is 0.
		// A negative interval still clamps to zero: NextBackOff must not
		// return a negative delay other than the Stop sentinel.
		return max(currentInterval, 0)
	}
	var delta = randomizationFactor * float64(currentInterval)
	var minInterval = float64(currentInterval) - delta
	var maxInterval = float64(currentInterval) + delta

	// Get a random value from the range [minInterval, maxInterval].
	// The formula used below has a +1 because if the minInterval is 1 and the maxInterval is 3 then
	// we want a 33% chance for selecting either 1, 2 or 3.
	value := minInterval + (random * (maxInterval - minInterval + 1))
	// float64(math.MaxInt64) rounds up to 2^63, which does not fit in a Duration.
	if value >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	// A negative interval or a NaN factor puts the value below zero. Clamp
	// to zero rather than returning a negative delay, which could collide
	// with the Stop sentinel (-1). The negated comparison also catches NaN.
	if !(value > 0) {
		return 0
	}
	return time.Duration(value)
}
