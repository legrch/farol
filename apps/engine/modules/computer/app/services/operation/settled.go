package operation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// settleSettingsEdit settles the operation's record once its observation
// found a durable terminal. Only the finished record of exactly that edit
// settles: an absent, connector-scoped, self-test scratch, pending or other
// edit's record is left as it is.
func (l *Ledger[P]) settleSettingsEdit(id string, edit ledger.Edit, settle func(P)) (bool, error) {
	if settle == nil {
		return false, errDependencies
	}
	var missing P
	l.gate.Lock()
	defer l.gate.Unlock()
	record := l.lookup(id)
	if record == missing {
		return false, nil
	}
	entry := record.Entry()
	if entry.Scratch || ledger.ReadSettings(entry, edit) != ledger.SettingsReadable {
		return false, nil
	}
	settle(record)
	return true, nil
}
