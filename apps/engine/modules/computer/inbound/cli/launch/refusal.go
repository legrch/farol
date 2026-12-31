package launch

import (
	"errors"
	"syscall"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	nativeprofile "github.com/legrch/farol/pkg/profile"
)

// Only the opening of the application can still answer the handshake. A
// failure after serving began must never read another frame.
type openingFailure struct {
	cause error
	code  string
}

func (e *openingFailure) Error() string {
	return e.cause.Error()
}

func (e *openingFailure) Unwrap() error { return e.cause }

func (e *openingFailure) Kind() failure.Kind {
	if e.code == "STARTUP_UNCONFIRMED" || e.code == string(nativeprofile.CleanupUnknown) {
		return failure.Unknown
	}
	return failure.Refused
}

func refusalCode(err error) string {
	switch {
	case errors.Is(err, nativeprofile.CleanupUnknown):
		return string(nativeprofile.CleanupUnknown)
	case failure.Marked(err):
		return "STARTUP_UNCONFIRMED"
	case errors.Is(err, syscall.EWOULDBLOCK):
		return "PROFILE_IN_USE"
	}
	var problem *nativeprofile.Failure
	if errors.As(err, &problem) && problem != nil {
		switch problem.Code {
		case nativeprofile.Invalid, nativeprofile.Refused, nativeprofile.Unavailable, nativeprofile.Unsupported, nativeprofile.Storage, nativeprofile.Newer, nativeprofile.PathRefused, nativeprofile.DiskFull, nativeprofile.DiskQuota, nativeprofile.DiskReadOnly:
			return string(problem.Code)
		}
	}
	for _, reason := range []error{settings.Corrupt, settings.Unsafe, settings.RenameRequired, profile.SettingsUnread, profile.ComputerMismatch, profile.Invalid, profile.Storage} {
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
