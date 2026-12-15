package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
	"github.com/legrch/farol/transport/desktop"
)

// The closed origin is correlation for one successful Close in the existing
// backend owner; the session service keeps and consumes it.
type connectorRecoveryOrigin = session.Closed[*connectorParts]

// Inspect current consent, never refresh it or freeze retirement. Normal Open's
// existing renewal/authority guards still own Settings revocation and publication.
func (s *computerConnector) recoveryAuthority(ctx context.Context, origin port.ConnectorRecoveryOrigin) bool {
	if s.lifetime.Err() != nil || origin.OwnerID != s.root.ownerID || origin.ComputerID != s.root.computerID ||
		origin.Binding.ProfileID != s.root.peer.ProfileId || origin.Binding.BackendGeneration != s.root.peer.BackendGeneration || origin.Binding.BuildID != BuildID {
		return false
	}
	current, err := s.root.settingsAuthority(ctx, connectordesktop.PublicationToWire(origin.Publication))
	if err != nil {
		return false
	}
	return current.WithCurrent(ctx, func(approval *authority.Approval) error {
		if approval == nil || desktop.Decimal(approval.Generation) != origin.Publication.Generation || !s.clock.Now().Before(approval.ExpiresAt) {
			return workspacect.StoreUnavailable()
		}
		return nil
	}) == nil
}

// Entry reads one record for the ledger's rules, which run with the ledger
// lock held. Settlement is qualified retained state, never a lack of telemetry.
func (record *settingsMutationOperation) Entry() ledgerdomain.Entry {
	if record == nil {
		return ledgerdomain.Entry{Missing: true}
	}
	entry := ledgerdomain.Entry{Phase: ledgerdomain.PhaseOf(record.pending, record.settled), Scratch: record.stageScratch}
	if p := record.process; p != nil {
		entry.Process = &ledgerdomain.Process{Unknown: p.cancelUnknown || p.collectionErr != nil || p.publishAttempted && p.publication == "" || p.collectionDone == nil}
		if entry.Process.Unknown {
			return entry
		}
		collecting := false
		select {
		case <-p.collectionDone:
		default:
			collecting = true
		}
		entry.Process.Busy = p.cancelling || p.capturing || collecting
	}
	return entry
}

func (s *computerConnector) recoveryDisposition(ctx context.Context, origin port.ConnectorRecoveryOrigin, reserved bool) string {
	if !s.recoveryAuthority(ctx, origin) {
		return "authority_unknown"
	}
	ledger := s.mutations
	if ledger == nil || origin.Ledger != ledger || ledger.computer != s.root {
		return "unavailable"
	}
	out, err := ledger.ledger.RecoveryDisposition(ctx, operationsvc.RecoveryDispositionQuery{Reserved: reserved})
	if err != nil {
		return string(ledgerdomain.Unavailable)
	}
	return string(out.Disposition)
}

// ReserveRecovery reserves the closed slot's ledger for one recovery Open
// while consent is current and the ledger is settled.
func (s *computerConnector) ReserveRecovery(ctx context.Context, origin port.ConnectorRecoveryOrigin) error {
	if !s.recoveryAuthority(ctx, origin) {
		return workspacect.StoreUnavailable()
	}
	ledger := s.mutations
	if ledger == nil || origin.Ledger != ledger || ledger.computer != s.root {
		return workspacect.StoreUnavailable()
	}
	out, err := ledger.ledger.ReserveRecovery(ctx, operationsvc.ReserveRecoveryCommand{})
	if err != nil || !out.Reserved {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// CheckRecovery rechecks that the reserved ledger is still settled.
func (s *computerConnector) CheckRecovery(ctx context.Context, origin port.ConnectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != "settled" {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// ReleaseRecovery ends the recovery reservation an Open took on this ledger.
func (s *SettingsMutationIngress) ReleaseRecovery() {
	_, _ = s.ledger.ReleaseRecovery(context.Background(), operationsvc.ReleaseRecoveryCommand{})
}
