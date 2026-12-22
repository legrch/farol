package update

import "errors"

// The closed set of errors of this service. A caller that gave up gets its own
// context error instead. None carries content.
var (
	// ErrUnavailable refuses work after the desktop channel was lost. Only a new
	// service serves again.
	ErrUnavailable = errors.New("update_unavailable")
	// ErrClosed ends the consumer: the updater drained and nothing is queued.
	ErrClosed = errors.New("update_closed")
	// ErrOccupied refuses a second consumer of the effects.
	ErrOccupied = errors.New("update_consumer_occupied")
	// ErrFailed is a command the rules ended as failed.
	ErrFailed = errors.New("update_command_failed")
	// ErrUnconfirmed is a drained Close that cannot confirm an abandoned write.
	ErrUnconfirmed = errors.New("update_close_unconfirmed")
)
