// Package conversation is the door of the saved ChatGPT conversation for the
// callers of the module. The record and its rules are the capability's.
package conversation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Deps are a Service's ports; all are required.
type Deps struct {
	Saved capabilityport.Saved
}

// Service answers the callers of the module over the one saved conversation.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) *Service {
	return &Service{parts: parts}
}
