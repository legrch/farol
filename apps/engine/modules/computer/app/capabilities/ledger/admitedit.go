package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// AdmitEdit inserts the pending record of one Settings edit and claims it.
func (r *Capability[M, P, S]) AdmitEdit(ctx context.Context, operation string, edit ledger.Edit) (ledger.Refusal, repo.SettingsAdmission, error) {
	pending := &row[M, P, S]{Workspace: edit.Workspace, Path: edit.Path, Generation: edit.Generation, Pending: true}
	refusal, admission, err := r.ledger.admitSettingsEdit(ctx, operation, pending)
	if err != nil || refusal != ledger.Admitted {
		return refusal, nil, err
	}
	return refusal, admitted[M, P, S]{admission: admission}, nil
}

// admitted finishes one admitted edit on its own record.
type admitted[M mutating, P supervised, S targeted] struct {
	admission *pendingAdmission[*row[M, P, S]]
}

// Finish implements repo.SettingsAdmission. A second Finish changes nothing.
func (a admitted[M, P, S]) Finish(_ context.Context, outcome ledger.Outcome, observer repo.SettingsObserver) {
	_ = a.admission.finish(outcome, func(r *row[M, P, S]) { r.Observer = observer })
}

// admitSettingsEdit rechecks recovery and scratch admission and inserts the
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
	refusal := ledger.AdmitSettings(l.state, l.scratchPending(), l.lookup(id) != missing, len(l.records))
	if refusal == ledger.Admitted {
		l.insert(id, pending)
	}
	l.gate.Unlock()
	if refusal != ledger.Admitted {
		return refusal, nil, nil
	}
	admission := &pendingAdmission[P]{gate: l.gate, record: pending}
	if _, err := l.claims.Claim(ctx, claim.ClaimCommand{OperationID: id}); err != nil {
		if finishErr := admission.finish(ledger.Outcome{Failure: err, Settled: true}, nil); finishErr != nil {
			return ledger.Frozen, nil, finishErr
		}
		return ledger.Frozen, nil, err
	}
	return ledger.Admitted, admission, nil
}
