// Package admission serializes one connector owner: one holder at a time.
package admission

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// errNilContext reports an Enter with a nil context.
var errNilContext = errors.New("admission: nil context")

// Capability admits one holder at a time.
type Capability struct {
	slot chan struct{}
}

var _ capabilityport.Admission = (*Capability)(nil)

// New returns a Capability that nobody holds.
func New() *Capability {
	return &Capability{slot: make(chan struct{}, 1)}
}
