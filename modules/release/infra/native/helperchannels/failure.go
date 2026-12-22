package helperchannels

import (
	"context"
	"errors"
	"time"
)

// Failure codes are stable transport outcomes. Uncertain means an ACK may have
// been exposed, its close could not be confirmed, constructor cleanup failed,
// or original uncertainty cannot be excluded within bounded cause inspection.
// False never permits another attempt: even invalid/canceled calls consume
// their channel's one attempt.
// Continuation failures never return bytes or authorize an application effect.
type Failure struct {
	Code      string
	Uncertain bool
	// CleanupUnconfirmed is independent of ACK exposure. A failed owned close
	// proves neither that the description remains open nor that it is closed.
	CleanupUnconfirmed bool
	cause              error
	nativeFailed       bool
}

func (f *Failure) Error() string { return f.Code }

func (f *Failure) Unwrap() error { return f.cause }

// UpdaterUnknown classifies the failure for the release updater: nil,
// uncertain and unconfirmed-cleanup failures are unknown
// (port.UpdaterClassified). A channel failure is never a clean refusal.
func (f *Failure) UpdaterUnknown() bool { return f == nil || f.Uncertain || f.CleanupUnconfirmed }

func failure(code string, uncertain bool, causes ...error) error {
	f := &Failure{Code: "helper_channels_" + code, Uncertain: uncertain, cause: errors.Join(causes...)}
	pending := append([]error(nil), causes...)
	for remaining := 128; len(pending) > 0; remaining-- {
		if remaining == 0 {
			f.Uncertain = true
			break
		}
		cause := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if cause == nil {
			continue
		}
		if prior, ok := cause.(*Failure); ok {
			f.Uncertain = f.Uncertain || prior.Uncertain
			f.CleanupUnconfirmed = f.CleanupUnconfirmed || prior.CleanupUnconfirmed
			f.nativeFailed = f.nativeFailed || prior.nativeFailed
		}
		switch e := cause.(type) {
		case interface{ Unwrap() []error }:
			children := e.Unwrap()
			if len(children) > remaining {
				f.Uncertain = true
				continue
			}
			pending = append(pending, children...)
		case interface{ Unwrap() error }:
			pending = append(pending, e.Unwrap())
		}
	}
	return f
}

func ioFailure(code string, uncertain bool, controlErr, nativeErr error, causes ...error) error {
	causes = append(causes, controlErr, nativeErr)
	f := failure(code, uncertain, causes...).(*Failure)
	f.nativeFailed = f.nativeFailed || controlErr != nil || nativeErr != nil && !retryable(nativeErr)
	return f
}

func cleanupFailure(code string, uncertain bool, prior, closeErr error) error {
	f := failure(code, uncertain, prior, closeErr).(*Failure)
	f.CleanupUnconfirmed = true
	return f
}

// Preserve both context notification and an elapsed absolute boundary, even if
// the context timer has not delivered yet. Causes never enter public Error().
func boundCauses(ctx context.Context, until time.Time) error {
	var causes []error
	if ctx != nil {
		causes = append(causes, ctx.Err(), context.Cause(ctx))
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			causes = append(causes, context.DeadlineExceeded)
		}
	}
	if !until.IsZero() && !time.Now().Before(until) {
		causes = append(causes, context.DeadlineExceeded)
	}
	return errors.Join(causes...)
}

func retainBounds(prior error, code string, uncertain bool, ctx context.Context, until time.Time) error {
	if code == "" {
		return prior
	}
	if prior == nil {
		return failure(code, uncertain, boundCauses(ctx, until))
	}
	f := *prior.(*Failure)
	f.Uncertain = f.Uncertain || uncertain
	f.cause = errors.Join(prior, boundCauses(ctx, until))
	return &f
}

func mergeFailures(primary, other error) error {
	if primary == nil {
		return other
	}
	if other == nil {
		return primary
	}
	f := *primary.(*Failure)
	f.cause = errors.Join(primary, other)
	prior := other.(*Failure)
	f.Uncertain = f.Uncertain || prior.Uncertain
	f.CleanupUnconfirmed = f.CleanupUnconfirmed || prior.CleanupUnconfirmed
	f.nativeFailed = f.nativeFailed || prior.nativeFailed
	return &f
}

func retainedFailure(err error) error {
	f, ok := err.(*Failure)
	if !ok || !f.nativeFailed && !f.CleanupUnconfirmed {
		return nil
	}
	return err
}
