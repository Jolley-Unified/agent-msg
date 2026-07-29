package messenger

import (
	"errors"
	"fmt"
)

// Outcomes recorded in the event log. They are a small closed set on purpose: the log is
// meant to be aggregated with a one-liner, and that only works if "it was refused" reads
// the same way every time.
const (
	OutcomeDelivered = "delivered"
	OutcomeRefused   = "refused"
	OutcomeTimeout   = "timeout"
	OutcomeError     = "error"
)

// sendError tags an error with what kind of failure it was, without touching what the
// user sees. Classifying by matching on message text works right up until someone
// rewords a message, and then the log quietly starts calling refusals errors.
type sendError struct {
	outcome string
	err     error
}

func (e *sendError) Error() string { return e.err.Error() }
func (e *sendError) Unwrap() error { return e.err }

// refusedf builds a refusal: a dialog owns the keyboard, so injecting would answer a
// question meant for a human. Terminal by nature — waiting cannot change it.
func refusedf(format string, a ...any) error {
	return &sendError{outcome: OutcomeRefused, err: fmt.Errorf(format, a...)}
}

// timedOutf builds a timeout: the target never became ready inside the deadline.
func timedOutf(format string, a ...any) error {
	return &sendError{outcome: OutcomeTimeout, err: fmt.Errorf(format, a...)}
}

// outcomeOf classifies an error for the log. Anything untagged is an error, which is the
// honest default: a failure nobody thought to classify is not a success.
func outcomeOf(err error) string {
	if err == nil {
		return OutcomeDelivered
	}
	var tagged *sendError
	if errors.As(err, &tagged) {
		return tagged.outcome
	}
	return OutcomeError
}
