package conversation

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// The codes are the desktop app's own words.
var (
	// ErrUnavailable: no more is known. Nothing was written, except that a start
	// may have set its record aside before it failed.
	ErrUnavailable = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_FAILED")
	// ErrUnsafe and ErrCorrupt: the stored record is refused as it is, and the
	// file stays.
	ErrUnsafe  = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_UNSAFE")
	ErrCorrupt = failure.New(failure.Refused, "CHATGPT_CONVERSATION_STATE_CORRUPT")
	// ErrUnconfirmed: the record may or may not have changed. It is never
	// answered as done or as refused.
	ErrUnconfirmed = failure.New(failure.Unknown, "CHATGPT_CONVERSATION_STATE_FAILED")

	// ErrDependencies refuses a service without one of its ports.
	ErrDependencies = errors.New("the saved conversation service needs all its ports")
)

// unread is why a record was not read; nothing was written.
func unread(err error) error {
	switch {
	case errors.Is(err, repo.ErrSavedConversationUnsafe):
		return ErrUnsafe
	case errors.Is(err, repo.ErrSavedConversationCorrupt):
		return ErrCorrupt
	}
	return ErrUnavailable
}
