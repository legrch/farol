// Package turn is the door of the live turns of one Chat owner for the callers of
// the module. The turns and their rules are the capability's.
package turn

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Deps are a Service's ports; all are required.
type Deps struct {
	Turns capabilityport.Turns
}

// Service answers the callers of the module over the one owner of the live turns.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) *Service {
	return &Service{parts: parts}
}
