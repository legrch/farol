package launch

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/pkg/profile"
)

var (
	errComputerMismatch = errors.New("SETTINGS_COMPUTER_MISMATCH")
	errSettingsRead     = errors.New("SETTINGS_READ_FAILED")
)

func documentFailure(err error) error {
	switch {
	case errors.Is(err, settings.Corrupt), errors.Is(err, settings.TooLarge):
		return settings.Corrupt
	case errors.Is(err, settings.Unsafe):
		return settings.Unsafe
	case errors.Is(err, settings.RenameRequired):
		return settings.RenameRequired
	}
	return errSettingsRead
}

// Only the opening of the application can still answer the handshake. A
// failure after serving began must never read another frame.
type openingFailure struct {
	cause error
	code  string
}

func (e *openingFailure) Error() string { return e.cause.Error() }
func (e *openingFailure) Unwrap() error { return e.cause }

func refusalCode(err error) string {
	var failure *profile.Failure
	if errors.As(err, &failure) && failure != nil {
		switch failure.Code {
		case profile.Invalid, profile.Refused, profile.Unavailable, profile.Unsupported, profile.CleanupUnknown, profile.Storage, profile.Newer, profile.PathRefused, profile.DiskFull, profile.DiskQuota, profile.DiskReadOnly:
			return string(failure.Code)
		}
	}
	for _, reason := range []error{settings.Corrupt, settings.Unsafe, settings.RenameRequired, errSettingsRead, errComputerMismatch} {
		if errors.Is(err, reason) {
			return reason.Error()
		}
	}
	return "STARTUP_UNCONFIRMED"
}

// Unconfirmed marks a failure before the server could read its first frame.
func Unconfirmed(err error) error {
	return &openingFailure{cause: err, code: "STARTUP_UNCONFIRMED"}
}
