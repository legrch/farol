package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// readbackBound bounds the independent readback of one acknowledged renewal.
const readbackBound = 5 * time.Second

// Refusal is a refusal made before the call claimed or wrote anything, so its
// caller knows the request had no effect. It keeps the cause's text, identity
// and classification.
type Refusal struct{ Cause error }

func (r *Refusal) Error() string { return r.Cause.Error() }

// Unwrap exposes the cause.
func (r *Refusal) Unwrap() error { return r.Cause }

// Uncertain is a failure of an unknown root: whatever its cause says, an earlier
// or this call's own write has no confirmed outcome. Claimed reports that this
// call had claimed its own write: without it the call itself changed nothing.
type Uncertain struct {
	Cause   error
	Claimed bool
}

func (u *Uncertain) Error() string { return u.Cause.Error() }

// Unwrap exposes the cause.
func (u *Uncertain) Unwrap() error { return u.Cause }

// disclosed types the failure of one call. Every failure of an unknown root is
// Uncertain, and one that claimed and wrote nothing is a Refusal. A failure
// after the claim on a known root, and a cause that reports an unknown effect,
// keep their own classification. It takes R.
func (s *Service) disclosed(claimed bool, err error) error {
	if err == nil {
		return nil
	}
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown {
		return &Uncertain{Cause: err, Claimed: claimed}
	}
	if claimed || failure.Marked(err) {
		return err
	}
	return &Refusal{Cause: err}
}

// renewing is the root with one renewal bound to a call. The renewal holds a
// live owner admission, so no command carries it.
type renewing struct {
	s       *Service
	renewal *Renewal
	slot    *Renewals // set only when attaching a started slot
}

// For binds renewal to s. A nil renewal names none.
func For(s *Service, renewal *Renewal) renewing { return renewing{s: s, renewal: renewal} }

// Refresh is Service.Refresh for the bound renewal, which Attached overrides. A
// nil bound renewal refreshes the owner's own publication.
func (r renewing) Refresh(ctx context.Context, cmd RefreshCommand) (*RefreshResult, error) {
	return r.s.refreshOnce(ctx, cmd, r.renewal)
}

// Attached renews the publication attached at call time, falling back to the
// root's own publication when the root has no attached connector.
func Attached(root *Service) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := root.Refresh(ctx, RefreshCommand{Attached: true})
		return err
	}
}

// BeforeAdmission refreshes the exact renewal bound to the connector slot.
func (r renewing) BeforeAdmission(ctx context.Context) error {
	_, err := r.Refresh(ctx, RefreshCommand{})
	return err
}
