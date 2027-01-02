// Package conversation is the door of the saved ChatGPT conversation for the
// callers of the module. The record and its rules are the capability's.
package conversation

import (
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the saved conversation service needs all its ports")

// Deps are a Service's ports; all are required.
type Deps struct {
	Saved capabilityport.Saved
}

// Service answers the callers of the module over the one saved conversation.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) (*Service, error) {
	if parts.Saved == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
