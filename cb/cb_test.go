package cb_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yuce/go-utils/cb"
)

// tb is the subset of *testing.T and *testing.B used by shared test helpers.
type tb interface {
	Helper()
	Fatalf(format string, args ...any)
}

// newOrFatal builds a breaker and fails the test (or benchmark) if New returns an error.
func newOrFatal(t tb, opts ...cb.Option) *cb.CircuitBreaker {
	t.Helper()
	b, err := cb.New(opts...)
	if err != nil {
		t.Fatalf("New(%v) returned unexpected error: %v", opts, err)
	}
	return b
}

// TestNew_Defaults verifies New succeeds with no options (the two-line adoption path).
func TestNew_Defaults(t *testing.T) {
	b := newOrFatal(t)
	if b == nil {
		t.Fatal("expected non-nil breaker")
	}
}

// TestNew_ValidOptions verifies New accepts every option at valid values.
func TestNew_ValidOptions(t *testing.T) {
	b := newOrFatal(
		t,
		cb.WithTripThreshold(1),
		cb.WithCooldown(time.Millisecond),
		cb.WithHalfOpenSuccesses(3),
		cb.WithClock(func() time.Time { return time.Time{} }),
	)
	if b == nil {
		t.Fatal("expected non-nil breaker")
	}
}

// TestNew_InvalidOptions verifies each out-of-range option yields a nil breaker
// and an error satisfying errors.As(&cb.InvalidOptionError{}). (spec scenario 9)
func TestNew_InvalidOptions(t *testing.T) {
	tests := []struct {
		name   string
		option cb.Option
	}{
		{"TripThreshold_Zero", cb.WithTripThreshold(0)},
		{"TripThreshold_Negative", cb.WithTripThreshold(-1)},
		{"Cooldown_Zero", cb.WithCooldown(0)},
		{"Cooldown_Negative", cb.WithCooldown(-time.Second)},
		{"HalfOpenSuccesses_Zero", cb.WithHalfOpenSuccesses(0)},
		{"HalfOpenSuccesses_Negative", cb.WithHalfOpenSuccesses(-2)},
		{"Clock_Nil", cb.WithClock(nil)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := cb.New(tc.option)
			if b != nil {
				t.Fatalf("expected nil breaker for invalid option %s", tc.name)
			}
			if err == nil {
				t.Fatalf("expected error for invalid option %s, got nil", tc.name)
			}

			var ioe *cb.InvalidOptionError
			if !errors.As(err, &ioe) {
				t.Fatalf("expected error to satisfy *cb.InvalidOptionError, got: %v", err)
			}
			if ioe.Name == "" || ioe.Reason == "" {
				t.Fatalf("expected non-empty Name and Reason, got %+v", ioe)
			}
			if ioe.Error() == "" {
				t.Fatal("expected non-empty Error() string")
			}
		})
	}
}

// fakeClock is a controllable clock for cooldown tests (D6). No test may sleep for
// real cooldown durations; all timing is advanced manually.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Unix(0, 0)} }

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

// Advance moves the clock forward by d.
func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t = f.t.Add(d)
}

// withFakeClock builds a breaker whose cooldown timing is driven by a fresh fake clock.
func withFakeClock(t *testing.T, opts ...cb.Option) (*cb.CircuitBreaker, *fakeClock) {
	t.Helper()
	clk := newFakeClock()
	all := append([]cb.Option{cb.WithClock(clk.Now)}, opts...)
	return newOrFatal(t, all...), clk
}

// failOnce returns an f that fails while the given flag is set and succeeds otherwise.
func failWhile(flag *bool) func() error {
	return func() error {
		if *flag {
			return errors.New("boom")
		}
		return nil
	}
}

// TestExecute_StaysClosedBelowThreshold: the circuit stays closed below the failure
// threshold, and a success does not reset the accumulated-failure window. (spec scenario 1)
func TestExecute_StaysClosedBelowThreshold(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(3))
	failing := true

	// Two failures (< 3): still closed.
	for i := range 2 {
		if err := b.Execute(failWhile(&failing)); err == nil {
			t.Fatalf("call %d: expected an error", i)
		}
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("expected Closed below threshold, got %v", s)
	}

	// A success must NOT clear the two recorded failures (window is "since last trip").
	failing = false
	if err := b.Execute(failWhile(&failing)); err != nil {
		t.Fatalf("success call: unexpected error: %v", err)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("expected Closed after a success, got %v", s)
	}

	// One more failure reaches the threshold (2 prior + this one). If the success had
	// reset the window, this would be failure #1 and the circuit would stay Closed.
	failing = true
	if err := b.Execute(failWhile(&failing)); err == nil {
		t.Fatal("expected an error from the tripping call")
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after reaching threshold, got %v", s)
	}
}

// TestExecute_TripsAfterThreshold: exactly N failures trip the circuit. (spec scenario 2)
func TestExecute_TripsAfterThreshold(t *testing.T) {
	const n = 4
	b := newOrFatal(t, cb.WithTripThreshold(n))
	failing := true

	for i := range n - 1 {
		if err := b.Execute(failWhile(&failing)); err == nil {
			t.Fatalf("call %d: expected an error", i)
		}
		if s := b.State(); s != cb.Closed {
			t.Fatalf("after %d failures (< %d), expected Closed, got %v", i+1, n, s)
		}
	}
	// The Nth failure trips it.
	if err := b.Execute(failWhile(&failing)); err == nil {
		t.Fatal("expected an error from the tripping call")
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after %d failures, got %v", n, s)
	}
}

// TestExecute_OpenRejects: while open (and before cooldown), f is never called and
// ErrOpen is returned. (spec scenario 3)
func TestExecute_OpenRejects(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(1))
	failing := true

	if err := b.Execute(failWhile(&failing)); err == nil {
		t.Fatal("expected an error to trip the circuit")
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open, got %v", s)
	}

	calls := 0
	for i := range 5 {
		err := b.Execute(func() error { calls++; return nil })
		if !errors.Is(err, cb.ErrOpen) {
			t.Fatalf("call %d: expected ErrOpen, got %v", i, err)
		}
	}
	if calls != 0 {
		t.Fatalf("expected f to never be called while open, but it ran %d times", calls)
	}
}

// TestExecute_CooldownAdmitsProbe: before the cooldown expires the circuit stays open;
// once it has elapsed, the next call is admitted as a probe. (spec scenario 4)
func TestExecute_CooldownAdmitsProbe(t *testing.T) {
	b, clk := withFakeClock(t, cb.WithTripThreshold(1), cb.WithCooldown(time.Second))
	failing := true

	if err := b.Execute(failWhile(&failing)); err == nil {
		t.Fatal("expected an error to trip the circuit")
	}

	// 500ms < 1s cooldown: still open, rejected.
	clk.Advance(500 * time.Millisecond)
	if s := b.State(); s != cb.Open {
		t.Fatalf("before cooldown expiry, expected Open, got %v", s)
	}
	calls := 0
	err := b.Execute(func() error { calls++; return nil })
	if !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("before cooldown expiry: expected ErrOpen, got %v", err)
	}
	if calls != 0 {
		t.Fatal("f must not run before the cooldown expires")
	}

	// At exactly the cooldown boundary (>=), a probe is admitted.
	clk.Advance(500 * time.Millisecond)
	calls = 0
	failing = false // probe now succeeds
	err = b.Execute(func() error { calls++; return nil })
	if err != nil {
		t.Fatalf("after cooldown expiry: expected the probe to run, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected exactly one probe call, got %d", calls)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("a successful single-success probe should close the circuit, got %v", s)
	}
}

// TestExecute_HalfOpenProbeFailureReopens: a failed probe re-opens the circuit and
// restarts the cooldown from the failure moment. (spec scenario 6)
func TestExecute_HalfOpenProbeFailureReopens(t *testing.T) {
	b, clk := withFakeClock(t, cb.WithTripThreshold(1), cb.WithCooldown(time.Second))
	failing := true

	_ = b.Execute(failWhile(&failing)) // trip at t=0
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after trip, got %v", s)
	}

	clk.Advance(time.Second) // cooldown expires at t=1s
	failing = true           // probe fails
	if err := b.Execute(failWhile(&failing)); err == nil {
		t.Fatal("expected the failing probe to return an error")
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after a failed probe, got %v", s)
	}

	// Cooldown restarted from t=1s (the failure), not t=0. So at t=1.5s it is still open.
	clk.Advance(500 * time.Millisecond)
	calls := 0
	err := b.Execute(func() error { calls++; return nil })
	if !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("before restarted cooldown expiry: expected ErrOpen, got %v", err)
	}
	if calls != 0 {
		t.Fatal("f must not run before the restarted cooldown expires")
	}

	// At t=2s (1s after the failure) the probe is admitted again and now succeeds.
	clk.Advance(500 * time.Millisecond)
	failing = false
	if err := b.Execute(failWhile(&failing)); err != nil {
		t.Fatalf("after restarted cooldown: expected success, got %v", err)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("expected Closed after a successful probe, got %v", s)
	}
}

// TestExecute_HalfOpenSuccessesClose: when HalfOpenSuccesses > 1, the circuit closes
// only after that many successful probes; counters are cleared on close. (spec scenario 7)
func TestExecute_HalfOpenSuccessesClose(t *testing.T) {
	b, clk := withFakeClock(
		t,
		cb.WithTripThreshold(2),
		cb.WithCooldown(time.Second),
		cb.WithHalfOpenSuccesses(2),
	)
	failing := true

	// Trip at t=0 with two failures (threshold 2).
	for i := range 2 {
		if err := b.Execute(failWhile(&failing)); err == nil {
			t.Fatalf("trip call %d: expected an error", i)
		}
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after trip, got %v", s)
	}
	clk.Advance(time.Second) // admit probes

	failing = false
	// First successful probe: still HalfOpen (needs 2).
	if err := b.Execute(failWhile(&failing)); err != nil {
		t.Fatalf("first probe: unexpected error %v", err)
	}
	if s := b.State(); s != cb.HalfOpen {
		t.Fatalf("after first of two required successes, expected HalfOpen, got %v", s)
	}
	// Second successful probe: closes and clears counters.
	if err := b.Execute(failWhile(&failing)); err != nil {
		t.Fatalf("second probe: unexpected error %v", err)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("after reaching required successes, expected Closed, got %v", s)
	}

	// Counters are cleared: with threshold 2, a single fresh failure must NOT re-trip.
	// (If the pre-trip failure count had been retained, this would have tripped.)
	failing = true
	_ = b.Execute(failWhile(&failing))
	if s := b.State(); s != cb.Closed {
		t.Fatalf("a single failure after close should stay Closed, got %v", s)
	}
}

// TestExecute_ResetFromAnyState: Reset returns the breaker to Closed with zeroed
// counters regardless of the prior state. (spec scenario 8)
func TestExecute_ResetFromAnyState(t *testing.T) {
	t.Run("FromOpen", func(t *testing.T) {
		b := newOrFatal(t, cb.WithTripThreshold(1))
		failing := true
		_ = b.Execute(failWhile(&failing))
		if s := b.State(); s != cb.Open {
			t.Fatalf("expected Open, got %v", s)
		}
		b.Reset()
		if s := b.State(); s != cb.Closed {
			t.Fatalf("after Reset, expected Closed, got %v", s)
		}
		// Zeroed counters: a single success is fine and stays closed.
		failing = false
		if err := b.Execute(failWhile(&failing)); err != nil {
			t.Fatalf("after reset: unexpected error %v", err)
		}
	})

	t.Run("FromHalfOpen", func(t *testing.T) {
		b, clk := withFakeClock(t, cb.WithTripThreshold(2), cb.WithCooldown(time.Second))
		failing := true
		for range 2 { // trip at t=0 (threshold 2)
			_ = b.Execute(failWhile(&failing))
		}
		clk.Advance(time.Second) // move to a probe-eligible point (still Open until a call)

		b.Reset()
		if s := b.State(); s != cb.Closed {
			t.Fatalf("after Reset from open/pre-probe, expected Closed, got %v", s)
		}
		// Zeroed counters: with threshold 2, the next single failure starts fresh and
		// must not trip immediately.
		_ = b.Execute(failWhile(&failing))
		if s := b.State(); s != cb.Closed {
			t.Fatalf("a single failure after reset should stay Closed, got %v", s)
		}
	})

	t.Run("FromClosed", func(t *testing.T) {
		b := newOrFatal(t, cb.WithTripThreshold(3))
		failing := true
		_ = b.Execute(failWhile(&failing)) // 1 failure recorded
		b.Reset()
		if s := b.State(); s != cb.Closed {
			t.Fatalf("after Reset from Closed, expected Closed, got %v", s)
		}
		// Counters zeroed: one more failure alone must not trip (threshold is 3).
		_ = b.Execute(failWhile(&failing))
		if s := b.State(); s != cb.Closed {
			t.Fatalf("expected Closed after a single post-reset failure, got %v", s)
		}
	})
}

// TestExecuteValue_PassthroughAndRejection covers value pass-through, open-circuit
// rejection with zero-of-T, and a real f-returned ErrOpen being passed through.
// (spec scenario 10)
func TestExecuteValue_PassthroughAndRejection(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(2))

	// (T, nil) passes through unchanged.
	v, err := b.ExecuteValue(func() (int, error) { return 42, nil })
	if v != 42 || err != nil {
		t.Fatalf("expected (42, nil), got (%d, %v)", v, err)
	}

	// (T, err) passes through unchanged.
	sentinel := errors.New("boom")
	v, err = b.ExecuteValue(func() (int, error) { return 7, sentinel })
	if v != 7 || !errors.Is(err, sentinel) {
		t.Fatalf("expected (7, sentinel), got (%d, %v)", v, err)
	}

	// Second failure trips the circuit. From here on: zero-of-T + ErrOpen, f never runs.
	v, err = b.ExecuteValue(func() (int, error) { return 99, sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected the tripping failure's error to pass through, got %v", err)
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected the second failure to trip the circuit, got state %v", s)
	}

	calls := 0
	sv, err := b.ExecuteValue(func() (string, error) { calls++; return "x", nil })
	if !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("expected ErrOpen while open, got %v", err)
	}
	if sv != "" {
		t.Fatalf("expected zero value of T when open, got %q", sv)
	}
	if calls != 0 {
		t.Fatalf("f must not run while open, but it ran %d times", calls)
	}

	// A real error equal to ErrOpen from f is passed through, not misread as a rejection.
	// With threshold 1 this also proves the call was recorded as a failure: if it had
	// been mistaken for a breaker rejection (ran=false), nothing would be recorded and
	// the circuit would stay Closed instead of tripping to Open.
	b2 := newOrFatal(t, cb.WithTripThreshold(1))
	iv, err := b2.ExecuteValue(func() (int, error) { return 5, cb.ErrOpen })
	if iv != 5 || !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("expected f's ErrOpen to pass through unchanged, got (%d, %v)", iv, err)
	}
	if s := b2.State(); s != cb.Open {
		t.Fatalf("f's real ErrOpen must be recorded as a failure (threshold 1 → Open), got %v", s)
	}
}

// TestExecuteValueCtx_PassthroughAndRejection is the context-aware mirror of the
// above for ExecuteValueCtx. (spec scenario 10)
func TestExecuteValueCtx_PassthroughAndRejection(t *testing.T) {
	ctx := context.Background()
	b := newOrFatal(t, cb.WithTripThreshold(1))

	gotCtx := false
	v, err := b.ExecuteValueCtx(ctx, func(c context.Context) (int, error) {
		gotCtx = c == ctx
		return 11, nil
	})
	if v != 11 || err != nil || !gotCtx {
		t.Fatalf("expected (11, nil) with the same ctx, got (%d, %v, ctxMatched=%v)", v, err, gotCtx)
	}

	// Trip it.
	_, _ = b.ExecuteValueCtx(ctx, func(context.Context) (int, error) { return 0, errors.New("boom") })
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after the failure, got %v", s)
	}

	calls := 0
	v, err = b.ExecuteValueCtx(ctx, func(context.Context) (int, error) { calls++; return 1, nil })
	if !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("expected ErrOpen while open, got %v", err)
	}
	if v != 0 {
		t.Fatalf("expected zero value of T when open, got %d", v)
	}
	if calls != 0 {
		t.Fatalf("f must not run while open, but it ran %d times", calls)
	}
}

// TestExecuteCtx_PassesCtxToFn: a cancelled ctx is passed through to f; the breaker
// neither inspects nor cancels on it. (spec scenario 11)
func TestExecuteCtx_PassesCtxToFn(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(1))

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled before the call

	var received context.Context
	var sawCancelled bool
	err := b.ExecuteCtx(ctx, func(c context.Context) error {
		received = c
		sawCancelled = errors.Is(c.Err(), context.Canceled)
		return nil
	})
	if err != nil {
		t.Fatalf("expected the call to be admitted and succeed, got %v", err)
	}
	if received != ctx {
		t.Fatal("f must receive exactly the ctx passed to ExecuteCtx")
	}
	if !sawCancelled {
		t.Fatal("the cancelled ctx must reach f unaltered (breaker does not inspect it)")
	}

	// The breaker also does NOT treat a cancelled ctx as a failure: a successful f
	// with a dead ctx leaves the circuit closed.
	b2 := newOrFatal(t, cb.WithTripThreshold(1))
	if err := b2.ExecuteCtx(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s := b2.State(); s != cb.Closed {
		t.Fatalf("a successful f with a cancelled ctx must not trip the circuit, got %v", s)
	}

	// And while open, ExecuteCtx rejects without calling f even for a live ctx.
	_ = b.ExecuteCtx(ctx, func(context.Context) error { return errors.New("boom") }) // trips b (threshold 1)
	calls := 0
	err = b.ExecuteCtx(context.Background(), func(context.Context) error { calls++; return nil })
	if !errors.Is(err, cb.ErrOpen) {
		t.Fatalf("expected ErrOpen while open, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("f must not run while open, but it ran %d times", calls)
	}
}

// TestExecute_SingleProbeUnderConcurrentFanout verifies the "exactly one probe"
// guarantee (D4): with the cooldown expired and N goroutines racing to be admitted,
// only one runs f as the probe; the other N-1 are rejected with ErrOpen while the
// probe is in flight. (spec scenario 5)
func TestExecute_SingleProbeUnderConcurrentFanout(t *testing.T) {
	const n = 64

	b, clk := withFakeClock(t, cb.WithTripThreshold(1), cb.WithCooldown(time.Second))
	failing := true
	_ = b.Execute(failWhile(&failing)) // trip at t=0
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after trip, got %v", s)
	}
	clk.Advance(time.Second) // cooldown expired: the next admitted call becomes a probe

	var entered atomic.Int64             // number of times f actually ran; must be exactly 1
	release := make(chan struct{})       // the probe blocks here to hold the open window
	rejected := make(chan struct{}, n-1) // buffered so rejected goroutines never block

	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			err := b.Execute(func() error {
				entered.Add(1)
				<-release // stay in flight so every rival observes the open window
				return nil
			})
			if errors.Is(err, cb.ErrOpen) {
				rejected <- struct{}{}
			}
		})
	}

	// Drain all N-1 rejections. This guarantees every rival goroutine has finished
	// before we release the probe, so `entered` is final when asserted below.
	for range n - 1 {
		<-rejected
	}

	if got := entered.Load(); got != 1 {
		t.Fatalf("expected exactly one probe to run f, got %d", got)
	}

	close(release) // let the (single) probe complete and record its success
	wg.Wait()

	if s := b.State(); s != cb.Closed {
		t.Fatalf("after a successful single probe, expected Closed, got %v", s)
	}
}

// TestExecute_MixedLoadConcurrency is a soak test: many goroutines issue a mix of
// successes and failures while the fake clock advances across repeated
// trip -> cooldown -> probe -> close cycles. It asserts no panic, no data race (via
// -race), and that State() always reports one of the three legal values.
func TestExecute_MixedLoadConcurrency(t *testing.T) {
	const (
		writers = 32
		iters   = 500
	)

	b, clk := withFakeClock(t, cb.WithTripThreshold(2), cb.WithCooldown(time.Millisecond))

	var failFlag atomic.Bool
	failFlag.Store(true)

	// Driver: advance the fake clock and flip the failure mode so the circuit keeps
	// cycling between tripping open and recovering via (mostly-failing, sometimes
	// succeeding) probes. It runs until stop is closed.
	stop := make(chan struct{})
	go func() {
		i := 0
		for {
			clk.Advance(time.Millisecond)
			failFlag.Store(i%3 == 0) // succeed ~1/3 of the time so probes occasionally close it
			i++
			select {
			case <-stop:
				return
			default:
			}
		}
	}()

	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			for range iters {
				_ = b.Execute(func() error {
					if failFlag.Load() {
						return errors.New("boom")
					}
					return nil
				})
				// The state must always be one of the three legal values.
				switch s := b.State(); s {
				case cb.Closed, cb.Open, cb.HalfOpen:
				default:
					t.Errorf("observed invalid circuit state %d", int(s))
					return
				}
			}
		})
	}

	wg.Wait()
	close(stop)
}

// TestNew_InvalidRetryOptions verifies each out-of-range retry option yields a nil
// breaker and an error satisfying errors.As(&cb.InvalidOptionError{}).
func TestNew_InvalidRetryOptions(t *testing.T) {
	tests := []struct {
		name   string
		option cb.Option
	}{
		{"MaxRetries_Negative", cb.WithMaxRetries(-1)},
		{"RetryBackoff_ZeroBase", cb.WithRetryBackoff(0, 2.0, time.Second)},
		{"RetryBackoff_NegativeMultiplier", cb.WithRetryBackoff(time.Millisecond, -1, time.Second)},
		{"RetryBackoff_ZeroMax", cb.WithRetryBackoff(time.Millisecond, 2.0, 0)},
		{"RetryPredicate_Nil", cb.WithRetryPredicate(nil)},
		{"RetryJitter_Negative", cb.WithRetryJitter(-0.1)},
		{"RetryJitter_AboveOne", cb.WithRetryJitter(1.5)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b, err := cb.New(tc.option)
			if b != nil {
				t.Fatalf("expected nil breaker for invalid option %s", tc.name)
			}
			var ioe *cb.InvalidOptionError
			if !errors.As(err, &ioe) {
				t.Fatalf("expected error to satisfy *cb.InvalidOptionError, got: %v", err)
			}
			if ioe.Name == "" || ioe.Reason == "" {
				t.Fatalf("expected non-empty Name and Reason, got %+v", ioe)
			}
		})
	}
}

// TestNew_ValidRetryOptions verifies New accepts every retry option at valid values.
func TestNew_ValidRetryOptions(t *testing.T) {
	b := newOrFatal(
		t,
		cb.WithMaxRetries(3),
		cb.WithRetryBackoff(time.Millisecond, 2.0, time.Second),
		cb.WithRetryPredicate(func(error) bool { return false }),
		cb.WithRetryJitter(1.0),
	)
	if b == nil {
		t.Fatal("expected non-nil breaker")
	}
}

// TestExecute_Retry_SucceedsOnSecondAttempt: f fails once then succeeds; the call
// returns nil and the breaker records a success (failure count unchanged).
// (spec scenario 12)
func TestExecute_Retry_SucceedsOnSecondAttempt(t *testing.T) {
	// Threshold 1: if the internal transient failure had been recorded, the circuit
	// would already be Open. Staying Closed proves only the final (successful)
	// outcome was recorded — the "one record per Execute" invariant.
	b := newOrFatal(t, cb.WithTripThreshold(1), cb.WithMaxRetries(3))

	var calls int
	err := b.Execute(func() error {
		calls++
		if calls == 1 {
			return errors.New("transient")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected success after a retry, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected f to be called exactly twice, got %d", calls)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("expected Closed after a retried success (no failure recorded), got %v", s)
	}
}

// TestExecute_Retry_ExhaustedReturnsLastError: f always fails; with MaxRetries = 2
// it is called exactly 3 times and the last error (identity preserved) is returned.
// The breaker records one failure. (spec scenario 13)
func TestExecute_Retry_ExhaustedReturnsLastError(t *testing.T) {
	sentinel := errors.New("dep down")
	b := newOrFatal(t, cb.WithTripThreshold(1), cb.WithMaxRetries(2))

	var calls int
	err := b.Execute(func() error {
		calls++
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected the last f error to be returned unchanged, got %v", err)
	}
	if calls != 3 { // initial + 2 retries
		t.Fatalf("expected f to be called exactly 3 times, got %d", calls)
	}
	// One failure recorded: threshold 1 means the single recorded failure trips it.
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after one recorded failure (threshold 1), got %v", s)
	}
}

// TestExecute_Retry_NonRetryableStopsImmediately: a predicate returning false for a
// specific error stops retries on the first attempt even though MaxRetries > 0.
// (spec scenario 14)
func TestExecute_Retry_NonRetryableStopsImmediately(t *testing.T) {
	perm := errors.New("permission denied")
	b := newOrFatal(
		t,
		cb.WithMaxRetries(5),
		cb.WithRetryPredicate(func(err error) bool { return !errors.Is(err, perm) }),
	)

	var calls int
	err := b.Execute(func() error {
		calls++
		return perm
	})
	if !errors.Is(err, perm) {
		t.Fatalf("expected the non-retryable error to be returned, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected f to be called exactly once for a non-retryable error, got %d", calls)
	}
}

// TestExecute_Retry_SkipRetryStopsEvenWhenPredicateAllows: an attempt returning an
// error matching ErrSkipRetry stops retries immediately even with the default
// all-retrying predicate; f is called exactly once and the returned error still
// matches ErrSkipRetry. (spec scenario 23)
func TestExecute_Retry_SkipRetryStopsEvenWhenPredicateAllows(t *testing.T) {
	b := newOrFatal(t, cb.WithMaxRetries(5))

	var calls int
	err := b.Execute(func() error {
		calls++
		return fmt.Errorf("cb: %w: invalid argument", cb.ErrSkipRetry)
	})
	if !errors.Is(err, cb.ErrSkipRetry) {
		t.Fatalf("expected the returned error to still match ErrSkipRetry, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected f to be called exactly once when ErrSkipRetry is returned, got %d", calls)
	}
}

// TestExecute_Retry_SkipRetryBeatsNonRetryablePredicate: an error matching both a
// non-retryable predicate error and ErrSkipRetry still stops immediately (skip has
// precedence). (spec scenario 23, wrapped case)
func TestExecute_Retry_SkipRetryBeatsNonRetryablePredicate(t *testing.T) {
	perm := errors.New("permission denied")
	b := newOrFatal(
		t,
		cb.WithMaxRetries(5),
		cb.WithRetryPredicate(func(err error) bool { return !errors.Is(err, perm) }),
	)

	var calls int
	err := b.Execute(func() error {
		calls++
		return fmt.Errorf("cb: %w and %w", cb.ErrSkipRetry, perm)
	})
	if !errors.Is(err, cb.ErrSkipRetry) || !errors.Is(err, perm) {
		t.Fatalf("expected the returned error to match both sentinels, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected f to be called exactly once, got %d", calls)
	}
}

// TestExecute_Retry_CtxCancelDuringBackoff: a context cancelled during the backoff
// wait aborts remaining retries immediately; the call returns ctx.Err(), f is not
// re-invoked, and the outcome is recorded as a failure. (spec scenario 18)
func TestExecute_Retry_CtxCancelDuringBackoff(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(1), cb.WithMaxRetries(3))

	ctx, cancel := context.WithCancel(context.Background())
	var calls int
	err := b.ExecuteCtx(ctx, func(context.Context) error {
		calls++
		cancel() // cancel while the breaker is about to enter its backoff wait
		return errors.New("transient")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected f to be called exactly once (no retry after cancel), got %d", calls)
	}
	// Cancellation is recorded as a failure: threshold 1 trips the circuit.
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after a cancellation recorded as a failure, got %v", s)
	}
}

// TestExecute_Retry_DoesNotInflateTripThreshold: with TripThreshold = 2 and
// MaxRetries = 3 and f always failing, two Execute calls (each internally calling
// f 4 times) trip the circuit. Total f invocations = 8 but only 2 failures are
// recorded — retries do not accelerate tripping. (spec scenario 19)
func TestExecute_Retry_DoesNotInflateTripThreshold(t *testing.T) {
	b := newOrFatal(t, cb.WithTripThreshold(2), cb.WithMaxRetries(3))

	var calls int
	failing := func() error {
		calls++
		return errors.New("boom")
	}

	// First call: 4 internal f invocations, 1 recorded failure -> still Closed.
	if err := b.Execute(failing); err == nil {
		t.Fatal("expected the first call to fail")
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("after one recorded failure (< threshold 2), expected Closed, got %v", s)
	}

	// Second call: another 4 invocations, 1 more recorded failure -> trips.
	if err := b.Execute(failing); err == nil {
		t.Fatal("expected the second call to fail")
	}
	if s := b.State(); s != cb.Open {
		t.Fatalf("after two recorded failures (threshold 2), expected Open, got %v", s)
	}

	if calls != 8 { // 4 + 4
		t.Fatalf("expected f to be called 8 times total, got %d", calls)
	}
}

// TestExecute_Retry_HalfOpenProbeRetries: a half-open probe whose f fails once then
// succeeds (via retry) counts as exactly one successful probe; with
// HalfOpenSuccesses = 1 the circuit closes. (spec scenario 20)
func TestExecute_Retry_HalfOpenProbeRetries(t *testing.T) {
	b, clk := withFakeClock(
		t,
		cb.WithTripThreshold(1),
		cb.WithCooldown(time.Second),
		cb.WithMaxRetries(3),
	)
	failing := true
	_ = b.Execute(failWhile(&failing)) // trip at t=0
	if s := b.State(); s != cb.Open {
		t.Fatalf("expected Open after trip, got %v", s)
	}

	clk.Advance(time.Second) // cooldown expires: next call is a probe
	failing = false          // the probe's f now succeeds (after one internal retry)

	var calls int
	err := b.Execute(func() error {
		calls++
		if calls == 1 {
			return errors.New("probe blip")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected the retried probe to succeed, got %v", err)
	}
	if s := b.State(); s != cb.Closed {
		t.Fatalf("a successful single-success probe should close the circuit, got %v", s)
	}
}

// TestExecute_Retry_DefaultZeroRetriesNoOverhead: with MaxRetries = 0 (the default)
// a failing f is called exactly once and there is no backoff wait — behavior is
// identical to the pre-retry package. (spec scenario 21)
func TestExecute_Retry_DefaultZeroRetriesNoOverhead(t *testing.T) {
	b := newOrFatal(t) // default: MaxRetries = 0

	var calls int
	err := b.Execute(func() error {
		calls++
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("expected an error from the failing f")
	}
	if calls != 1 {
		t.Fatalf("with zero retries f must be called exactly once, got %d", calls)
	}
}

// TestExecute_Retry_ConcurrentUnderRace: many goroutines call Execute with retries
// enabled while a fake clock advances; all complete without panic or data race and
// the state always reports a legal value. (spec scenario 22)
func TestExecute_Retry_ConcurrentUnderRace(t *testing.T) {
	const (
		goroutines = 16
		iters      = 200
	)

	b, clk := withFakeClock(
		t,
		cb.WithTripThreshold(3),
		cb.WithCooldown(time.Millisecond),
		cb.WithMaxRetries(2),
	)

	var failFlag atomic.Bool
	failFlag.Store(true)

	stop := make(chan struct{})
	go func() {
		for {
			clk.Advance(time.Millisecond)
			select {
			case <-stop:
				return
			default:
			}
		}
	}()

	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range iters {
				_ = b.Execute(func() error {
					if failFlag.Load() {
						return errors.New("boom")
					}
					return nil
				})
				switch s := b.State(); s {
				case cb.Closed, cb.Open, cb.HalfOpen:
				default:
					t.Errorf("observed invalid circuit state %d", int(s))
					return
				}
			}
		})
	}

	wg.Wait()
	close(stop)
}

// BenchmarkExecute measures the per-call overhead of the breaker itself (lock
// acquisition, admit/record bookkeeping) with a trivial wrapped operation. It
// covers both hot paths: a successful call on a closed circuit, and a rejection
// while the circuit is open. The success path uses an effectively-unreachable trip
// threshold so the always-succeeding noop never trips and stays in steady state;
// the rejection path holds the circuit open for the whole run.
func BenchmarkExecute(b *testing.B) {
	noop := func() error { return nil }

	b.Run("Closed_Success", func(b *testing.B) {
		br := newOrFatal(b, cb.WithTripThreshold(1<<30)) // effectively never trips
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := br.Execute(noop); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Open_Rejection", func(b *testing.B) {
		br := newOrFatal(b, cb.WithTripThreshold(1))
		if err := br.Execute(func() error { return errors.New("boom") }); err == nil {
			b.Fatal("expected the tripping call to fail")
		}
		if s := br.State(); s != cb.Open {
			b.Fatalf("expected Open before the benchmark, got %v", s)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := br.Execute(noop); !errors.Is(err, cb.ErrOpen) {
				b.Fatalf("expected ErrOpen while open, got %v", err)
			}
		}
	})
}
