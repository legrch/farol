package ledger

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ReadEdit judges the operation's record for the observation of edit.
func (r *Capability[M, P]) ReadEdit(_ context.Context, p repoport.EditParams) (repoport.SettingsRecord, error) {
	var kept repoport.SettingsRecord
	found, read, err := r.ledger.readSettingsEdit(p.Operation, p.Edit, func(found *row[M, P]) { kept.Observer, kept.Failure = found.Observer, found.Failure })
	if err != nil {
		return repoport.SettingsRecord{}, err
	}
	kept.Found, kept.Read = found, read
	return kept, nil
}

// readSettingsEdit judges the operation's record for the observation of one
// edit and reads it in the same critical section. A connector-scoped record
// or another edit is crossed; the observed edit still pending is in progress.
func (l *book[P]) readSettingsEdit(id string, edit ledger.Edit, inspect func(P)) (bool, ledger.SettingsRead, error) {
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
