package cb

import (
	"errors"
	"fmt"
)

// ErrOpen is returned by the Execute methods when the circuit is open and the
// call is rejected without invoking the operation.
var ErrOpen = errors.New("cb: circuit is open")

// ErrSkipRetry stops the retry loop when an attempt's returned error matches it
// (via errors.Is). Wrap or return it to signal that no further retries can
// succeed for this call, e.g.:
//
//	if errors.Is(depErr, ErrNotFound) {
//	    return fmt.Errorf("cb: %w: %v", cb.ErrSkipRetry, depErr)
//	}
//
// The error is returned to the caller unchanged (still matching ErrSkipRetry)
// and recorded as a failure. It takes precedence over WithRetryPredicate.
var ErrSkipRetry = errors.New("cb: retry skipped")

// InvalidOptionError describes an invalid configuration value passed to New.
type InvalidOptionError struct {
	Name   string // option name, e.g. "TripThreshold"
	Value  any    // the offending value
	Reason string // why the value is invalid
}

// Error implements the error interface.
func (e *InvalidOptionError) Error() string {
	return fmt.Sprintf("cb: invalid option %s: %v (%s)", e.Name, e.Value, e.Reason)
}
