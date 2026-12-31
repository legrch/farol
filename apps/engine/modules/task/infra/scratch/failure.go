package scratch

import (
	"errors"

	"github.com/legrch/farol/pkg/profile"
)

// Code is the path-free classification of a scratch refusal or failure.
type Code string

func (c Code) Error() string {
	return string(c)
}

const (
	Invalid      Code = "TASK_READ_SCRATCH_INVALID"
	Refused      Code = "TASK_READ_SCRATCH_REFUSED"
	Unavailable  Code = "TASK_READ_SCRATCH_UNAVAILABLE"
	Unsupported  Code = "TASK_READ_SCRATCH_UNSUPPORTED"
	Changed      Code = "TASK_READ_SCRATCH_CHANGED"
	NonEmpty     Code = "TASK_READ_SCRATCH_NONEMPTY"
	JoinMissing  Code = "TASK_READ_SCRATCH_JOIN_MISSING"
	Closed       Code = "TASK_READ_SCRATCH_CLOSED"
	CloseUnknown Code = "TASK_READ_SCRATCH_CLOSE_UNKNOWN"
)

// Failures are classified, path-free and nonretryable. CloseUnknown concerns
// original descriptor release only; it never licenses another close or cleanup.
type Failure struct{ Code Code }

func (f *Failure) Error() string {
	return string(f.Code)
}

func (f *Failure) Unwrap() error { return f.Code }

func (f *Failure) Retry() string { return "never" }

func (f *Failure) OutcomeUnknown() bool {
	return f.Code == CloseUnknown
}

func fail(c Code) error {
	return &Failure{Code: c}
}

func classify(err error) error {
	var own *Failure
	if errors.As(err, &own) {
		return fail(own.Code)
	}
	var p *profile.Failure
	if errors.As(err, &p) {
		switch p.Code {
		case profile.Refused:
			return fail(Refused)
		case profile.CleanupUnknown:
			return fail(CloseUnknown)
		}
	}
	return fail(Unavailable)
}
