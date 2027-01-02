package fault

import (
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// CommitFailure preserves the distinction between an unavailable owner and a
// possibly published authority update. Its Error text uses the existing safe
// refusal vocabulary; Is/As retain causes, which must not be logged. It never
// authorizes automatic replay.
type CommitFailure struct {
	Unknown bool
	cause   error
}

// Unknown is a failure after an effect that may have happened.
func Unknown(cause error) *CommitFailure {
	return &CommitFailure{
		Unknown: true,
		cause:   cause,
	}
}

func (e *CommitFailure) Error() string {
	return Unavailable().Error()
}

func (e *CommitFailure) Unwrap() error {
	return errors.Join(Unavailable(), e.cause)
}

// Kind is Unknown for a possibly published update, so it is never reported as a
// refusal, and Refused otherwise to keep the wire status refused with
// COMPUTER_AUTHORITY_STORE_UNAVAILABLE; changing that to Unavailable is a
// separate error-migration decision.
func (e *CommitFailure) Kind() kernel.Kind {
	if e == nil || e.Unknown {
		return kernel.Unknown
	}
	return kernel.Refused
}

// OutcomeUnknown reports an error whose effect may have happened.
func OutcomeUnknown(err error) bool {
	var failure *CommitFailure
	return errors.As(err, &failure) && failure.Unknown
}
