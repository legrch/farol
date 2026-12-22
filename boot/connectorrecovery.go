package boot

import (
	"context"

	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	ledgerdomain "github.com/legrch/farol/modules/computer/domain/ledger"
)

// Entry reads one record for the ledger's rules, which run with the ledger
// lock held.
func (record *settingsMutationOperation) Entry() ledgerdomain.Entry {
	if record == nil {
		return ledgerdomain.Entry{Missing: true}
	}
	entry := ledgerdomain.Entry{Phase: ledgerdomain.PhaseOf(record.pending, record.settled), Scratch: record.stage != nil, Failed: record.failure != nil,
		Edit: ledgerdomain.SettingsEdit(record.connectorScope, record.workspace, record.path, record.generation)}
	if p := record.process; p != nil {
		process := p.Process()
		entry.Process = &process
	}
	return entry
}

// The connector's recovery reaches this ledger through its own gate.
func (s *SettingsMutationIngress) RecoveryDisposition(ctx context.Context, reserved bool) (ledgerdomain.Disposition, error) {
	out, err := s.ledger.RecoveryDisposition(ctx, operationsvc.RecoveryDispositionQuery{Reserved: reserved})
	if err != nil {
		return "", err
	}
	return out.Disposition, nil
}
func (s *SettingsMutationIngress) ReserveRecovery(ctx context.Context) (bool, error) {
	out, err := s.ledger.ReserveRecovery(ctx, operationsvc.ReserveRecoveryCommand{})
	if err != nil {
		return false, err
	}
	return out.Reserved, nil
}

// ReleaseRecovery ends the recovery reservation an Open took on this ledger.
func (s *SettingsMutationIngress) ReleaseRecovery() {
	_, _ = s.ledger.ReleaseRecovery(context.Background(), operationsvc.ReleaseRecoveryCommand{})
}
