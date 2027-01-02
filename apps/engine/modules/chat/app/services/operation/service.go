// Package operation is the door of the ledger of one-shot ChatGPT operations for
// the callers of the module. The ledger and its rules are the capability's.
package operation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Deps are a Service's ports; all are required.
type Deps struct {
	Ledger capabilityport.Ledger
}

// Service answers the callers of the module over the one ledger.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) *Service {
	return &Service{parts: parts}
}
