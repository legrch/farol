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
		return nil, errDependencies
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
