package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Session is the root's publication as the connector session asks for it: the
// gate and the approval an Open depends on, and the renewal of the slot whose
// attachment is A.
type Session[A comparable] struct {
	Publications *Capability
	// Waits keeps Claude withdrawal behind a publication until its write settles.
	// The local guard, commands and launch are closed and no owner waits for Stop.
	Waits bool
	// Projection narrows the approval inspected by this slot after renewal.
	Projection capabilityport.ApprovalProjection
	// Authority takes the Settings authority of one publication.
	Authority func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error)
	// Slot is the renewal scopes of an attachment that is not the zero one.
	Slot func(A) *Renewals
}

// HoldPublication serializes connector IO with publication, admission,
// renewal and retirement IO.
func (s Session[A]) HoldPublication(run func() error) error {
	if run == nil {
		return workspace.Unavailable()
	}
	gate := s.Publications.effects
	gate.Lock()
	defer gate.Unlock()
	return run()
}

// HoldWithdrawal keeps publication, admission and renewal out until run has read
// its withdrawal back. The owner can stop ChatGPT even when the gate stays
// busy past the admission limit. Claude waits for the gate before readback.
func (s Session[A]) HoldWithdrawal(ctx context.Context, run func(context.Context) error) error {
	if ctx == nil || run == nil {
		return workspace.Unavailable()
	}
	parent := context.WithoutCancel(ctx)
	gate := s.Publications.effects
	if s.Waits {
		gate.Lock()
		defer gate.Unlock()
	} else {
		limited, stop := s.Publications.bound(parent, admissionLimit)
		held := s.Publications.enter(limited, gate, true)
		stop()
		if held {
			defer gate.Unlock()
		}
	}
	own, done := s.Publications.bound(parent, readbackBound)
	defer done()
	return run(own)
}

// SettingsCurrent refuses a publication without current Settings authority.
func (s Session[A]) SettingsCurrent(ctx context.Context, record identity.Publication) error {
	if _, err := s.Authority(ctx, record); err != nil {
		return err
	}
	// A historical lease alone cannot authorize a refresh.
	return s.Publications.WithCurrent(ctx, func(held publication.Current) error {
		if !held.Matches(record) || ctx.Err() != nil {
			return workspace.Unavailable()
		}
		return nil
	})
}

// WithApproval inspects the approval behind the current Settings publication
// under its hold.
func (s Session[A]) WithApproval(ctx context.Context, params capabilityport.WithApprovalParams) error {
	record := params.Publication
	inspect := params.Inspect

	current, err := s.Authority(ctx, record)
	if err != nil {
		return err
	}
	if s.Projection != nil {
		current = scopedLease{
			owner:      current,
			projection: s.Projection,
			root:       s.Publications,
		}
	}
	return current.WithCurrent(ctx, inspect)
}

// RefreshApproval refreshes the owner's publication before opening a slot.
func (s Session[A]) RefreshApproval(ctx context.Context) error {
	return s.Publications.Refresh(ctx)
}

// AttachRenewal makes the started slot's renewal its client's current one.
func (s Session[A]) AttachRenewal(attachment A) {
	held := s.Slot(attachment)
	renewing{
		s:       s.Publications,
		renewal: held.Built,
		slot:    held,
	}.attach()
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
	return For(s.Publications, s.Slot(attachment).Renewal).renew(ctx)
}
