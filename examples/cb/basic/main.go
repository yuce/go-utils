// Command basic demonstrates the cb circuit breaker end to end: a breaker
// wrapping an unreliable dependency trips open after repeated failures, rejects
// calls while it is open, then probes and closes again once the dependency
// recovers. Run it with:
//
//	go run ./examples/cb/basic
package main

import (
	"errors"
	"fmt"
	"time"

	cb "github.com/yuce/go-utils/cb"
)

func main() {
	// Trip after 3 failures and stay open for 1s before allowing a probe. The
	// cooldown is deliberately short to keep this demo quick; a real service
	// would typically use a longer one.
	breaker, err := cb.New(
		cb.WithTripThreshold(3),
		cb.WithCooldown(time.Second),
	)
	if err != nil {
		panic(err) // only returned for an invalid configuration
	}

	// flaky stands in for an unreliable dependency: it fails on the first three
	// calls, then recovers.
	calls := 0
	flaky := func() error {
		calls++
		if calls <= 3 {
			return errors.New("dependency down")
		}
		return nil
	}

	// Try the dependency repeatedly. While the circuit is open, Execute rejects
	// immediately with ErrOpen without calling flaky; once the cooldown elapses a
	// probe runs, and when it succeeds the circuit closes and normal calls resume.
	for i := 1; i <= 8; i++ {
		err := breaker.Execute(flaky)
		fmt.Printf("attempt %d (circuit %-9s): ", i, stateName(breaker.State()))
		switch {
		case errors.Is(err, cb.ErrOpen):
			fmt.Println("rejected — circuit is open")
		case err != nil:
			fmt.Printf("dependency error: %v\n", err)
		default:
			fmt.Println("ok")
		}
		time.Sleep(600 * time.Millisecond) // let the cooldown elapse between attempts
	}
}

// stateName renders a cb.State for display. cb.State has no String method, so this
// keeps the example self-contained without touching the cb package.
func stateName(s cb.State) string {
	switch s {
	case cb.Closed:
		return "closed"
	case cb.Open:
		return "open"
	case cb.HalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}
