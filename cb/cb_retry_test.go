package cb

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// sleepRecorder captures backoff delays without real sleeping. It is used via
// withSleepOption so tests can assert on the number and magnitude of waits.
type sleepRecorder struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (s *sleepRecorder) Sleep(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delays = append(s.delays, d)
}

// withSleepOption exposes the unexported withSleep option to the external test
// package, which cannot reference it directly. It exists solely for tests that
// need to observe backoff delays without real sleeping.
func withSleepOption(fn func(time.Duration)) Option {
	return withSleep(fn)
}

// newOrFatal builds a breaker and fails the test if New returns an error.
// (Local copy of the external-package helper, which is not visible here.)
func newOrFatal(t *testing.T, opts ...Option) *CircuitBreaker {
	t.Helper()
	b, err := New(opts...)
	if err != nil {
		t.Fatalf("New(%v) returned unexpected error: %v", opts, err)
	}
	return b
}

// TestBackoffDelay_Schedule verifies the exact exponential schedule: the delay
// before retry k is min(B * M^(k-1), Cap). (spec scenarios 15, 16)
func TestBackoffDelay_Schedule(t *testing.T) {
	cfg := breakerConfig{backoffBase: 100 * time.Millisecond, backoffMult: 2.0, backoffMax: 350 * time.Millisecond}

	want := []time.Duration{
		100 * time.Millisecond, // k=1: B
		200 * time.Millisecond, // k=2: B*M
		350 * time.Millisecond, // k=3: B*M^2 = 400ms capped to Cap
		350 * time.Millisecond, // k=4: stays capped
	}
	for k, w := range want {
		if got := cfg.backoffDelay(k + 1); got != w {
			t.Errorf("backoffDelay(%d) = %v, want %v", k+1, got, w)
		}
	}
}

// TestExecute_Retry_BackoffDelays verifies the waits actually performed between
// attempts follow the exponential schedule. (spec scenario 15)
func TestExecute_Retry_BackoffDelays(t *testing.T) {
	rec := &sleepRecorder{}
	b := newOrFatal(
		t,
		WithTripThreshold(1<<30), // effectively never trips
		WithMaxRetries(4),
		WithRetryBackoff(100*time.Millisecond, 2.0, time.Second),
		withSleepOption(rec.Sleep),
	)

	err := b.Execute(func() error { return errors.New("always fails") })
	if err == nil {
		t.Fatal("expected an error from the always-failing f")
	}

	// MaxRetries=4 → 5 invocations of f, with a wait after each of the first 4 failures (k=1..4).
	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond}
	if len(rec.delays) != len(want) {
		t.Fatalf("expected %d backoff waits, got %d: %v", len(want), len(rec.delays), rec.delays)
	}
	for i, w := range want {
		if rec.delays[i] != w {
			t.Errorf("wait %d = %v, want %v", i+1, rec.delays[i], w)
		}
	}
}

// TestExecute_Retry_BackoffCap verifies no single delay exceeds the configured cap.
// (spec scenario 16)
func TestExecute_Retry_BackoffCap(t *testing.T) {
	rec := &sleepRecorder{}
	b := newOrFatal(
		t,
		WithTripThreshold(1<<30),
		WithMaxRetries(4),
		WithRetryBackoff(100*time.Millisecond, 10.0, 250*time.Millisecond), // 100, 1000→cap, 10000→cap
		withSleepOption(rec.Sleep),
	)

	_ = b.Execute(func() error { return errors.New("always fails") })

	want := []time.Duration{100 * time.Millisecond, 250 * time.Millisecond, 250 * time.Millisecond, 250 * time.Millisecond} // k=4 also capped
	if len(rec.delays) != len(want) {
		t.Fatalf("expected %d backoff waits, got %d: %v", len(want), len(rec.delays), rec.delays)
	}
	for i, w := range want {
		if rec.delays[i] > 250*time.Millisecond {
			t.Errorf("wait %d = %v exceeds the 250ms cap", i+1, rec.delays[i])
		}
		if rec.delays[i] != w {
			t.Errorf("wait %d = %v, want %v", i+1, rec.delays[i], w)
		}
	}
}

// TestExecute_Retry_JitterBounds verifies that with jitter j each delay lies in
// [d*(1-j/2), d*(1+j/2)] where d is the uncapped exponential delay. (spec scenario 17)
func TestExecute_Retry_JitterBounds(t *testing.T) {
	const (
		base     = 100 * time.Millisecond
		mult     = 2.0
		jitter   = 1.0
		maxRetry = 4 // waits k=1..4: nominal 100ms, 200ms, 400ms, 800ms (cap high enough not to bind)
		iters    = 50
	)

	for i := range iters {
		rec := &sleepRecorder{}
		b := newOrFatal(
			t,
			WithTripThreshold(1<<30),
			WithMaxRetries(maxRetry),
			WithRetryBackoff(base, mult, time.Hour),
			WithRetryJitter(jitter),
			withSleepOption(rec.Sleep),
		)

		_ = b.Execute(func() error { return errors.New("always fails") })

		if len(rec.delays) != maxRetry { // wait after each of the first R failures
			t.Fatalf("iteration %d: expected %d waits, got %d", i, maxRetry, len(rec.delays))
		}
		for k, d := range rec.delays { // k=0 → retry 1 (nominal base*mult^0)
			nominal := float64(base) * pow(mult, k)
			lo := nominal * (1 - jitter/2)
			hi := nominal * (1 + jitter/2)
			if fd := float64(d); fd < lo || fd > hi {
				t.Fatalf("iteration %d: wait %d = %.3fms outside [%.3f, %.3f]ms (nominal %.3fms)", i, k+1, ms(fd), ms(lo), ms(hi), ms(nominal))
			}
		}
	}
}

// pow is a small local helper to avoid importing math in the test file.
func pow(base float64, exp int) float64 {
	r := 1.0
	for range exp {
		r *= base
	}
	return r
}

func ms(d float64) float64 { return d / float64(time.Millisecond) }
