package operation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// FinishCommand ends the attempt. Retain, when set, keeps the attempt's
// owner on the record in the same critical section, before the outcome.
type FinishCommand[P Record[P]] struct {
	Outcome ledger.Outcome
	Retain  func(P)
}

// FinishResult reports the ended attempt.
type FinishResult struct{}

// Finish ends the pending attempt exactly once, under the ledger Gate.
func (a *Admission[P]) Finish(_ context.Context, cmd FinishCommand[P]) (*FinishResult, error) {
	a.gate.Lock()
	defer a.gate.Unlock()
	if a.finished {
		return nil, errFinished
	}
	a.finished = true
	if cmd.Retain != nil {
		cmd.Retain(a.record)
	}
	a.record.Finish(cmd.Outcome)
	return &FinishResult{}, nil
}

// errFinished reports a second Finish of one admission.
var errFinished = errors.New("operation: admission already finished")
