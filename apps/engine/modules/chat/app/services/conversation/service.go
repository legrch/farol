// Package conversation is the door of the saved ChatGPT conversation for the
// callers of the module. The record and its rules are the capability's.
package conversation

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// errDependencies refuses a service without one of its ports.
var errDependencies = errors.New("the saved conversation service needs all its ports")

// Dependencies are a Service's ports; all are required.
type Dependencies struct {
	Saved capability.Saved
}

// Service answers the callers of the module over the one saved conversation.
type Service struct {
	parts Dependencies
}

// New is inert: it calls no port.
func New(parts Dependencies) (*Service, error) {
	if parts.Saved == nil {
		return nil, errDependencies
	}
	return &Service{parts: parts}, nil
}
