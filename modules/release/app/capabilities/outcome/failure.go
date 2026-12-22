// Package outcome classifies the failures of one updater step: whether an
// effect may have happened. The updater and wait services share it.
package outcome

import (
	"context"
	"errors"

	release "github.com/legrch/farol/modules/release/domain"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
)

// Failure is the one outer failure of an updater step. Its causes stay
// private; Uncertain is the updater's own reading of them.
type Failure struct {
	uncertain bool
	cause     error
}

func (e *Failure) Error() string { return "release_closed_helper_refused_or_unknown" }

func (e *Failure) Unwrap() error { return e.cause }

// Uncertain reports whether the failure may follow an effect.
func (e *Failure) Uncertain() bool { return e.uncertain }

// Fail wraps causes in one Failure. A wrapped or joined native
// or callback failure is never downgraded to a refusal; an oversized or cyclic
// graph, a typed-nil cause and an unclassified cause are uncertain. Only the
// two context sentinels and the classified failure types can stay certain.
func Fail(uncertain bool, causes ...error) error {
	pending := append([]error(nil), causes...)
	for remaining := 128; !uncertain && len(pending) > 0; remaining-- {
		if remaining == 0 {
			uncertain = true
			break
		}
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if e == nil {
			continue
		}
		if uncertain = unknown(e); uncertain {
			break
		}
		switch f := e.(type) {
		case interface{ Unwrap() []error }:
			children := f.Unwrap()
			if len(children) > remaining {
				uncertain = true
				continue
			}
			pending = append(pending, children...)
		case interface{ Unwrap() error }:
			pending = append(pending, f.Unwrap())
		}
	}
	return &Failure{uncertain: uncertain, cause: errors.Join(causes...)}
}

func unknown(e error) bool {
	switch f := e.(type) {
	case *Failure:
		return f == nil || f.uncertain
	case *release.ProcessProbeFailure:
		return f == nil || f.Kind != release.ProcessProbeUnknown && f.Kind != release.ProcessProbeInput
	case *release.HelperRecoveryFailure:
		return f == nil || f.Uncertain || f.Internal
	case updaterdomain.Classified:
		return f.UpdaterUnknown()
	case interface{ Unwrap() []error }, interface{ Unwrap() error }:
		// An opaque wrapper may conceal a native failure beside a refusal.
		return true
	}
	return e != context.Canceled && e != context.DeadlineExceeded
}

// Join is nil without a non-nil cause, otherwise Fail.
func Join(uncertain bool, causes ...error) error {
	for _, e := range causes {
		if e != nil {
			return Fail(uncertain, causes...)
		}
	}
	return nil
}
