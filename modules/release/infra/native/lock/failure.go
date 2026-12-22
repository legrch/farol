//go:build linux || darwin

package lock

import (
	"context"
	"errors"
)

// Failure has closed outer text and preserves exact underlying causes. Internal
// distinguishes native/opaque failures from inspected refusals. Uncertain means
// a private create effect, its persistence, or owned-description cleanup may be
// unknown. It must not be interpreted as authorization to retry or remove a file.
type Failure struct {
	Code                string
	Internal, Uncertain bool
	cause               error
}

func (f *Failure) Error() string {
	if f == nil || !closedCode(f.Code) {
		return "lock_io"
	}
	return f.Code
}

func (f *Failure) Unwrap() error {
	if f == nil {
		return nil
	}
	return f.cause
}

// UpdaterUnknown classifies the failure for the release updater: nil,
// internal and uncertain failures are unknown (updaterdomain.Classified).
func (f *Failure) UpdaterUnknown() bool { return f == nil || f.Uncertain || f.Internal }

// UpdaterRefusal is an inspected refusal whose code is its own canonical
// text, never lock_io (updaterdomain.ClassifiedRefusal).
func (f *Failure) UpdaterRefusal() (phase, code string, ok bool) {
	if f == nil || f.Internal || f.Uncertain || f.Error() != f.Code || f.Code == "lock_io" {
		return "", "", false
	}
	return "refused", f.Code, true
}

func closedCode(s string) bool {
	switch s {
	case "lock_input", "lock_io", "lock_cleanup", "lock_callback", "lock_closed", "lock_canceled", "lock_deadline",
		"lock_parent_type", "lock_parent_changed", "lock_type", "lock_replaced", "lock_lost", "update_busy",
		"owner_lease_type", "owner_lease_replaced", "owner_lease_lost", "owner_lease_held":
		return true
	}
	return false
}

func refusal(code string) error { return &Failure{Code: code} }

func native(err error) error {
	if err == nil {
		return nil
	}
	return &Failure{Code: "lock_io", Internal: true, cause: err}
}

// classify accepts only exact context sentinels and well-formed direct Failure
// values. Matching an opaque wrapper/join against cancellation cannot downgrade
// an unknown callback or infrastructure failure.
func classify(err error) (string, bool, bool) {
	if err == context.Canceled {
		return "lock_canceled", false, false
	}
	if err == context.DeadlineExceeded {
		return "lock_deadline", false, false
	}
	if f, ok := err.(*Failure); ok && f != nil && closedCode(f.Code) {
		if (f.Code == "lock_io" || f.Code == "lock_cleanup" || f.Code == "lock_callback") && !f.Internal {
			return "lock_io", true, f.Uncertain
		}
		if f.Code == "lock_cleanup" && !f.Uncertain {
			return "lock_io", true, true
		}
		return f.Code, f.Internal, f.Uncertain
	}
	return "lock_io", true, false
}

func combine(all ...error) error {
	var causes []error
	code, internal, uncertain := "", false, false
	for _, err := range all {
		if err == nil {
			continue
		}
		c, i, u := classify(err)
		if code == "" || i && !internal {
			code = c
		}
		internal, uncertain = internal || i, uncertain || u
		causes = append(causes, err)
	}
	if len(causes) == 0 {
		return nil
	}
	return &Failure{Code: code, Internal: internal, Uncertain: uncertain, cause: errors.Join(causes...)}
}
