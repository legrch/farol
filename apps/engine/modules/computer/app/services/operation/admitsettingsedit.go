package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// AdmitSettingsEditCommand is one Settings edit attempt and its pending
// record.
type AdmitSettingsEditCommand[P Record[P]] struct {
	OperationID string
	Record      P
}

// AdmitSettingsEditResult is a refusal, or the admission of the attempt.
type AdmitSettingsEditResult[P Record[P]] struct {
	Refusal   ledger.Refusal
	Admission *Admission[P]
}

// AdmitSettingsEdit rechecks recovery and scratch admission and inserts the
// pending record in one critical section, then releases the Gate and claims
// the operation ID. A refusal changes nothing and claims nothing. A refused
// claim leaves the record settled with the claim's refusal, which it
// returns. An admission ends only through Finish.
func (l *Ledger[P]) AdmitSettingsEdit(ctx context.Context, cmd AdmitSettingsEditCommand[P]) (*AdmitSettingsEditResult[P], error) {
	var missing P
	if cmd.Record == missing {
		return nil, errNoRecord
	}
	l.gate.Lock()
	l.room()
	refusal := ledger.AdmitSettings(l.state, l.scratchPending(), l.lookup(cmd.OperationID) != missing, len(l.records))
	if refusal == ledger.Admitted {
		l.insert(cmd.OperationID, cmd.Record)
	}
	l.gate.Unlock()
	if refusal != ledger.Admitted {
		return &AdmitSettingsEditResult[P]{Refusal: refusal}, nil
	}
	admission := &Admission[P]{gate: l.gate, record: cmd.Record}
	if _, err := l.claims.Claim(ctx, ClaimCommand{OperationID: cmd.OperationID}); err != nil {
		if _, finishErr := admission.Finish(ctx, FinishCommand[P]{Outcome: ledger.Outcome{Failure: err, Settled: true}}); finishErr != nil {
			return nil, finishErr
		}
		return nil, err
	}
	return &AdmitSettingsEditResult[P]{Admission: admission}, nil
}
