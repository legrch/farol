package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

// Renewals are the renewal scopes of one connector slot: the one its route was
// built with, and the same once the slot started.
type Renewals struct{ Built, Renewal *Renewal }

// Session is the root's publication as the connector session asks for it: the
// gate and the approval an Open depends on, and the renewal of the slot whose
// attachment is A.
type Session[A comparable] struct {
	Publications *Service
	// Authority takes the Settings authority of one publication.
	Authority func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error)
	// Slot is the renewal scopes of an attachment that is not the zero one.
	Slot func(A) *Renewals
}

// HoldPublication serializes connector IO with publication, admission,
// renewal and retirement IO.
func (s Session[A]) HoldPublication(run func() error) error {
	if run == nil {
		return s.Publications.unavailable()
	}
	gate := s.Publications.effects
	gate.Lock()
	defer gate.Unlock()
	return run()
}

// SettingsCurrent refuses a publication without current Settings authority.
func (s Session[A]) SettingsCurrent(ctx context.Context, publication wire.Publication) error {
	if _, err := s.Authority(ctx, publication); err != nil {
		return err
	}
	// A historical lease alone cannot authorize a refresh.
	return Borrow(s.Publications).WithCurrent(ctx, func(held rules.Current) error {
		if !held.Matches(publication) || ctx.Err() != nil {
			return s.Publications.unavailable()
		}
		return nil
	})
}

// WithApproval inspects the approval behind the current Settings publication
// under its hold.
func (s Session[A]) WithApproval(ctx context.Context, publication wire.Publication, inspect func(*authority.Approval) error) error {
	current, err := s.Authority(ctx, publication)
	if err != nil {
		return err
	}
	return current.WithCurrent(ctx, inspect)
}

// RefreshApproval renews through the attached renewal, or through the owner's
// own publication when none is attached.
func (s Session[A]) RefreshApproval(ctx context.Context) error {
	return s.refresh(ctx, nil, RefreshCommand{Attached: true})
}

// AttachRenewal makes the started slot's renewal the root's current one.
func (s Session[A]) AttachRenewal(attachment A) {
	held := s.Slot(attachment)
	bound := renewing{s: s.Publications, renewal: held.Built, slot: held}
	_, _ = bound.AttachRenewal(context.Background(), AttachRenewalCommand{})
}

// DetachRenewal forgets the root renewal scope when it is the closing slot's
// own.
func (s Session[A]) DetachRenewal(attachment A) {
	var none A
	if attachment != none {
		held := s.Slot(attachment)
		s.Publications.detachRenewal(held)
	}
}

// Renew is one proactive renewal attempt, bounded to five seconds.
func (s Session[A]) Renew(ctx context.Context, attachment A) error {
	return s.refresh(ctx, s.Slot(attachment).Renewal, RefreshCommand{Bound: 5 * time.Second})
}

func (s Session[A]) refresh(ctx context.Context, renewal *Renewal, cmd RefreshCommand) error {
	_, err := For(s.Publications, renewal).refresh(ctx, cmd)
	return err
}
