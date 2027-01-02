package ledger

import (
	"context"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// AdmitEdit inserts the pending record of one Settings edit and claims it.
func (r *Capability[M, P]) AdmitEdit(ctx context.Context, p repoport.EditParams) (ledger.Refusal, repoport.SettingsAdmission, error) {
	pending := &row[M, P]{
		Workspace:  p.Edit.Workspace,
		Path:       p.Edit.Path,
		Generation: p.Edit.Generation,
		Pending:    true,
	}
	refusal, admission, err := r.ledger.admitSettingsEdit(ctx, p.Operation, pending)
	if err != nil || refusal != ledger.Admitted {
		return refusal, nil, err
	}
	return refusal, admitted[M, P]{admission: admission}, nil
}

// admitted finishes one admitted edit on its own record.
type admitted[M mutating, P supervised] struct {
	admission *pendingAdmission[*row[M, P]]
}

// Finish implements repo.SettingsAdmission. A second Finish changes nothing.
func (a admitted[M, P]) Finish(_ context.Context, p repoport.SettingsFinishParams) {
	_ = a.admission.finish(p.Outcome, func(r *row[M, P]) { r.Observer = p.Observer })
}

// admitSettingsEdit rechecks recovery admission and inserts the
// pending record in one critical section, then releases the Gate and claims
// the operation ID. A refusal changes nothing and claims nothing. A refused
// claim leaves the record settled with the claim's refusal, which it
// returns. An admission ends only through Finish.
func (l *book[P]) admitSettingsEdit(ctx context.Context, id string, pending P) (ledger.Refusal, *pendingAdmission[P], error) {
	var missing P
	if pending == missing {
		return ledger.Frozen, nil, errNoRecord
	}
	l.gate.Lock()
	l.room()
	refusal := ledger.AdmitSettings(l.state, l.lookup(id) != missing, len(l.records))
	if refusal == ledger.Admitted {
		l.insert(id, pending)
	}
	l.gate.Unlock()
	if refusal != ledger.Admitted {
		return refusal, nil, nil
	}
	admission := &pendingAdmission[P]{
		gate:   l.gate,
		record: pending,
	}
	if _, err := l.claims.Claim(ctx, claimcap.ClaimCommand{OperationID: id}); err != nil {
		if finishErr := admission.finish(ledger.Outcome{
			Failure: err,
			Settled: true,
		}, nil); finishErr != nil {
			return ledger.Frozen, nil, finishErr
		}
		return ledger.Frozen, nil, err
	}
	return ledger.Admitted, admission, nil
}
