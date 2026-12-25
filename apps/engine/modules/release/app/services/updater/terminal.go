package updater

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// terminal is the pure terminal classification of one run. It reproduces the
// Python helper's outcome (emit_terminal / main in
// resources/native/update_helper.py):
//
//	success          phase, operation ID                   Succeeded
//	refusal          phase, code, operation ID             Refused
//	pre-ACK refusal  the same, after one refused handoff frame was written
//	anything else    unknown, internal, operation ID       Unknown
//
// A non-nil error always governs, even beside a result: a custody failure
// after an effect must never read as success. Only a direct, non-internal,
// non-uncertain execution or recovery failure is a refusal; wrapped, joined,
// internal, uncertain or other errors, a malformed phase or code, a nil result
// with no error, and an operation ID that is not 32 lowercase hex digits are
// unknown. An unusable ID is omitted, exactly as Python omits it without a
// request.
func terminal(operationID string, result *capability.UpdaterResult, err error) updaterdomain.Outcome {
	// A refused frame was already sent for this exact operation: its own ID,
	// phase and code govern, and the outcome reports the same refusal.
	if r, ok := err.(*refused); ok && r != nil {
		return updaterdomain.Sent(operationID, r.operationID, r.phase, r.code)
	}
	if !updaterdomain.ID(operationID) {
		return updaterdomain.Lost(operationID)
	}
	if err != nil {
		phase, code, ok := outcomeOf(err)
		if !ok {
			return updaterdomain.Lost(operationID)
		}
		return updaterdomain.Refusal(operationID, phase, code)
	}
	if result == nil {
		return updaterdomain.Lost(operationID)
	}
	return updaterdomain.Executed(operationID, result.Phase, result.Code)
}
