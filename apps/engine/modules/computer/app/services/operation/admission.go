package operation

import "errors"

// errNoRecord reports an admission without a pending record.
var errNoRecord = errors.New("operation: missing record")

// Admission is one admitted, pending attempt.
type Admission[P Record[P]] struct {
	gate     Gate
	record   P
	finished bool
}
