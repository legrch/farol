package ledger

import "errors"

// errNoRecord reports an admission without a pending record.
var errNoRecord = errors.New("operation: missing record")

// pendingAdmission is one admitted, pending attempt.
type pendingAdmission[P recorded[P]] struct {
	gate     Gate
	record   P
	finished bool
}
