package profile

import "errors"

// Code is the classified, path-free outcome of a profile qualification.
type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid        Code = "PROFILE_BINDING_INVALID"
	Refused        Code = "PROFILE_ROOT_REFUSED"
	Unavailable    Code = "PROFILE_ROOT_UNAVAILABLE"
	Unsupported    Code = "PROFILE_NATIVE_UNSUPPORTED"
	CleanupUnknown Code = "PROFILE_CLEANUP_UNKNOWN"
)

// Failure contains no path or raw OS diagnostic. CleanupUnknown concerns
// only owned descriptors, never module publication/unknown markers. Every result
// is nonretryable; changing roots, recovering state or reopening is not licensed.
type Failure struct{ Code Code }

func (f *Failure) Error() string { return string(f.Code) }
func (f *Failure) Unwrap() error { return f.Code }
func (f *Failure) Retry() string { return "never" }
func (f *Failure) OutcomeUnknown() bool {
	return f.Code == CleanupUnknown
}

// Fail returns the classified failure for code.
func Fail(code Code) error { return &Failure{Code: code} }

func classify(err error) error {
	var failure *Failure
	if errors.As(err, &failure) && failure != nil {
		switch failure.Code {
		case Invalid, Refused, Unavailable, Unsupported, CleanupUnknown:
			return Fail(failure.Code)
		}
	}
	return Fail(Unavailable)
}
