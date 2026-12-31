package session

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Closed is the correlation for one successful Close in this backend
// lifetime, not a replacement operation journal. Only the inherited host can
// present it. Go cannot prove delivery of the Close reply or client-side
// UNKNOWN state; runtime/broker closure and client acknowledgement remain host
// admission gates. Attachment is the closed slot's; Ledger is the mutation
// ledger the Close named; Retired is set with OwnerStopped by an acknowledged
// owner stop.
type Closed[A any] struct {
	Binding      identity.Binding
	Publication  identity.Publication
	OwnerID      string
	ComputerID   string
	Ledger       repo.ConnectorLedger
	Attachment   A
	Consumed     bool
	OwnerStopped bool
	Retired      bool
	sequence     uint64
}

// Recovery is what a recovery Open of this closed slot checks.
func (c Closed[A]) Recovery() client.ConnectorRecoveryOrigin {
	return client.ConnectorRecoveryOrigin{Binding: c.Binding, Publication: c.Publication, OwnerID: c.OwnerID, ComputerID: c.ComputerID, Ledger: c.Ledger}
}

// consumeRecovery consumes the closed origin for one recovery Open. A
// missing or consumed origin, or one that is not exactly this Open's, is
// refused; a mismatch or a later refusal does not restore it. The Settings
// connector generation is preserved across recovery; the runtime must
// change.
func (s *Capability[A]) consumeRecovery(cmd connector.OpenCommand) (*Closed[A], error) {
	if cmd.RecoveryFrom == nil {
		return nil, nil
	}
	if s.closed == nil || s.closed.Consumed {
		return nil, s.unavailable()
	}
	s.closed.Consumed = true
	origin := *s.closed
	id := s.home.Identity()
	if *cmd.RecoveryFrom != origin.Binding || cmd.Publication != origin.Publication ||
		origin.Binding.ProfileID != id.ProfileID || origin.Binding.BackendGeneration != id.BackendGeneration ||
		origin.Binding.BuildID != id.BuildID || origin.OwnerID != id.OwnerID || origin.ComputerID != id.ComputerID ||
		cmd.ConnectorGeneration != origin.Binding.ConnectorGeneration || cmd.RuntimeID == origin.Binding.RuntimeID {
		return nil, s.unavailable()
	}
	return &origin, nil
}

// reserveRecovery reserves the closed slot's ledger for one recovery Open
// while consent is current and the ledger is settled.
func (s *Capability[A]) reserveRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	if !s.recoveryAuthority(ctx, origin) {
		return s.unavailable()
	}
	current, original := s.originalLedger(origin)
	if !original {
		return s.unavailable()
	}
	if reserved, err := current.ReserveRecovery(ctx); err != nil || !reserved {
		return s.unavailable()
	}
	return nil
}

// checkRecovery rechecks a recovery Open's reserved ledger; an ordinary Open
// has nothing to check.
func (s *Capability[A]) checkRecovery(ctx context.Context, origin *Closed[A]) error {
	if origin == nil {
		return nil
	}
	return s.recheckRecovery(ctx, origin.Recovery())
}

// recheckRecovery rechecks that the reserved ledger is still settled.
func (s *Capability[A]) recheckRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != string(ledger.SettledLedger) {
		return s.unavailable()
	}
	return nil
}

// recoveryAuthority inspects current consent for one closed slot and never
// refreshes it or freezes retirement: normal Open's own renewal and authority
// guards still own Settings revocation and publication. The approval is
// judged under its hold, which is released before any ledger is taken.
func (s *Capability[A]) recoveryAuthority(ctx context.Context, origin client.ConnectorRecoveryOrigin) bool {
	id := s.home.Identity()
	if s.lifetime.Err() != nil || origin.OwnerID != id.OwnerID || origin.ComputerID != id.ComputerID ||
		origin.Binding.ProfileID != id.ProfileID || origin.Binding.BackendGeneration != id.BackendGeneration || origin.Binding.BuildID != id.BuildID {
		return false
	}
	return s.settings.WithApproval(ctx, origin.Publication, func(approval *authority.Approval) error {
		if approval == nil || strconv.FormatUint(approval.Generation, 10) != origin.Publication.Generation || !s.clock.Now().Before(approval.ExpiresAt) {
			return s.unavailable()
		}
		return nil
	}) == nil
}

// originalLedger is the ledger the composition selects now, and whether it is
// the very one the origin's Close named. A replacement never stands in.
func (s *Capability[A]) originalLedger(origin client.ConnectorRecoveryOrigin) (repo.ConnectorLedger, bool) {
	current := s.home.Ledger()
	return current, current != nil && origin.Ledger == current
}

// recoveryDisposition classifies the recovery of one closed slot: current
// consent first, then the original ledger. reserved asks for the view of the
// Open that holds the reservation.
func (s *Capability[A]) recoveryDisposition(ctx context.Context, origin client.ConnectorRecoveryOrigin, reserved bool) string {
	if !s.recoveryAuthority(ctx, origin) {
		return "authority_unknown"
	}
	current, original := s.originalLedger(origin)
	if !original {
		return string(ledger.Unavailable)
	}
	disposition, err := current.RecoveryDisposition(ctx, reserved)
	if err != nil {
		return string(ledger.Unavailable)
	}
	return string(disposition)
}
