package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// SettleSettingsEditCommand marks the record of one observed edit settled:
// Edit is the identity the observation read. Settle runs with the Gate held
// and must only set that.
type SettleSettingsEditCommand[P Record[P]] struct {
	OperationID string
	Edit        ledger.Edit
	Settle      func(P)
}

// SettleSettingsEditResult reports whether a record was settled.
type SettleSettingsEditResult struct {
	Settled bool
}

// SettleSettingsEdit settles the operation's record once its observation
// found a durable terminal. Only the finished record of exactly that edit
// settles: an absent, connector-scoped, self-test scratch, pending or other
// edit's record is left as it is.
func (l *Ledger[P]) SettleSettingsEdit(_ context.Context, cmd SettleSettingsEditCommand[P]) (*SettleSettingsEditResult, error) {
	if cmd.Settle == nil {
		return nil, errDependencies
	}
	var missing P
	l.gate.Lock()
	defer l.gate.Unlock()
	record := l.lookup(cmd.OperationID)
	if record == missing {
		return &SettleSettingsEditResult{}, nil
	}
	entry := record.Entry()
	if entry.Scratch || ledger.ReadSettings(entry, cmd.Edit) != ledger.SettingsReadable {
		return &SettleSettingsEditResult{}, nil
	}
	cmd.Settle(record)
	return &SettleSettingsEditResult{Settled: true}, nil
}
