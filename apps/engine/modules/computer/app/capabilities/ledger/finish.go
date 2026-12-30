package ledger

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// finish ends the pending attempt exactly once, under the ledger Gate.
// Retain runs before the outcome while the gate is held.
func (a *pendingAdmission[P]) finish(outcome ledger.Outcome, retain func(P)) error {
	a.gate.Lock()
	defer a.gate.Unlock()
	if a.finished {
		return errFinished
	}
	a.finished = true
	if retain != nil {
		retain(a.record)
	}
	a.record.Finish(outcome)
	return nil
}

// errFinished reports a second Finish of one admission.
var errFinished = errors.New("operation: admission already finished")
