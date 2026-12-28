package publication

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	Authority func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error)
	// Slot is the renewal scopes of an attachment that is not the zero one.
	Slot func(A) *Renewals
}

// HoldPublication runs fn while the root's effects gate is held, so connector
// publication IO is serialized with the root's host admission paths.
func (s Session[A]) HoldPublication(fn func() error) error {
	_, err := s.Publications.HoldEffects(context.Background(), HoldEffectsCommand{Run: fn})
	return err
}

// SettingsCurrent refuses a publication without current Settings authority.
func (s Session[A]) SettingsCurrent(ctx context.Context, publication connector.Publication) error {
	_, err := s.Authority(ctx, publication)
	return err
}

// WithApproval inspects the approval behind the current Settings publication
// under its hold.
func (s Session[A]) WithApproval(ctx context.Context, publication connector.Publication, inspect func(*authority.Approval) error) error {
	current, err := s.Authority(ctx, publication)
	if err != nil {
		return err
	}
	return current.WithCurrent(ctx, inspect)
}

// RefreshApproval renews through the attached renewal, or through the owner's
// own publication when none is attached.
func (s Session[A]) RefreshApproval(ctx context.Context) error {
	return s.refresh(ctx, RefreshCommand{Attached: true})
}

// RefreshSlotApproval renews through the slot's own renewal.
func (s Session[A]) RefreshSlotApproval(ctx context.Context, attachment A) error {
	return s.refresh(ctx, RefreshCommand{Renewal: s.Slot(attachment).Renewal})
}

// AttachRenewal makes the started slot's renewal the root's current one.
func (s Session[A]) AttachRenewal(attachment A) {
	held := s.Slot(attachment)
	_, _ = s.Publications.AttachRenewal(context.Background(), AttachRenewalCommand{Renewal: held.Built, Attached: func() { held.Renewal = held.Built }})
}

// DetachRenewal forgets the root renewal scope when it is the closing slot's
// own.
func (s Session[A]) DetachRenewal(attachment A) {
	var none A
	if attachment != none {
		held := s.Slot(attachment)
		_, _ = s.Publications.DetachRenewal(context.Background(), DetachRenewalCommand{Attached: func() *Renewal { return held.Renewal }})
	}
}

// Renew is one proactive renewal attempt, bounded to five seconds.
func (s Session[A]) Renew(ctx context.Context, attachment A) error {
	return s.refresh(ctx, RefreshCommand{Renewal: s.Slot(attachment).Renewal, Bound: 5 * time.Second})
}

func (s Session[A]) refresh(ctx context.Context, cmd RefreshCommand) error {
	_, err := s.Publications.Refresh(ctx, cmd)
	return err
}
