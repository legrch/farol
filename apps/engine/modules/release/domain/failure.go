package domain

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// HelperRecoveryFailure classifies an original helper refusal or a retained
// native/internal outcome. Cause preserves dependency provenance without putting
// private paths, bytes or syscall messages into Error's safe closed text.
type HelperRecoveryFailure struct {
	Code, Phase         string
	Internal, Uncertain bool
	Cause               error
}

func (*HelperRecoveryFailure) Error() string { return "helper_recovery_failure" }

func (f *HelperRecoveryFailure) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.Cause
}

// Kind classifies the failure for the kernel walk with the existing flags:
// nil or Uncertain is Unknown, Internal is Failed (a certain native or internal
// outcome that is no clean refusal) and anything else is an original refusal.
// Phase records where the failure happened; it does not change the kind.
func (f *HelperRecoveryFailure) Kind() failure.Kind {
	switch {
	case f == nil || f.Uncertain:
		return failure.Unknown
	case f.Internal:
		return failure.Failed
	default:
		return failure.Refused
	}
}
