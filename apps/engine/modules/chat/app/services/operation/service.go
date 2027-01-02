// Package operation is the door of the ledger of one-shot ChatGPT operations for
// the callers of the module. The ledger and its rules are the capability's.
package operation

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the operation service needs all its ports")

// Deps are a Service's ports; all are required.
type Deps struct {
	Ledger capabilityport.Ledger
}

// Service answers the callers of the module over the one ledger.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) (*Service, error) {
	if parts.Ledger == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
