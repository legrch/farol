package ledger

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
)

// errNoRecord reports an admission without a pending record.
var errNoRecord = errors.New("operation: missing record")

// pendingAdmission is one admitted, pending attempt.
type pendingAdmission[P recorded[P]] struct {
	gate     gate.Gate
	record   P
	finished bool
}
