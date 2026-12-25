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
	// ErrUnsafe and ErrCorrupt: the stored ledger is refused as it is.
	ErrUnsafe  = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_UNSAFE")
	ErrCorrupt = failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_CORRUPT")
	// ErrExcluded: an update holds the admission lease or took it over, or the
	// lease cannot be used.
	ErrExcluded = failure.New(failure.Refused, "CHATGPT_TASK_PROMOTION_PENDING")
	// ErrHistory: the history of deep tests cannot take another attempt.
	ErrHistory = failure.New(failure.Refused, "DEEP_TEST_UNAVAILABLE")
	// ErrRecovery: the history of deep tests cannot be read back.
	ErrRecovery = failure.New(failure.Refused, "DEEP_TEST_RECOVERY_UNAVAILABLE")
	// ErrUnconfirmed: the record may be stored, or what is stored may not
	// survive a crash. It is never answered as done or as refused.
	ErrUnconfirmed = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED")

	// ErrDependencies refuses a service without one of its ports.
	ErrDependencies = errors.New("the operation service needs all its ports")
)

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repo.ErrOperationUnsafe):
		return ErrUnsafe
	case errors.Is(err, repo.ErrOperationCorrupt):
		return ErrCorrupt
	}
	return ErrUnavailable
}

// unsaved is why a record was certainly not replaced.
func unsaved(err error) error {
	if errors.Is(err, client.ErrLeaseLost) {
		return ErrExcluded
	}
	return ErrUnavailable
}
