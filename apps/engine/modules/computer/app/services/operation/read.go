package operation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// readSettingsEdit judges the operation's record for the observation of one
// edit and reads it in the same critical section. A connector-scoped record
// or another edit is crossed; the observed edit still pending is in progress.
func (l *Ledger[P]) readSettingsEdit(id string, edit ledger.Edit, inspect func(P)) (bool, ledger.SettingsRead, error) {
	if inspect == nil {
		return false, 0, errDependencies
	}
	var missing P
	l.gate.Lock()
	defer l.gate.Unlock()
	record := l.lookup(id)
	if record == missing {
		return false, 0, nil
	}
	read := ledger.ReadSettings(record.Entry(), edit)
	if read == ledger.SettingsReadable {
		inspect(record)
	}
	return true, read, nil
}
