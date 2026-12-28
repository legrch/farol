package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ReadSettingsEditQuery reads one Settings edit record. Read runs with the
// Gate held, only for the readable record of the observed edit, and must only
// copy the record's retained result.
type ReadSettingsEditQuery[P Record[P]] struct {
	OperationID string
	Edit        ledger.Edit
	Read        func(P)
}

// ReadSettingsEditResult reports whether the operation has a record and, if
// it has, how the observation reads it.
type ReadSettingsEditResult struct {
	Found bool
	Read  ledger.SettingsRead
}

// ReadSettingsEdit judges the operation's record for the observation of one
// edit and reads it in the same critical section. A connector-scoped record
// or another edit is crossed; the observed edit still pending is in progress.
func (l *Ledger[P]) ReadSettingsEdit(_ context.Context, q ReadSettingsEditQuery[P]) (*ReadSettingsEditResult, error) {
	if q.Read == nil {
		return nil, ErrDependencies
	}
	var missing P
	l.gate.Lock()
	defer l.gate.Unlock()
	record := l.lookup(q.OperationID)
	if record == missing {
		return &ReadSettingsEditResult{}, nil
	}
	read := ledger.ReadSettings(record.Entry(), q.Edit)
	if read == ledger.SettingsReadable {
		q.Read(record)
	}
	return &ReadSettingsEditResult{Found: true, Read: read}, nil
}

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
		return nil, ErrDependencies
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
