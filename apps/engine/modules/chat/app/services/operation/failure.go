package operation

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// The failures this service decides; a step the rules refuse fails with the
// domain's errors. The codes are the desktop app's own words.
var (
	// ErrUnavailable: nothing was written, and no more is known.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED")
	// errUnsafe and errCorrupt: the stored ledger is refused as it is.
	errUnsafe  = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_UNSAFE")
	errCorrupt = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_CORRUPT")
	// errExcluded reports lost or unavailable admission.
	errExcluded = failure.New(failure.Refused, "CHATGPT_TASK_PROMOTION_PENDING")
	// errUnconfirmed: the record may be stored, or what is stored may not
	// survive a crash. It is never answered as done or as refused.
	errUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")

	// errDependencies refuses a service without one of its ports.
	errDependencies = errors.New("the operation service needs all its ports")
)

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repo.ErrOperationUnsafe):
		return errUnsafe
	case errors.Is(err, repo.ErrOperationCorrupt):
		return errCorrupt
	}
	return ErrUnavailable
}

// unsaved is why a record was certainly not replaced.
func unsaved(err error) error {
	if errors.Is(err, client.ErrLeaseLost) {
		return errExcluded
	}
	return ErrUnavailable
}
