// Package task is the door of the prepared ChatGPT task for the callers of the
// module. The task and its rules are the capability's.
package task

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// Deps are a Service's ports; all are required.
type Deps struct {
	Prepared capabilityport.Prepared
}

// Service answers the callers of the module over the one prepared task.
type Service struct {
	parts Deps
}

// New is inert: it calls no port.
func New(parts Deps) *Service {
	return &Service{parts: parts}
}
