package cb

import (
	"errors"
	"fmt"
)

// ErrOpen is returned by the Execute methods when the circuit is open and the
// call is rejected without invoking the operation.
var ErrOpen = errors.New("cb: circuit is open")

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
