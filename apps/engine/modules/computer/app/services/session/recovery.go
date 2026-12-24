package session

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// recoveryAuthority inspects current consent for one closed slot and never
// refreshes it or freezes retirement: normal Open's own renewal and authority
// guards still own Settings revocation and publication. The approval is
// judged under its hold, which is released before any ledger is taken.
func (s *Service[A]) recoveryAuthority(ctx context.Context, origin client.ConnectorRecoveryOrigin) bool {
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
func (s *Service[A]) originalLedger(origin client.ConnectorRecoveryOrigin) (repo.ConnectorLedger, bool) {
	current := s.home.Ledger()
	return current, current != nil && origin.Ledger == current
}

// recoveryDisposition classifies the recovery of one closed slot: current
// consent first, then the original ledger. reserved asks for the view of the
// Open that holds the reservation.
func (s *Service[A]) recoveryDisposition(ctx context.Context, origin client.ConnectorRecoveryOrigin, reserved bool) string {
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

// reserveRecovery reserves the closed slot's ledger for one recovery Open
// while consent is current and the ledger is settled.
func (s *Service[A]) reserveRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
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

// recheckRecovery rechecks that the reserved ledger is still settled.
func (s *Service[A]) recheckRecovery(ctx context.Context, origin client.ConnectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != string(ledger.SettledLedger) {
		return s.unavailable()
	}
	return nil
}
