package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// admitSettingsEdit rechecks recovery and scratch admission and inserts the
// pending record in one critical section, then releases the Gate and claims
// the operation ID. A refusal changes nothing and claims nothing. A refused
// claim leaves the record settled with the claim's refusal, which it
// returns. An admission ends only through Finish.
func (l *Ledger[P]) admitSettingsEdit(ctx context.Context, id string, pending P) (ledger.Refusal, *Admission[P], error) {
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
	admission := &Admission[P]{gate: l.gate, record: pending}
	if _, err := l.claims.Claim(ctx, ClaimCommand{OperationID: id}); err != nil {
		if finishErr := admission.finish(ledger.Outcome{Failure: err, Settled: true}, nil); finishErr != nil {
			return ledger.Frozen, nil, finishErr
		}
		return ledger.Frozen, nil, err
	}
	return ledger.Admitted, admission, nil
}
