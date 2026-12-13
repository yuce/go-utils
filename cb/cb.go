// Package cb provides a thread-safe circuit breaker that protects callers from
// repeatedly invoking a failing dependency.
//
// A CircuitBreaker wraps calls to an unreliable operation (such as a remote
// service). After a configurable number of failures it "trips" open, rejecting
// subsequent calls immediately with ErrOpen instead of letting them reach the
// failing dependency. Once a cooldown period elapses it admits cautious probe
// calls; when enough probes succeed the circuit closes and normal operation resumes.
//
// The breaker moves among three states:
//
//	Closed    normal operation; every call runs and failures are counted.
//	Open      tripped; calls are rejected with ErrOpen until the cooldown expires.
//	HalfOpen  cooldown expired; exactly one probe is admitted at a time to test
//	          whether the dependency has recovered.
//
// State transitions:
//
//	Closed  ── N failures ──▶  Open  ── cooldown elapsed ──▶  HalfOpen
//	    ▲                                            │               │
//	    │              M successful probes           │        probe fails
//	    └────────────────────────────────────────────┘◀──────────────┘
//
// With the defaults — trip after 5 failures, a 30-second cooldown, and close after
// 1 successful probe — the breaker recovers quickly from transient outages while
// shielding callers from a dependency that is down. Override any default with the
// With* options passed to New. All methods on CircuitBreaker are safe for concurrent
// use by any number of goroutines.
package cb

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"time"
)

// State of the circuit breaker.
type State int

const (
	// Closed is normal operation; every call executes.
	Closed State = iota
	// Open means the circuit has tripped; calls are rejected until the cooldown expires.
	Open
	// HalfOpen means the cooldown expired; probe calls are allowed.
	HalfOpen
)

// breakerConfig holds the validated configuration for a CircuitBreaker.
type breakerConfig struct {
	tripThreshold     int
	cooldown          time.Duration
	halfOpenSuccesses int
	clock             func() time.Time

	// Retry configuration (all optional; zero retries is the default).
	maxRetries  int
	backoffBase time.Duration
	backoffMult float64
	backoffMax  time.Duration
	retryPred   func(error) bool
	jitter      float64
	sleep       func(time.Duration) // backoff wait; defaults to time.Sleep, overridable in tests
}

func defaultConfig() breakerConfig {
	return breakerConfig{
		tripThreshold:     5,
		cooldown:          30 * time.Second,
		halfOpenSuccesses: 1,
		clock:             time.Now,

		maxRetries:  0,
		backoffBase: 50 * time.Millisecond,
		backoffMult: 2.0,
		backoffMax:  5 * time.Second,
		retryPred:   func(error) bool { return true },
		jitter:      0,
		sleep:       time.Sleep,
	}
}

// Option configures a CircuitBreaker.
type Option func(*breakerConfig)

// WithTripThreshold sets the number of failures that trip the circuit.
// n must be >= 1; otherwise New returns an error.
func WithTripThreshold(n int) Option {
	return func(c *breakerConfig) { c.tripThreshold = n }
}

// WithCooldown sets the open duration before a half-open probe is allowed.
// d must be > 0; otherwise New returns an error.
func WithCooldown(d time.Duration) Option {
	return func(c *breakerConfig) { c.cooldown = d }
}

// WithHalfOpenSuccesses sets the number of successful probes required to close.
// n must be >= 1; otherwise New returns an error.
func WithHalfOpenSuccesses(n int) Option {
	return func(c *breakerConfig) { c.halfOpenSuccesses = n }
}

// WithClock overrides the clock used for cooldown timing. It defaults to time.Now.
// A nil clock is invalid and causes New to return an error.
func WithClock(clock func() time.Time) Option {
	return func(c *breakerConfig) { c.clock = clock }
}

// WithMaxRetries sets the maximum number of retry attempts after the initial
// call. Total invocations of f = 1 + n. n must be >= 0; otherwise New returns
// an error. Default is 0 (no retries — current behavior).
func WithMaxRetries(n int) Option {
	return func(c *breakerConfig) { c.maxRetries = n }
}

// WithRetryBackoff configures the exponential backoff schedule between retry
// attempts. base is the initial delay, multiplier scales each subsequent delay,
// and max caps the per-attempt delay. All must be > 0; otherwise New returns an error.
// Defaults: base=50ms, multiplier=2.0, max=5s.
func WithRetryBackoff(base time.Duration, multiplier float64, max time.Duration) Option {
	return func(c *breakerConfig) {
		c.backoffBase = base
		c.backoffMult = multiplier
		c.backoffMax = max
	}
}

// WithRetryPredicate sets a function that determines whether a failed attempt's
// error is retryable. If the predicate returns false, retries stop immediately
// and the error is returned (and recorded as a failure). The default predicate
// retries on all errors. A nil predicate is invalid; New returns an error.
func WithRetryPredicate(fn func(error) bool) Option {
	return func(c *breakerConfig) { c.retryPred = fn }
}

// WithRetryJitter enables or configures random jitter applied to each backoff
// delay. The actual wait becomes: delay * (1 ± jitter/2), i.e., uniformly
// distributed in [delay*(1-jitter/2), delay*(1+jitter/2)]. jitter must be in
// [0, 1]; otherwise New returns an error. Default is 0 (no jitter).
func WithRetryJitter(jitter float64) Option {
	return func(c *breakerConfig) { c.jitter = jitter }
}

// withSleep overrides the backoff wait function. It exists solely so tests can
// observe and control the delays without real sleeping; it is not part of the
// public API surface callers are expected to use.
func withSleep(fn func(time.Duration)) Option {
	return func(c *breakerConfig) { c.sleep = fn }
}

// CircuitBreaker is a thread-safe circuit breaker. All methods are safe for
// concurrent use by any number of goroutines.
type CircuitBreaker struct {
	mu  sync.Mutex
	cfg breakerConfig

	// The following fields are guarded by mu.
	state          State
	failures       int // failures accumulated since the last trip or reset (Closed state)
	openSince      time.Time
	probeInFlight  bool
	probeSuccesses int // successful probes accumulated in HalfOpen toward cfg.halfOpenSuccesses
}

// New creates a breaker with default settings, modified by opts.
// It returns an error if any option is invalid.
func New(opts ...Option) (*CircuitBreaker, error) {
	cfg := defaultConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &CircuitBreaker{cfg: cfg}, nil
}

// validate checks the configuration values and returns an InvalidOptionError
// describing the first invalid one found.
func (c breakerConfig) validate() error {
	if c.tripThreshold < 1 {
		return &InvalidOptionError{Name: "TripThreshold", Value: c.tripThreshold, Reason: "must be >= 1"}
	}
	if c.cooldown <= 0 {
		return &InvalidOptionError{Name: "Cooldown", Value: c.cooldown, Reason: "must be > 0"}
	}
	if c.halfOpenSuccesses < 1 {
		return &InvalidOptionError{Name: "HalfOpenSuccesses", Value: c.halfOpenSuccesses, Reason: "must be >= 1"}
	}
	if c.clock == nil {
		return &InvalidOptionError{Name: "Clock", Value: nil, Reason: "must not be nil"}
	}
	if c.maxRetries < 0 {
		return &InvalidOptionError{Name: "MaxRetries", Value: c.maxRetries, Reason: "must be >= 0"}
	}
	if c.backoffBase <= 0 {
		return &InvalidOptionError{Name: "RetryBackoff.Base", Value: c.backoffBase, Reason: "must be > 0"}
	}
	if c.backoffMult <= 0 {
		return &InvalidOptionError{Name: "RetryBackoff.Multiplier", Value: c.backoffMult, Reason: "must be > 0"}
	}
	if c.backoffMax <= 0 {
		return &InvalidOptionError{Name: "RetryBackoff.Max", Value: c.backoffMax, Reason: "must be > 0"}
	}
	if c.retryPred == nil {
		return &InvalidOptionError{Name: "RetryPredicate", Value: nil, Reason: "must not be nil"}
	}
	if c.jitter < 0 || c.jitter > 1 {
		return &InvalidOptionError{Name: "RetryJitter", Value: c.jitter, Reason: "must be in [0, 1]"}
	}
	if c.sleep == nil {
		return &InvalidOptionError{Name: "Sleep", Value: nil, Reason: "must not be nil"}
	}
	return nil
}

// backoffDelay returns the wait before retry attempt k (1-based: k=1 is the
// first retry). The delay grows exponentially and is capped at backoffMax; when
// jitter > 0 it is multiplied by a uniform random factor in [1-j/2, 1+j/2].
func (c breakerConfig) backoffDelay(k int) time.Duration {
	d := float64(c.backoffBase) * math.Pow(c.backoffMult, float64(k-1))
	if d > float64(c.backoffMax) {
		d = float64(c.backoffMax)
	}
	if c.jitter > 0 {
		// Uniform in [d*(1-j/2), d*(1+j/2)]: center d, half-width d*j/2.
		spread := d * c.jitter / 2
		d += (rand.Float64()*2 - 1) * spread
	}
	return time.Duration(d)
}

// runKind records how an admitted call should be treated when its outcome is
// recorded. It distinguishes a normal closed-state call from a half-open probe so
// record can apply the correct stale-outcome guard (see D3).
type runKind int

const (
	runNormal runKind = iota // admitted while Closed; outcome counts toward trip threshold
	runProbe                 // admitted as a probe in HalfOpen; outcome decides close/re-open
)

// admit decides whether a call may run and in what mode. It must be called with
// b.mu held. It returns the run kind and ok; when ok is false the caller must
// reject with ErrOpen.
func (b *CircuitBreaker) admit() (runKind, bool) {
	switch b.state {
	case Open:
		// Cooldown elapsed since tripping: transition to HalfOpen and run a probe.
		if b.cfg.clock().Sub(b.openSince) >= b.cfg.cooldown {
			b.state = HalfOpen
			b.probeInFlight = true
			b.probeSuccesses = 0
			return runProbe, true
		}
		return 0, false
	case HalfOpen:
		// Exactly one probe at a time (D4); any other caller is rejected.
		if b.probeInFlight {
			return 0, false
		}
		b.probeInFlight = true
		return runProbe, true
	default: // Closed
		return runNormal, true
	}
}

// record applies an outcome to the state machine. It must be called with b.mu held.
// Outcomes are applied only if the state is still what it was when the call was
// admitted (D3): a normal outcome counts only while Closed, a probe outcome only
// while HalfOpen. This keeps late results from corrupting a concurrently-changed state.
func (b *CircuitBreaker) record(k runKind, err error) {
	switch k {
	case runNormal:
		if b.state != Closed {
			return // stale: the circuit tripped to Open while f was in flight
		}
		if err != nil {
			b.failures++
			if b.failures >= b.cfg.tripThreshold {
				b.state = Open
				b.openSince = b.cfg.clock()
			}
		}
		// Success: failures intentionally unchanged (window is "since last trip", not consecutive).
	case runProbe:
		b.probeInFlight = false
		if b.state != HalfOpen {
			return // stale: e.g. Reset ran while this probe was in flight
		}
		if err != nil {
			// Failed probe: back to Open with the cooldown timer restarted (D5).
			b.state = Open
			b.openSince = b.cfg.clock()
			b.probeSuccesses = 0
			return
		}
		b.probeSuccesses++
		if b.probeSuccesses >= b.cfg.halfOpenSuccesses {
			b.state = Closed
			b.failures = 0
			b.probeSuccesses = 0
		}
	}
}

// do admits a call, runs f with retries (when configured) while the lock is
// released (D2), then records the final outcome. It returns (ErrOpen, false) when
// rejected; otherwise (the final error, true). The ran flag lets value variants
// distinguish a breaker rejection from f returning ErrOpen.
func (b *CircuitBreaker) do(cancel <-chan struct{}, ctxErr func() error, f func() error) (err error, ran bool) {
	b.mu.Lock()
	kind, ok := b.admit()
	if !ok {
		b.mu.Unlock()
		return ErrOpen, false
	}
	b.mu.Unlock()

	err = b.runWithRetries(cancel, ctxErr, f) // runs outside the lock so slow calls don't serialize callers (D2)

	b.mu.Lock()
	b.record(kind, err)
	b.mu.Unlock()
	return err, true
}

// runWithRetries invokes f, retrying on retryable errors with exponential
// backoff. cancel is the calling context's Done channel and ctxErr its Err
// function; both may be nil for non-context calls, in which case a backoff wait
// cannot be interrupted. Exactly one outcome is returned: nil on success,
// otherwise the last error from f (returned unchanged), or ctxErr() when the
// context is cancelled during a backoff wait.
func (b *CircuitBreaker) runWithRetries(cancel <-chan struct{}, ctxErr func() error, f func() error) error {
	if b.cfg.maxRetries == 0 {
		return f() // fast path: no retry overhead
	}

	var err error
	for attempt := 0; ; attempt++ {
		err = f()
		if err == nil {
			return nil
		}
		// ErrSkipRetry takes precedence over the predicate: a definitive answer
		// from the dependency is not retried, even when the predicate allows it.
		if errors.Is(err, ErrSkipRetry) {
			return err
		}
		if attempt >= b.cfg.maxRetries || !b.cfg.retryPred(err) {
			return err
		}
		delay := b.cfg.backoffDelay(attempt + 1)
		if cancel != nil {
			select {
			case <-cancel:
				return ctxErr()
			case <-time.After(delay):
			}
		} else {
			b.cfg.sleep(delay)
		}
	}
}

// Execute runs f if the circuit allows it and records the outcome. It returns
// ErrOpen without calling f when the circuit is open.
func (b *CircuitBreaker) Execute(f func() error) error {
	err, _ := b.do(nil, nil, f)
	return err
}

// ExecuteValue is like Execute for operations that return a value. When the
// circuit is open it returns the zero value of T and ErrOpen without calling f;
// otherwise it returns f's result unchanged. If f itself returns ErrOpen, that
// error is passed through as-is (it is not confused with a breaker rejection).
func (b *CircuitBreaker) ExecuteValue[T any](f func() (T, error)) (T, error) {
	var v T
	err, ran := b.do(nil, nil, func() error {
		var e error
		v, e = f()
		return e
	})
	if !ran {
		return v, ErrOpen
	}
	return v, err
}

// ExecuteCtx is like Execute for context-aware operations. ctx is passed to f
// only; the breaker neither inspects it nor cancels on it, except that a
// cancelled ctx aborts an in-flight backoff wait (recording a failure) when
// retries are enabled. When the circuit is open it returns ErrOpen without
// calling f.
func (b *CircuitBreaker) ExecuteCtx(ctx context.Context, f func(context.Context) error) error {
	err, _ := b.do(ctx.Done(), ctx.Err, func() error { return f(ctx) })
	return err
}

// ExecuteValueCtx is the value-returning, context-aware variant of ExecuteCtx:
// ctx is passed to f only; when open it returns the zero value of T and ErrOpen
// without calling f.
func (b *CircuitBreaker) ExecuteValueCtx[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	var v T
	err, ran := b.do(ctx.Done(), ctx.Err, func() error {
		var e error
		v, e = f(ctx)
		return e
	})
	if !ran {
		return v, ErrOpen
	}
	return v, err
}

// State returns the current state. It may change at any time under concurrent use.
func (b *CircuitBreaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// Reset closes the circuit and clears all counters, from any state.
func (b *CircuitBreaker) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = Closed
	b.failures = 0
	b.probeSuccesses = 0
	b.probeInFlight = false
}
