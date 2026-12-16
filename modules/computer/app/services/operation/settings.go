package operation

import (
	"context"

	"github.com/legrch/farol/modules/computer/domain/ledger"
)

// ReadSettingsEditQuery reads one Settings edit record. Read runs with the
// Gate held, only for the readable record of the observed edit, and must only
// copy the record's retained result.
type ReadSettingsEditQuery[P Record] struct {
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
	record := l.records[q.OperationID]
	if record == missing {
		return &ReadSettingsEditResult{}, nil
	}
	read := ledger.ReadSettings(record.Entry(), q.Edit)
	if read == ledger.SettingsReadable {
		q.Read(record)
	}
	return &ReadSettingsEditResult{Found: true, Read: read}, nil
}

// SettleSettingsEditCommand marks one observed edit record settled. Settle
// runs with the Gate held and must only set that.
type SettleSettingsEditCommand[P Record] struct {
	OperationID string
	Settle      func(P)
}

// SettleSettingsEditResult reports whether a record was settled.
type SettleSettingsEditResult struct {
	Settled bool
}

// SettleSettingsEdit settles the operation's record once its observation
// found a durable terminal. Records are never replaced, so it is the record
// the observation read.
func (l *Ledger[P]) SettleSettingsEdit(_ context.Context, cmd SettleSettingsEditCommand[P]) (*SettleSettingsEditResult, error) {
	if cmd.Settle == nil {
		return nil, ErrDependencies
	}
	var missing P
	l.gate.Lock()
	defer l.gate.Unlock()
	record := l.records[cmd.OperationID]
	if record == missing {
		return &SettleSettingsEditResult{}, nil
	}
	cmd.Settle(record)
	return &SettleSettingsEditResult{Settled: true}, nil
}
