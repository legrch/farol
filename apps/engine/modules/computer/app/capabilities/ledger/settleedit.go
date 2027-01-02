package ledger

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// SettleEdit settles the finished record of exactly edit.
func (r *Capability[M, P]) SettleEdit(_ context.Context, p repoport.EditParams) error {
	_, err := r.ledger.settleSettingsEdit(p.Operation, p.Edit, func(found *row[M, P]) { found.Settled = true })
	return err
}

// settleSettingsEdit settles the operation's record once its observation
// found a durable terminal. Only the finished record of exactly that edit
// settles: an absent, connector-scoped, pending or other
// edit's record is left as it is.
func (l *book[P]) settleSettingsEdit(id string, edit ledger.Edit, settle func(P)) (bool, error) {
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
	if ledger.ReadSettings(entry, edit) != ledger.SettingsReadable {
		return false, nil
	}
	settle(record)
	return true, nil
}
