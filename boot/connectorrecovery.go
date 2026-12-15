package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

// The closed origin is correlation for one successful Close in the existing
// backend owner; the session service keeps it.
type connectorRecoveryOrigin = session.Closed[*connectorParts]

func (s *computerConnector) consumeRecovery(scope *connectorScope, in wire.ComputerConnectorOpen) (*connectorRecoveryOrigin, error) {
	if in.RecoveryFrom == nil {
		return nil, nil
	}
	origin, kept := scope.ConsumeRecovery() // A mismatch or policy refusal also consumes this origin.
	if !kept {
		return nil, workspacect.StoreUnavailable()
	}
	// ConnectorGeneration is the Settings configuration generation. Recovery
	// preserves that consent; RuntimeId distinguishes the replacement transport.
	if connectordesktop.BindingFromWire(*in.RecoveryFrom) != origin.Binding || connectordesktop.PublicationFromWire(in.Publication) != origin.Publication ||
		origin.Binding.ProfileID != s.root.peer.ProfileId || origin.Binding.BackendGeneration != s.root.peer.BackendGeneration ||
		origin.Binding.BuildID != BuildID || origin.OwnerID != s.root.ownerID || origin.ComputerID != s.root.computerID ||
		in.ConnectorGeneration != origin.Binding.ConnectorGeneration || in.RuntimeId == origin.Binding.RuntimeID {
		return nil, workspacect.StoreUnavailable()
	}
	return &origin, nil
}

// Inspect current consent, never refresh it or freeze retirement. Normal Open's
// existing renewal/authority guards still own Settings revocation and publication.
func (s *computerConnector) recoveryAuthority(ctx context.Context, origin *connectorRecoveryOrigin) bool {
	if origin == nil || s.lifetime.Err() != nil || origin.OwnerID != s.root.ownerID || origin.ComputerID != s.root.computerID ||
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

// Caller holds ledger.mu. Settlement is qualified retained state, never a lack
// of telemetry. Inspect every original record, including Settings operations.
func (s *SettingsMutationIngress) recoveryDispositionLocked(reserved bool) string {
	if s.operations == nil || s.dependencies.repository == nil || s.dependencies.native == nil || s.dependencies.digester == nil ||
		s.frozen || s.processDraining || s.retirementErr != nil || s.recoveryReserved != reserved {
		return "unavailable"
	}
	if parent := s.selfTestParent.disposition(); parent != "settled" {
		return parent
	}
	pending := s.stagePending || s.selfTestRun != nil || s.scratchPreflight != nil
	for _, record := range s.operations {
		if record == nil {
			return "operation_unknown"
		}
		if p := record.process; p != nil {
			if p.cancelUnknown || p.collectionErr != nil || p.publishAttempted && p.publication == "" || p.collectionDone == nil {
				return "operation_unknown"
			}
			collecting := false
			select {
			case <-p.collectionDone:
			default:
				collecting = true
			}
			if p.cancelling || p.capturing || collecting || record.pending {
				pending = true
				continue
			}
		}
		if record.pending {
			pending = true
		} else if !record.settled {
			return "operation_unknown"
		}
	}
	if pending {
		return "pending_operation"
	}
	return "settled"
}

func (s *computerConnector) recoveryDisposition(ctx context.Context, origin *connectorRecoveryOrigin, reserved bool) string {
	if !s.recoveryAuthority(ctx, origin) {
		return "authority_unknown"
	}
	ledger := s.mutations
	if ledger == nil || origin.Ledger != ledger || ledger.computer != s.root {
		return "unavailable"
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	return ledger.recoveryDispositionLocked(reserved)
}

func (s *computerConnector) reserveRecovery(ctx context.Context, origin *connectorRecoveryOrigin) error {
	if !s.recoveryAuthority(ctx, origin) {
		return workspacect.StoreUnavailable()
	}
	ledger := s.mutations
	if ledger == nil || origin.Ledger != ledger || ledger.computer != s.root {
		return workspacect.StoreUnavailable()
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.recoveryDispositionLocked(false) != "settled" {
		return workspacect.StoreUnavailable()
	}
	ledger.recoveryReserved = true
	return nil
}

func (s *computerConnector) checkRecovery(ctx context.Context, origin *connectorRecoveryOrigin) error {
	if s.recoveryDisposition(ctx, origin, true) != "settled" {
		return workspacect.StoreUnavailable()
	}
	return nil
}

func (s *computerConnector) releaseRecovery(origin *connectorRecoveryOrigin) {
	// The exact existing ledger remains the owner even if composition changes.
	origin.Ledger.ReleaseRecovery()
}

// ReleaseRecovery ends the recovery reservation an Open took on this ledger.
func (s *SettingsMutationIngress) ReleaseRecovery() {
	s.mu.Lock()
	s.recoveryReserved = false
	s.mu.Unlock()
}
