
# Circuit breaker (`cb`)

`cb` is a thread-safe circuit breaker that protects callers from repeatedly
invoking a failing dependency. After a configurable number of failures it trips
**open**, rejecting calls immediately with `cb.ErrOpen`; once a cooldown elapses
it admits cautious **half-open** probes, and closes again when enough probes
succeed.

All methods are safe for concurrent use by any number of goroutines.

## States

```
Closed  ── N failures ──▶  Open  ── cooldown elapsed ──▶  HalfOpen
    ▲                                            │               │
    │              M successful probes           │        probe fails
    └────────────────────────────────────────────┘◀──────────────┘
```

## Usage

Create a breaker with defaults (trip after 5 failures, 30s cooldown, close after
1 successful probe) or customize it with the `With*` options:

```go
breaker, err := cb.New(
    cb.WithTripThreshold(3),      // failures before tripping open
    cb.WithCooldown(time.Second), // how long to stay open before probing
)
if err != nil {
    // only returned for an invalid configuration
}
```

Wrap your dependency call with `Execute`. While the circuit is open, `Execute`
returns `cb.ErrOpen` without calling the function:

```go
err := breaker.Execute(func() error {
    return client.Call(ctx)
})
if errors.Is(err, cb.ErrOpen) {
    // serve a fallback; the dependency call was not attempted
}
```

For operations that return a value, use `ExecuteValue`, which returns the zero
value of `T` and `cb.ErrOpen` while open:

```go
user, err := breaker.ExecuteValue(func() (User, error) {
    return client.GetUser(ctx, id)
})
```

Context-aware variants — `ExecuteCtx` and `ExecuteValueCtx` — pass the context
through to your function; the breaker itself never inspects or cancels on it.

Inspect the current state with `State()` (returns `cb.Closed`, `cb.Open`, or
`cb.HalfOpen`) and force-close the circuit from any state with `Reset()`.

## Retries

By default each `Execute` call invokes your function exactly once. To absorb
short-lived faults (network blips, connection resets) you can enable per-call
retries with exponential backoff. All four `Execute` variants honor these options:

```go
breaker, err := cb.New(
    cb.WithMaxRetries(3),                 // up to 3 retries after the initial call (4 invocations total)
    cb.WithRetryBackoff(50*time.Millisecond, 2.0, 5*time.Second), // base delay, multiplier, cap
    cb.WithRetryJitter(0.5),              // optional: ±25% randomization of each delay
    cb.WithRetryPredicate(isTransient),   // optional: only retry errors for which this returns true
)
```

Defaults when you set only `cb.WithMaxRetries(n)`: base delay 50ms, multiplier
2.0, cap 5s, no jitter, and a predicate that retries on every error.

**How retries interact with the breaker.** A single `Execute` call records exactly
one outcome — the *final* result — regardless of how many internal attempts ran.
Retries therefore never accelerate tripping: with `WithTripThreshold(2)` and
`WithMaxRetries(3)`, a call that fails all 4 internal invocations counts as one
failure toward the threshold, not four. A half-open probe that retries internally
still counts as exactly one probe.

**Stopping early.** Retries stop (and the last error is returned unchanged) when:
the operation succeeds; an attempt returns an error matching `cb.ErrSkipRetry`
(via `errors.Is`) — use this when your function knows a retry cannot succeed, e.g.
a permanent "invalid argument"; or the configured predicate reports the error as
non-retryable. `ErrSkipRetry` takes precedence over the predicate.

**Context cancellation.** In the `*Ctx` variants a cancelled context aborts an
in-flight backoff wait immediately; the call returns `ctx.Err()` and the outcome
is recorded as a failure. The non-context variants have no cancellation point and
run their retry sequence to completion.

```go
err := breaker.Execute(func() error {
    return client.Call(ctx)
})
if errors.Is(err, cb.ErrSkipRetry) {
    // the dependency gave a definitive answer; no retry was attempted
}
```

## Example

A runnable demo of the full lifecycle — trip, reject, probe, recover — lives in
[`examples/cb/basic`](../examples/cb/basic):

```console
$ go run ./examples/cb/basic
attempt 1 (circuit closed   ): dependency error: dependency down
attempt 2 (circuit closed   ): dependency error: dependency down
attempt 3 (circuit open     ): dependency error: dependency down
attempt 4 (circuit open     ): rejected — circuit is open
attempt 5 (circuit closed   ): ok
attempt 6 (circuit closed   ): ok
...
```
