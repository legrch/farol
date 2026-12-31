package capability

import (
	"context"
)

// Admission serializes one connector owner: one instance admits one holder at a
// time. Enter blocks until the caller is admitted or ctx ends, and never admits
// a nil or already-ended context. Leave releases exactly one prior successful
// Enter.
type Admission interface {
	Enter(context.Context) error
	Leave()
}
