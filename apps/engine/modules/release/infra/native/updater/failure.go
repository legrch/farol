package updater

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// interrupted answers for the bare value whether it is one of the two context
// sentinels. Identity, never errors.Is: a value that only matches one is not it.
func interrupted(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}

// fail wraps causes in the updater's one outer failure (updaterdomain.Fail).
func fail(uncertain bool, causes ...error) error {
	return updaterdomain.Fail(interrupted, uncertain, causes...)
}

// join is nil without a non-nil cause, otherwise fail.
func join(uncertain bool, causes ...error) error {
	return updaterdomain.Join(interrupted, uncertain, causes...)
}

// coded puts the word that the caller hears before the updater's own failure.
func coded(code delivery.Code, causes ...error) error {
	return errors.Join(delivery.Refuse(code), fail(false, causes...))
}

// bound enforces the fixed absolute bound even when a context's timer or Err
// lags. A nil context or a zero bound is refused.
func bound(ctx context.Context, until time.Time, now func() time.Time) error {
	if ctx == nil || until.IsZero() {
		return fail(false)
	}
	deadline, bounded := ctx.Deadline()
	var late error
	if updaterdomain.Late(until, deadline, bounded, now) {
		late = context.DeadlineExceeded
	}
	return join(false, ctx.Err(), context.Cause(ctx), late)
}
