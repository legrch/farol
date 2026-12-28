package operation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// CheckSettingsEditQuery asks for the early Settings check.
type CheckSettingsEditQuery struct{}

// CheckSettingsEditResult is the early check's refusal; Admitted passes.
type CheckSettingsEditResult struct {
	Refusal ledger.Refusal
}

// CheckSettingsEdit refuses an edit before it waits on the approval refresh
// a recovery Open may hold. It is only a fast refusal: AdmitSettingsEdit
// decides again.
func (l *Ledger[P]) CheckSettingsEdit(_ context.Context, _ CheckSettingsEditQuery) (*CheckSettingsEditResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &CheckSettingsEditResult{Refusal: ledger.CheckSettings(l.state, l.scratchPending())}, nil
}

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

// ErrNoRecord reports an admission without a pending record.
var ErrNoRecord = errors.New("operation: missing record")

// AdmitSettingsEdit rechecks recovery and scratch admission and inserts the
// pending record in one critical section, then releases the Gate and claims
// the operation ID. A refusal changes nothing and claims nothing. A refused
// claim leaves the record settled with the claim's refusal, which it
// returns. An admission ends only through Finish.
func (l *Ledger[P]) AdmitSettingsEdit(ctx context.Context, cmd AdmitSettingsEditCommand[P]) (*AdmitSettingsEditResult[P], error) {
	var missing P
	if cmd.Record == missing {
		return nil, ErrNoRecord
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

// Admission is one admitted, pending attempt.
type Admission[P Record[P]] struct {
	gate     Gate
	record   P
	finished bool
}

// FinishCommand ends the attempt. Retain, when set, keeps the attempt's
// owner on the record in the same critical section, before the outcome.
type FinishCommand[P Record[P]] struct {
	Outcome ledger.Outcome
	Retain  func(P)
}

// FinishResult reports the ended attempt.
type FinishResult struct{}

// ErrFinished reports a second Finish of one admission.
var ErrFinished = errors.New("operation: admission already finished")

// Finish ends the pending attempt exactly once, under the ledger Gate.
func (a *Admission[P]) Finish(_ context.Context, cmd FinishCommand[P]) (*FinishResult, error) {
	a.gate.Lock()
	defer a.gate.Unlock()
	if a.finished {
		return nil, ErrFinished
	}
	a.finished = true
	if cmd.Retain != nil {
		cmd.Retain(a.record)
	}
	a.record.Finish(cmd.Outcome)
	return &FinishResult{}, nil
}
