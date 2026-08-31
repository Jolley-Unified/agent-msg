package answerer

import (
	"errors"
	"fmt"

	"github.com/joshuajolley/agent-msg/internal/messenger"
)

// OutcomeAborted is this verb's own outcome: the answer was given up on partway through,
// with nothing selected.
//
// Distinct from a refusal, which happens before any keystroke and leaves the pane
// untouched. Both leave the modal unanswered, and the difference is what a reader of the
// log has to do next — a refusal means the request was wrong, an abort means the pane may
// need a look.
const OutcomeAborted = "aborted"

// answerError tags an error with what kind of failure it was.
//
// Classifying by matching on message text works right up until someone rewords a message,
// and then the log quietly starts calling refusals errors.
type answerError struct {
	outcome string
	err     error
}

func (e *answerError) Error() string { return e.err.Error() }
func (e *answerError) Unwrap() error { return e.err }

// refusedf builds a refusal: a rule said no before anything was pressed.
func refusedf(format string, a ...any) error {
	return &answerError{outcome: messenger.OutcomeRefused, err: fmt.Errorf(format, a...)}
}

// abortedf builds an abort: the sequence stopped partway, with nothing selected.
func abortedf(format string, a ...any) error {
	return &answerError{outcome: OutcomeAborted, err: fmt.Errorf(format, a...)}
}

// timedOutf builds a timeout: the deadline fired mid-sequence.
func timedOutf(format string, a ...any) error {
	return &answerError{outcome: messenger.OutcomeTimeout, err: fmt.Errorf(format, a...)}
}

// outcomeOf classifies an error for the log. Anything untagged is an error, which is the
// honest default: a failure nobody thought to classify is not a success.
func outcomeOf(err error) string {
	if err == nil {
		return messenger.OutcomeDelivered
	}
	var tagged *answerError
	if errors.As(err, &tagged) {
		return tagged.outcome
	}
	return messenger.OutcomeError
}
