package session

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// closedSlot is the correlation for one successful Close in this backend
// lifetime, not a replacement operation journal. Only the inherited host can
// present it. Go cannot prove delivery of the Close reply or client-side
// UNKNOWN state; runtime/broker closure and client acknowledgement remain host
// admission gates. attachment is the closed slot's; ledger is the mutation
// ledger the Close named; retired is set with ownerStopped by an acknowledged
// owner stop.
type closedSlot[A any] struct {
	binding      identity.Binding
	publication  identity.Publication
	approval     authority.Approval
	ownerID      string
	computerID   string
	ledger       repoport.ConnectorLedger
	attachment   A
	consumed     bool
	ownerStopped bool
	retired      bool
	sequence     uint64
}

// recovery is what a recovery Open of this closed slot checks.
func (c closedSlot[A]) recovery() clientport.ConnectorRecoveryOrigin {
	return clientport.ConnectorRecoveryOrigin{
		Binding:     c.binding,
		Publication: c.publication,
		OwnerID:     c.ownerID,
		ComputerID:  c.computerID,
		Ledger:      c.ledger,
	}
}

// consumeRecovery consumes the closed origin for one recovery Open. A
// missing or consumed origin, or one that is not exactly this Open's, is
// refused; a mismatch or a later refusal does not restore it. The Settings
// connector generation is preserved across recovery; the runtime must
// change.
func (s *Capability[A]) consumeRecovery(cmd connector.OpenCommand) (*closedSlot[A], error) {
	if cmd.RecoveryFrom == nil {
		return nil, nil
	}
	if s.closed == nil || s.closed.consumed {
		return nil, workspace.Unavailable()
	}
	s.closed.consumed = true
	origin := *s.closed
	id := s.home.Identity()
	if *cmd.RecoveryFrom != origin.binding || cmd.Publication != origin.publication ||
		origin.binding.ProfileID != id.ProfileID || origin.binding.BackendGeneration != id.BackendGeneration ||
		origin.binding.BuildID != id.BuildID || origin.ownerID != id.OwnerID || origin.computerID != id.ComputerID ||
		cmd.ConnectorGeneration != origin.binding.ConnectorGeneration || cmd.RuntimeID == origin.binding.RuntimeID {
		return nil, workspace.Unavailable()
	}
	return &origin, nil
}

// reserveRecovery reserves the closed slot's ledger for one recovery Open
// while consent is current and the ledger is settled.
func (s *Capability[A]) reserveRecovery(ctx context.Context, origin clientport.ConnectorRecoveryOrigin) error {
	if !s.recoveryAuthority(ctx, origin) {
		return workspace.Unavailable()
	}
	current, original := s.originalLedger(origin)
	if !original {
		return workspace.Unavailable()
	}
	if reserved, err := current.ReserveRecovery(ctx, s.client); err != nil || !reserved {
		return workspace.Unavailable()
	}
	return nil
}

// checkRecovery rechecks a recovery Open's reserved ledger; an ordinary Open
// has nothing to check.
func (s *Capability[A]) checkRecovery(ctx context.Context, origin *closedSlot[A]) error {
	if origin == nil {
		return nil
	}
	return s.recheckRecovery(ctx, origin.recovery())
}

// recheckRecovery rechecks that the reserved ledger is still settled.
func (s *Capability[A]) recheckRecovery(ctx context.Context, origin clientport.ConnectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != string(ledger.SettledLedger) {
		return workspace.Unavailable()
	}
	return nil
}

// recoveryAuthority inspects current consent for one closed slot and never
// refreshes it or freezes retirement: normal Open's own renewal and authority
// guards still own Settings revocation and publication. The approval is
// judged under its hold, which is released before any ledger is taken.
// Admission keeps the closed slot and its private launch approval together
// through Close, reservation and every subsequent check.
func (s *Capability[A]) recoveryAuthority(ctx context.Context, origin clientport.ConnectorRecoveryOrigin) bool {
	id := s.home.Identity()
	if s.closed == nil || s.lifetime.Err() != nil || origin.OwnerID != id.OwnerID || origin.ComputerID != id.ComputerID ||
		origin.Binding.ProfileID != id.ProfileID || origin.Binding.BackendGeneration != id.BackendGeneration || origin.Binding.BuildID != id.BuildID {
		return false
	}
	return s.settings.WithApproval(ctx, capabilityport.WithApprovalParams{
		Publication: origin.Publication,
		Inspect: func(approval *authority.Approval) error {
			if approval == nil || strconv.FormatUint(approval.Generation, 10) != origin.Publication.Generation || !s.clock.Now().Before(approval.ExpiresAt) ||
				!authority.SameApprovalPolicy(s.closed.approval, *approval) {
				return workspace.Unavailable()
			}
			return nil
		},
	}) == nil
}

// originalLedger is the ledger the composition selects now, and whether it is
// the very one the origin's Close named. A replacement never stands in.
func (s *Capability[A]) originalLedger(origin clientport.ConnectorRecoveryOrigin) (repoport.ConnectorLedger, bool) {
	current := s.home.Ledger()
	return current, current != nil && origin.Ledger == current
}

// recoveryDisposition classifies the recovery of one closed slot: current
// consent first, then the original ledger. reserved asks for the view of the
// Open that holds the reservation.
func (s *Capability[A]) recoveryDisposition(ctx context.Context, origin clientport.ConnectorRecoveryOrigin, reserved bool) string {
	if !s.recoveryAuthority(ctx, origin) {
		return "authority_unknown"
	}
	current, original := s.originalLedger(origin)
	if !original {
		return string(ledger.Unavailable)
	}
	disposition, err := current.RecoveryDisposition(ctx, repoport.RecoveryDispositionParams{
		Client:   s.client,
		Reserved: reserved,
	})
	if err != nil {
		return string(ledger.Unavailable)
	}
	return string(disposition)
}
