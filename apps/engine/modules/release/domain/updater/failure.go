package updater

import (
	"errors"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// Failure is the one outer failure of an updater step. Its causes stay
// private; Uncertain is the updater's own reading of them.
type Failure struct {
	uncertain bool
	cause     error
}

func (e *Failure) Error() string { return "release_closed_helper_refused_or_unknown" }

func (e *Failure) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Uncertain reports whether the failure may follow an effect.
func (e *Failure) Uncertain() bool { return e.uncertain }

// Fail wraps causes in one Failure. A wrapped or joined native
// or callback failure is never downgraded to a refusal; an oversized or cyclic
// graph, a typed-nil cause and an unclassified cause are uncertain. Only the
// two context sentinels and the classified failure types can stay certain.
// The domain cannot name the sentinels: interrupted answers whether a bare
// value is one of them, and nil means that none is.
func Fail(interrupted func(error) bool, uncertain bool, causes ...error) error {
	pending := append([]error(nil), causes...)
	for remaining := budget; !uncertain && len(pending) > 0; remaining-- {
		if remaining == 0 {
			uncertain = true
			break
		}
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if e == nil {
			continue
		}
		if uncertain = unknown(interrupted, e); uncertain {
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

// Verdict answers for one node of a failure graph, without unwrapping it,
// whether the node itself says the outcome is unknown. answered is false for a
// node that classifies nothing, so its causes alone decide.
func Verdict(e error) (unknown, answered bool) {
	switch f := e.(type) {
	case *Failure:
		return f == nil || f.uncertain, true
	case *release.ProcessProbeFailure:
		return f == nil || f.Kind != release.ProcessProbeUnknown && f.Kind != release.ProcessProbeInput, true
	case *release.HelperRecoveryFailure:
		return f == nil || f.Uncertain || f.Internal, true
	case Classified:
		return f.UpdaterUnknown(), true
	}
	if hollow(e) {
		return true, true
	}
	return false, false
}

func unknown(interrupted func(error) bool, e error) bool {
	if verdict, answered := Verdict(e); answered {
		return verdict
	}
	switch e.(type) {
	case interface{ Unwrap() []error }, interface{ Unwrap() error }:
		// An opaque wrapper may conceal a native failure beside a refusal.
		return true
	}
	return interrupted == nil || !interrupted(e)
}

// Join is nil without a non-nil cause, otherwise Fail.
func Join(interrupted func(error) bool, uncertain bool, causes ...error) error {
	for _, e := range causes {
		if e != nil {
			return Fail(interrupted, uncertain, causes...)
		}
	}
	return nil
}
